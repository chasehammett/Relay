// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package survey finds the work in a repository. It looks first with
// deterministic code, which costs nothing: the project's own checks, the
// markers developers leave, the open items its plan documents describe, and
// its agent instructions. A model is asked only to turn that short list into
// goals relay can run (goals.go).
package survey

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/gates"
	"github.com/chasehammett/relay/internal/icm"
	"github.com/chasehammett/relay/internal/workflows"
	"github.com/chasehammett/relay/internal/workspace"
)

// Finding kinds, in the order they usually matter.
const (
	KindCheck        = "check"        // a check the project defines fails
	KindPlan         = "plan"         // a plan document describes open work
	KindInstructions = "instructions" // the agent instructions have a problem
	KindMarker       = "marker"       // TODO, FIXME, HACK or XXX in the code
	KindEnvironment  = "environment"  // the survey could not judge something here
)

// Finding is one piece of work the survey found, with where it came from.
type Finding struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Where  string `json:"where,omitempty"` // file:line, or the check's command
	Weight int    `json:"weight"`          // higher is more urgent
}

// Check is one of the project's checks as the survey ran it.
type Check struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Passed  bool     `json:"passed"`
	Seconds float64  `json:"seconds"`
	Failing []string `json:"failing_tests,omitempty"`
	Failure string   `json:"failure,omitempty"`
	// TimedOut: the check ran out of time. That says the survey's limit is
	// too low, not that the code is wrong, so it is not a failing check.
	TimedOut bool `json:"timed_out,omitempty"`
	// Environment names what this machine lacks when the check failed for
	// that (a browser, a server, a credential) rather than for the code.
	Environment string `json:"environment,omitempty"`
}

// Survey is what was found in one repository at one commit.
type Survey struct {
	Root     string    `json:"root"`
	Commit   string    `json:"commit"`
	Time     time.Time `json:"time"`
	Stacks   []string  `json:"stacks,omitempty"`
	Checks   []Check   `json:"checks,omitempty"`
	Findings []Finding `json:"findings"`
	Goals    []Goal    `json:"goals,omitempty"`
	// Human lists work the model judged only a person can do (an owner's
	// token, a vendor account, an outside test).
	Human   []string `json:"needs_a_person,omitempty"`
	CostUSD float64  `json:"cost_usd,omitempty"`
	// Config and Dir, when set, make each goal's printed command complete:
	// the config to run it with and the folder its goal file is in.
	Config string `json:"config,omitempty"`
	Dir    string `json:"dir,omitempty"`
}

// RunCommand is the command that runs goal i (from 0).
func (s *Survey) RunCommand(i int) string {
	g, file := s.Goals[i], fmt.Sprintf("goal-%d.md", i+1)
	if s.Dir != "" {
		file = filepath.Join(s.Dir, file)
	}
	cfg := ""
	if s.Config != "" {
		cfg = "-c " + s.Config + " "
	}
	return fmt.Sprintf("relay run %s-route %s -goal-file %s", cfg, g.Route, file)
}

// Options say what to look at.
type Options struct {
	Root string
	// Checks to run; nil means the configured gates if any, else what the
	// repository's stack defines. SkipChecks runs none.
	Checks     []config.Gate
	SkipChecks bool
	// CheckTimeout caps each check (default 10 minutes).
	CheckTimeout time.Duration
	// MaxDocs caps the plan documents read (default 200).
	MaxDocs int
}

// Scan surveys the repository. It changes nothing: checks run in the
// working tree as they would for a developer.
func Scan(ctx context.Context, o Options) (*Survey, error) {
	root, err := workspace.Root(ctx, o.Root)
	if err != nil {
		return nil, fmt.Errorf("survey: %s is not a git checkout: %w", o.Root, err)
	}
	commit, _ := workspace.Head(ctx, root)
	s := &Survey{Root: root, Commit: commit, Time: time.Now().UTC()}
	for _, st := range workflows.Detect(root) {
		s.Stacks = append(s.Stacks, st.Name)
	}
	if !o.SkipChecks {
		checks := o.Checks
		if checks == nil {
			checks = Checks(root)
		}
		s.runChecks(ctx, root, checks, o.CheckTimeout)
	}
	files, err := workspace.Files(ctx, root)
	if err != nil {
		return nil, err
	}
	s.Findings = append(s.Findings, markers(ctx, root)...)
	s.Findings = append(s.Findings, planItems(root, docs(files, o.MaxDocs))...)
	for _, p := range icm.Check(root) {
		s.add(Finding{Kind: KindInstructions, Title: "agent instructions: " + p, Weight: 30})
	}
	sort.SliceStable(s.Findings, func(i, j int) bool { return s.Findings[i].Weight > s.Findings[j].Weight })
	return s, nil
}

