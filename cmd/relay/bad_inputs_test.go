// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Every command refuses bad input with an error instead of carrying on: a
// missing or broken config, a missing file, a path that is not a
// repository, a run that does not exist. Each case names what is wrong.
func TestCommandsRefuseBadInput(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	broken := filepath.Join(dir, "broken.json")
	os.WriteFile(broken, []byte("{not json"), 0o644)
	junk := filepath.Join(dir, "junk.jsonl")
	os.WriteFile(junk, []byte("{not json\n"), 0o644)
	notRepo := t.TempDir()
	cases := map[string]func() error{
		"run: missing config":    func() error { return cmdRun(ctx, "run", []string{"-c", missing, "-C", notRepo, "goal"}) },
		"run: missing goal file": func() error { return cmdRun(ctx, "run", []string{"-c", missing, "-goal-file", missing}) },
		"run: not a repository": func() error {
			_, cfg := scriptRepo(t)
			return cmdRun(ctx, "run", []string{"-c", cfg, "-C", notRepo, "goal"})
		},
		"plan: broken config":      func() error { return cmdRun(ctx, "plan", []string{"-c", broken, "goal"}) },
		"resume: no run id":        func() error { return cmdResume(ctx, nil) },
		"resume: not a repository": func() error { return cmdResume(ctx, []string{"-C", notRepo, "r1"}) },
		"resume: no such run":      func() error { repo, _ := scriptRepo(t); return cmdResume(ctx, []string{"-C", repo, "r1"}) },
		"mine: not a repository":   func() error { return cmdMine(ctx, []string{"-repo", notRepo, "-out", filepath.Join(dir, "t.jsonl")}) },
		"mine: missing statements": func() error { return cmdMine(ctx, []string{"-repo", notRepo, "-statements", missing}) },
		"mine: broken statements":  func() error { return cmdMine(ctx, []string{"-repo", notRepo, "-statements", broken}) },
		"eval: missing tasks":      func() error { return cmdEval(ctx, []string{"-tasks", missing}) },
		"eval: broken tasks":       func() error { return cmdEval(ctx, []string{"-tasks", junk}) },
		"eval: broken cases":       func() error { return cmdEval(ctx, []string{"-tasks", junk, "-cases", dir}) },
		"report: missing results":  func() error { return cmdReport([]string{"-results", missing}) },
		"report: missing tasks":    func() error { return cmdReport([]string{"-results", junk, "-cases", dir, "-tasks", missing}) },
		"export: missing results":  func() error { return cmdExport([]string{"-results", missing}) },
		"regrade: missing tasks": func() error {
			return cmdRegrade(ctx, []string{"-tasks", missing, "-results", junk, "-out", filepath.Join(dir, "o")})
		},
		"regrade: missing results": func() error {
			return cmdRegrade(ctx, []string{"-tasks", junk, "-results", missing, "-out", filepath.Join(dir, "o")})
		},
		"qualify: missing tasks":   func() error { return cmdQualify(ctx, []string{"-tasks", missing}) },
		"cases: missing tasks":     func() error { return cmdCases(ctx, []string{"-tasks", missing}) },
		"tune: missing results":    func() error { return cmdTune([]string{"-results", missing}) },
		"trust: missing config":    func() error { return cmdTrust([]string{"-c", missing}) },
		"spec: broken config":      func() error { return cmdSpec([]string{"-c", broken}) },
		"view: a file, not a run":  func() error { return cmdView(ctx, []string{junk}) },
		"pr: no run id":            func() error { return cmdPR(ctx, nil) },
		"pr: not a repository":     func() error { return cmdPR(ctx, []string{"-C", notRepo, "r1"}) },
		"agent: missing config":    func() error { return cmdAgent(ctx, []string{"-c", missing, "task"}) },
		"factory: missing config":  func() error { return cmdFactory(ctx, []string{"ls", "-c", missing, "-C", notRepo}) },
		"factory graph: missing":   func() error { return cmdFactory(ctx, []string{"graph", "-c", missing}) },
		"serve: missing config":    func() error { return cmdServe(ctx, []string{"-c", missing}) },
		"init: unwritable":         func() error { return cmdInit([]string{"-c", filepath.Join(junk, "x", "relay.json")}) },
		"init -factory: broken":    func() error { return cmdInit([]string{"-c", broken, "-factory"}) },
		"team: unknown subcommand": func() error { return cmdTeam(ctx, []string{"frobnicate"}) },
		"team read: no channel":    func() error { return cmdTeam(ctx, []string{"read", "-run", "no-such-run"}) },
		"setup -write: broken":     func() error { return cmdSetup(ctx, []string{"-backend", "ollama", "-c", broken, "-C", dir, "-write"}) },
		"doctor: broken config":    func() error { return cmdDoctor(ctx, []string{"-c", broken}) },
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			if out, err := quiet(t, f); err == nil {
				t.Errorf("succeeded:\n%s", out)
			}
		})
	}
}
