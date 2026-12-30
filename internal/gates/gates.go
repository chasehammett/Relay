// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package gates runs the deterministic checks (build, test, lint) that decide
// whether work passes. Models propose; gates decide.
package gates

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/telemetry"
)

type Result struct {
	Name   string
	Passed bool
	Output string // the last 8000 characters
	// Tests are the tests the gate's full output names, read before the
	// output is clipped, so a long run's early test lines are not lost.
	Tests []Test `json:",omitempty"`
	// Failure is a failed gate's digest from the full output: the tests that
	// failed and the lines that say why, for the next attempt to read first.
	Failure string `json:",omitempty"`
}

// Test is one test a gate's runner reported.
type Test struct {
	Name   string
	Failed bool `json:",omitempty"`
}

// testLine finds test names in common runners' verbose output: Go
// ("--- PASS: TestX"), Vitest and Jest ("✓ name", "× name", "✕ name"),
// pytest ("x.py::name PASSED") and TAP, as node --test prints it
// ("not ok 3 - name").
var (
	testLine = regexp.MustCompile(`(?m)^\s*(?:--- (PASS|FAIL): (\S+)|([✓√×✕✗]) (.+?)(?: \d+ms)?\s*$|(\S+::\S+) (PASSED|FAILED)|(not ok|ok) \d+ - (.+?)(?: # (?:SKIP|TODO).*)?\s*$)`)
	ansi     = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
)

// why matches lines that say why a check failed, across common runners and
// compilers: assertion messages, expected and received values, errors with
// a file and line, panics.
var why = regexp.MustCompile(`(?i)(assert|expected|received|\berror\b|exception|panic:|\bFAIL\b|not ok|\.(go|ts|tsx|js|jsx|py|rs):\d+)`)

// Digest is the part of a failed check's output worth reading first: the
// failing tests by name, then each line that says why with the line after
// it, at most 60 lines. Empty when the output has nothing to pick out.
func Digest(out string, tests []Test) string {
	var b strings.Builder
	var failing []string
	for _, t := range tests {
		if t.Failed {
			failing = append(failing, t.Name)
		}
	}
	if len(failing) > 0 {
		fmt.Fprintf(&b, "Failing tests: %s\n", strings.Join(failing, "; "))
	}
	lines := strings.Split(out, "\n")
	kept, seen := 0, map[string]bool{}
	for i := 0; i < len(lines) && kept < 60; i++ {
		l := strings.TrimRight(lines[i], " \t\r")
		if !why.MatchString(l) || seen[l] || len(strings.TrimSpace(l)) < 4 {
			continue
		}
		seen[l] = true
		b.WriteString(clipLine(l) + "\n")
		kept++
		if i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" && !why.MatchString(lines[i+1]) {
			b.WriteString(clipLine(strings.TrimRight(lines[i+1], " \t\r")) + "\n")
			kept++
			i++
		}
	}
	return strings.TrimSpace(b.String())
}

func clipLine(l string) string {
	if len(l) > 300 {
		return l[:300] + "..."
	}
	return l
}

type baseKey struct{}

// WithBase gives every gate run under ctx the run's base commit as
// RELAY_BASE, so a gate can check what the whole run changed
// (git diff --name-only "$RELAY_BASE"...HEAD), also on the merged result,
// where nothing is uncommitted.
func WithBase(ctx context.Context, base string) context.Context {
	return context.WithValue(ctx, baseKey{}, base)
}

func baseEnv(ctx context.Context) []string {
	if b, _ := ctx.Value(baseKey{}).(string); b != "" {
		return []string{"RELAY_BASE=" + b}
	}
	return nil
}

// ParseTests lists the tests output names, each once, in order.
func ParseTests(out string) []Test {
	var tests []Test
	seen := map[string]bool{}
	for _, m := range testLine.FindAllStringSubmatch(ansi.ReplaceAllString(out, ""), -1) {
		name := strings.TrimSpace(m[2] + m[4] + m[5] + m[8])
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		failed := m[1] == "FAIL" || m[6] == "FAILED" || m[7] == "not ok" || strings.ContainsAny(m[3], "×✕✗")
		tests = append(tests, Test{Name: name, Failed: failed})
	}
	return tests
}