func (s *Survey) add(f Finding) {
	f.ID = findingID(f)
	s.Findings = append(s.Findings, f)
}

// findingID is stable across surveys of the same finding, so a goal or an
// item can say which findings it covers and a later survey can tell.
func findingID(f Finding) string {
	h := sha256.Sum256([]byte(f.Kind + "\x00" + f.Title + "\x00" + f.Where))
	return "f-" + hex.EncodeToString(h[:4])
}

// Checks are the checks to run in root: relay.json's gates when it has
// any, else each step of the project's test script, else its stack's test
// and lint commands.
func Checks(root string) []config.Gate {
	if b, err := os.ReadFile(filepath.Join(root, "relay.json")); err == nil {
		var c config.Config
		if json.Unmarshal(b, &c) == nil && len(c.Gates) > 0 {
			return c.Gates
		}
	}
	if steps := scriptSteps(root); len(steps) > 0 {
		return steps
	}
	return workflows.Gates(root)
}

// scriptSteps splits a package.json test script that chains other scripts
// ("npm run lint && npm run typecheck && ...") into one check per script,
// so a failure says which. The steps keep their order: a later one may need
// an earlier one's output (a smoke test needs the build).
func scriptSteps(root string) []config.Gate {
	var p struct {
		Scripts map[string]string `json:"scripts"`
	}
	b, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil || json.Unmarshal(b, &p) != nil {
		return nil
	}
	var out []config.Gate
	for _, part := range strings.Split(p.Scripts["test"], "&&") {
		f := strings.Fields(part)
		if len(f) != 3 || f[0] != "npm" || f[1] != "run" || p.Scripts[f[2]] == "" {
			return nil // not a plain chain: use the stack's commands
		}
		out = append(out, config.Gate{Name: f[2], Run: "npm run " + f[2]})
	}
	return out
}

func (s *Survey) runChecks(ctx context.Context, root string, checks []config.Gate, timeout time.Duration) {
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	for _, g := range checks {
		limit := timeout
		if g.TimeoutMinutes > 0 {
			limit = time.Duration(g.TimeoutMinutes) * time.Minute
		}
		g.TimeoutMinutes = int(limit/time.Minute) + 1 // the deadline below decides
		cctx, cancel := context.WithTimeout(ctx, limit)
		start := time.Now()
		res, _ := gates.Run(cctx, root, []config.Gate{g})
		timedOut := errors.Is(cctx.Err(), context.DeadlineExceeded)
		cancel()
		r := res[0]
		c := Check{Name: g.Name, Command: g.Run, Passed: r.Passed, Seconds: time.Since(start).Round(time.Second).Seconds(), Failure: r.Failure}
		for _, t := range r.Tests {
			if t.Failed {
				c.Failing = append(c.Failing, t.Name)
			}
		}
		if !r.Passed && c.Failure == "" {
			c.Failure = lastLines(r.Output, 15)
		}
		c.TimedOut = !c.Passed && timedOut
		if !c.Passed && !c.TimedOut {
			c.Environment = envCue.FindString(r.Output + "\n" + c.Failure)
		}
		s.Checks = append(s.Checks, c)
		if c.TimedOut {
			s.add(Finding{Kind: KindEnvironment, Title: fmt.Sprintf("check %q did not finish in %s; raise -check-timeout to see its result", g.Name, limit),
				Where: g.Run, Weight: 5})
			continue
		}
		if cue := c.Environment; cue != "" {
			s.add(Finding{Kind: KindEnvironment, Title: fmt.Sprintf("check %q fails for want of a tool or service here (%s); run it where the project's checks normally run", g.Name, cue),
				Detail: clipText(c.Failure, 800), Where: g.Run, Weight: 8})
			continue
		}
		if !c.Passed {
			title := fmt.Sprintf("check %q fails", g.Name)
			if n := len(c.Failing); n > 0 {
				title = fmt.Sprintf("check %q fails: %d failing test(s)", g.Name, n)
			}
			s.add(Finding{Kind: KindCheck, Title: title, Detail: clipText(c.Failure, 1500), Where: g.Run, Weight: 100})
		}
	}
}

// envCue is output that says a check failed for something this machine
// lacks (a browser, a server, a credential), not for the code.
var envCue = regexp.MustCompile(`Executable doesn't exist|npx playwright install|command not found|ECONNREFUSED|getaddrinfo ENOTFOUND|Could not find a production build|[Mm]issing (required )?environment variable|DATABASE_URL is not set|cannot connect to the Docker daemon`)

// markerLine is a TODO-style marker: the word, then what follows on the line.
var markerLine = regexp.MustCompile(`\b(TODO|FIXME|HACK|XXX)\b[:(\s]*(.*)`)

// markers groups the code's markers by file, so a file full of TODOs is one
// finding with its lines, not dozens.
func markers(ctx context.Context, root string) []Finding {
	out, _ := workspace.Git(ctx, workspace.GitCmd{Dir: root}, "grep", "-nIE", `\b(TODO|FIXME|HACK|XXX)\b`, "--", ".", ":!*.md", ":!*.lock", ":!*lock.json")
	type group struct {
		lines []string
		fixme bool
	}
	byFile := map[string]*group{}
	var order []string
	for _, l := range strings.Split(out, "\n") {
		parts := strings.SplitN(l, ":", 3)
		if len(parts) < 3 {
			continue
		}
		m := markerLine.FindStringSubmatch(parts[2])
		if m == nil {
			continue
		}
		g := byFile[parts[0]]
		if g == nil {
			g = &group{}
			byFile[parts[0]] = g
			order = append(order, parts[0])
		}
		g.fixme = g.fixme || m[1] != "TODO"
		if len(g.lines) < 8 {
			g.lines = append(g.lines, fmt.Sprintf("%s: %s %s", parts[1], m[1], clipText(strings.TrimSpace(m[2]), 160)))
		}
	}
	var fs []Finding
	for _, f := range order {
		g := byFile[f]
		w := 10
		if g.fixme {
			w = 20
		}
		first := strings.SplitN(g.lines[0], ":", 2)[0]
		fs = append(fs, Finding{Kind: KindMarker, Title: fmt.Sprintf("%d marker(s) in %s", len(g.lines), f),
			Detail: strings.Join(g.lines, "\n"), Where: f + ":" + first, Weight: w})
	}
	for i := range fs {
		fs[i].ID = findingID(fs[i])
	}
	if len(fs) > 150 {
		fs = fs[:150]
	}
	return fs
}