// Run executes every gate in full in dir, stopping at the first failure.
func Run(ctx context.Context, dir string, gs []config.Gate) ([]Result, bool) {
	return run(ctx, dir, gs, nil)
}

// RunScoped runs gates for one task attempt: gates with scope "changed" see
// only the files the task changed. A scoped gate with nothing to check is
// skipped; the full run on the merged result still covers it.
func RunScoped(ctx context.Context, dir string, gs []config.Gate, changed []string) ([]Result, bool) {
	if changed == nil {
		changed = []string{}
	}
	return run(ctx, dir, gs, changed)
}

func run(ctx context.Context, dir string, gs []config.Gate, changed []string) ([]Result, bool) {
	var out []Result
	for _, g := range gs {
		command, skip := Expand(g, changed)
		if skip {
			out = append(out, Result{Name: g.Name, Passed: true, Output: "skipped: nothing in scope changed"})
			continue
		}
		g.Run = command
		timeout := time.Duration(g.TimeoutMinutes) * time.Minute
		if timeout <= 0 {
			timeout = 15 * time.Minute
		}
		gctx, span := telemetry.Tracer().Start(ctx, "relay.gate "+g.Name, trace.WithAttributes(telemetry.GateName.String(g.Name)))
		cctx, cancel := context.WithTimeout(gctx, timeout)
		b, err := agent.ShellWith(cctx, dir, g.Run, g.Env, baseEnv(ctx))
		cancel()
		span.SetAttributes(telemetry.GatePass.Bool(err == nil))
		if err != nil {
			span.SetStatus(codes.Error, "gate failed")
		}
		span.End()
		full := ansi.ReplaceAllString(string(b), "")
		r := Result{Name: g.Name, Passed: err == nil, Output: agent.Tail(full, 8000), Tests: ParseTests(full)}
		if !r.Passed {
			r.Failure = Digest(full, r.Tests)
		}
		if err != nil {
			r.Output += "\n" + err.Error()
		}
		out = append(out, r)
		if !r.Passed {
			return out, false
		}
	}
	return out, true
}

// Report formats results for a prompt.
func Report(rs []Result) string {
	if len(rs) == 0 {
		return "(no gates configured)"
	}
	var b strings.Builder
	for _, r := range rs {
		status := "PASS"
		if !r.Passed {
			status = "FAIL"
		}
		fmt.Fprintf(&b, "### gate %s: %s\n", r.Name, status)
		if !r.Passed {
			if r.Failure != "" {
				b.WriteString("What failed (read this first):\n```\n" + r.Failure + "\n```\nEnd of the output:\n")
				b.WriteString("```\n" + agent.Tail(r.Output, 3000) + "\n```\n")
				continue
			}
			b.WriteString("```\n" + r.Output + "\n```\n")
		}
	}
	return b.String()
}

// Expand fills {packages} and {files} for a gate. changed == nil means a full
// run. It reports skip when a scoped gate has nothing to look at.
func Expand(g config.Gate, changed []string) (command string, skip bool) {
	if g.Scope != config.ScopeChanged {
		return g.Run, false
	}
	if changed == nil {
		return strings.NewReplacer("{packages}", "./...", "{files}", ".").Replace(g.Run), false
	}
	pkgs := goPackages(changed)
	needPkgs, needFiles := strings.Contains(g.Run, "{packages}"), strings.Contains(g.Run, "{files}")
	if (needPkgs && len(pkgs) == 0) || (needFiles && len(changed) == 0) {
		return "", true
	}
	return strings.NewReplacer("{packages}", shellJoin(pkgs), "{files}", shellJoin(changed)).Replace(g.Run), false
}

// goPackages turns changed .go files into package patterns: a/b/x.go -> ./a/b.
func goPackages(files []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		if !strings.HasSuffix(f, ".go") {
			continue
		}
		dir := path.Dir(f)
		p := "./" + dir
		if dir == "." {
			p = "."
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func shellJoin(items []string) string {
	q := make([]string, len(items))
	for i, s := range items {
		q[i] = "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}