// docs picks the markdown files worth reading for open work: the root's and
// those under docs/, plans first.
func docs(files []string, max int) []string {
	if max <= 0 {
		max = 200
	}
	var out []string
	for _, f := range files {
		if !strings.HasSuffix(strings.ToLower(f), ".md") {
			continue
		}
		if !strings.Contains(f, "/") || strings.HasPrefix(f, "docs/") {
			out = append(out, f)
		}
	}
	planish := func(f string) bool {
		l := strings.ToLower(f)
		return strings.Contains(l, "plan") || strings.Contains(l, "status") || strings.Contains(l, "todo") || strings.Contains(l, "roadmap")
	}
	sort.SliceStable(out, func(i, j int) bool { return planish(out[i]) && !planish(out[j]) })
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// openCue marks prose that describes work not done yet.
var openCue = regexp.MustCompile(`(?i)(- \[ \]|\bnot (yet )?(implemented|done|built|wired|started)\b|\bnot yet\b|\bopen( in [\w.-]+)?:|\bTODO\b|\bnext( step)?s?:|\bremaining:|\bstill (needs|missing|open)\b|\bpending\b|\bblocked\b|\bfollow-?ups?:)`)

var headingDate = regexp.MustCompile(`\b(20\d\d)-(\d\d)-(\d\d)\b`)

// planItems finds the sections of plan documents that describe open work:
// each is the heading, where it starts, and the sentences with the cue.
// Newer sections (a date in the heading) weigh more.
func planItems(root string, files []string) []Finding {
	var out []Finding
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil || len(b) > 2<<20 {
			continue
		}
		for _, sec := range sections(string(b)) {
			cues := cueSentences(sec.body)
			if len(cues) == 0 {
				continue
			}
			w := 40 + recency(sec.heading) + docWeight(f)
			detail := clipText(strings.Join(cues, " "), 700)
			if linked := linkedSections(root, f, sec.body, 900); linked != "" {
				detail += "\nLinked plan text: " + linked
			}
			fd := Finding{Kind: KindPlan, Title: f + ": " + sec.heading, Detail: detail,
				Where: f + ":" + strconv.Itoa(sec.line), Weight: w}
			fd.ID = findingID(fd)
			out = append(out, fd)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Weight > out[j].Weight })
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

// docWeight ranks a document by what it is: a plan, status or roadmap is
// the project's current intent (+10); a log of past sessions or releases
// (memory, changelog, history, journal) mostly records work already
// settled, so its "next" lines are often stale (-25).
func docWeight(path string) int {
	l := strings.ToLower(filepath.Base(path))
	for _, w := range []string{"memory", "changelog", "history", "journal", "log.md", "notes"} {
		if strings.Contains(l, w) {
			return -25
		}
	}
	for _, w := range []string{"plan", "status", "roadmap", "todo", "backlog"} {
		if strings.Contains(l, w) {
			return 10
		}
	}
	return 0
}

// recency adds up to 20 for a section dated in the last 30 days of the
// newest date it could be compared with (now).
func recency(heading string) int {
	m := headingDate.FindStringSubmatch(heading)
	if m == nil {
		return 0
	}
	t, err := time.Parse("2006-01-02", m[0])
	if err != nil {
		return 0
	}
	days := int(time.Since(t).Hours() / 24)
	if days < 0 {
		days = 0
	}
	if days > 60 {
		return 0
	}
	return 20 - days/3
}

// mdLink is a markdown link to a local markdown file's section.
var mdLink = regexp.MustCompile(`\]\(([^)\s#]*\.md)?#([^)\s]+)\)`)

// linkedSections follows body's links to sections of local markdown files
// (a status entry pointing at "the 2026-12-10 amendment" of the plan) and
// returns the start of each linked section, at most max characters in all,
// so a finding carries what the work actually is, not only a pointer.
func linkedSections(root, from, body string, max int) string {
	var out []string
	seen := map[string]bool{}
	for _, m := range mdLink.FindAllStringSubmatch(body, 4) {
		file := from
		if m[1] != "" {
			file = filepath.ToSlash(filepath.Join(filepath.Dir(from), m[1]))
		}
		key := file + "#" + m[2]
		if seen[key] || strings.HasPrefix(file, "../") {
			continue
		}
		seen[key] = true
		b, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			continue
		}
		for _, sec := range sections(string(b)) {
			if slug(sec.heading) == m[2] {
				out = append(out, key+": "+clipText(strings.Join(strings.Fields(sec.body), " "), max/2))
				break
			}
		}
	}
	return clipText(strings.Join(out, " | "), max)
}

// slug is a heading's anchor as GitHub and most renderers make it.
func slug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

type section struct {
	heading string
	line    int
	body    string
}

func sections(md string) []section {
	var out []section
	cur := section{heading: "(top)", line: 1}
	var body strings.Builder
	inFence := false
	for i, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			inFence = !inFence
		}
		if !inFence && strings.HasPrefix(l, "#") {
			cur.body = body.String()
			out = append(out, cur)
			body.Reset()
			cur = section{heading: strings.TrimSpace(strings.TrimLeft(l, "#")), line: i + 1}
			continue
		}
		if !inFence {
			body.WriteString(l + "\n")
		}
	}
	cur.body = body.String()
	return append(out, cur)
}

var sentenceEnd = regexp.MustCompile(`([.!?])\s+`)

// cueSentences are the sentences of body that carry an open-work cue, with
// the one after each, which usually says what is open.
func cueSentences(body string) []string {
	text := sentenceEnd.ReplaceAllString(strings.Join(strings.Fields(body), " "), "$1\n")
	parts := strings.Split(text, "\n")
	var out []string
	for i := 0; i < len(parts) && len(out) < 6; i++ {
		if openCue.MatchString(parts[i]) {
			out = append(out, parts[i])
			if i+1 < len(parts) && !openCue.MatchString(parts[i+1]) {
				out = append(out, parts[i+1])
				i++
			}
		}
	}
	return out
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
