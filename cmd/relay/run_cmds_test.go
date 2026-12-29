// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/workspace"
)

// scriptRepo is a repository with the script-agents demo's config and
// agents: a plan of two tasks, a first attempt the gate rejects, and a
// verifier that cites evidence.
func scriptRepo(t *testing.T) (repo, cfg string) {
	t.Helper()
	repo = t.TempDir()
	git := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
	agents := t.TempDir()
	for _, f := range []string{"relay.json", "planner.sh", "worker.sh", "verifier.sh"} {
		b, err := os.ReadFile(filepath.Join("../../examples/script-agents", f))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(agents, f), b, 0o755)
	}
	return repo, filepath.Join(agents, "relay.json")
}

var runIDRE = regexp.MustCompile(`relay run (\S+) from`)

// A run from the command line, then the commands that read it back.
func TestRunPlanViewAndFriends(t *testing.T) {
	ctx := context.Background()
	repo, cfg := scriptRepo(t)
	out, err := quiet(t, func() error { return cmdRun(ctx, "plan", []string{"-c", cfg, "-C", repo, "say hello"}) })
	if err != nil || !strings.Contains(out, `"tasks"`) {
		t.Fatalf("plan: %v\n%s", err, out)
	}
	goal := filepath.Join(t.TempDir(), "goal.md")
	os.WriteFile(goal, []byte("say hello\n"), 0o644)
	out, err = quiet(t, func() error { return cmdRun(ctx, "run", []string{"-c", cfg, "-C", repo, "-goal-file", goal}) })
	if err != nil || !strings.Contains(out, "outcome: verified_success") {
		t.Fatalf("run: %v\n%s", err, out)
	}
	id := runIDRE.FindStringSubmatch(out)[1]

	page := filepath.Join(t.TempDir(), "run.html")
	if out, err := quiet(t, func() error { return cmdView(ctx, []string{"-C", repo, "-out", page, id}) }); err != nil || !strings.Contains(out, page) {
		t.Fatalf("view by id: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(page); !strings.Contains(string(b), "Requirements") {
		t.Error("the run page lacks the checked requirements")
	}
	runDir := filepath.Join(workspace.StateDir(repo), "runs", id)
	if out, err := quiet(t, func() error { return cmdView(ctx, []string{runDir}) }); err != nil || !strings.Contains(out, "report.html") {
		t.Fatalf("view by directory: %v\n%s", err, out)
	}
	for _, bad := range [][]string{nil, {"-C", t.TempDir(), "no-such-run"}} {
		if _, err := quiet(t, func() error { return cmdView(ctx, bad) }); err == nil {
			t.Errorf("view %v should fail", bad)
		}
	}
	if _, err := quiet(t, func() error { return cmdRun(ctx, "run", []string{"-c", cfg, "-C", repo}) }); err == nil {
		t.Error("a run without a goal should fail")
	}
}

func TestSmallCommands(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "relay.json")
	if out, err := quiet(t, func() error { return cmdInit([]string{"-c", cfg}) }); err != nil || !strings.Contains(out, "wrote") {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if _, err := quiet(t, func() error { return cmdInit([]string{"-c", cfg}) }); err == nil {
		t.Error("init over an existing config should fail")
	}
	if out, err := quiet(t, func() error { return cmdInit([]string{"-c", cfg, "-factory"}) }); err != nil || !strings.Contains(out, "default blueprint") {
		t.Fatalf("init -factory: %v\n%s", err, out)
	}
	spec := filepath.Join(dir, "spec.json")
	if _, err := quiet(t, func() error { return cmdSpec([]string{"-c", cfg, "-out", spec}) }); err != nil {
		t.Fatalf("spec: %v", err)
	}
	if out, err := quiet(t, func() error { return cmdSpec([]string{"-c", cfg}) }); err != nil || !strings.Contains(out, "Flow") {
		t.Fatalf("spec to stdout: %v\n%s", err, out)
	}
	if _, err := quiet(t, func() error { return cmdSpec([]string{"-c", filepath.Join(dir, "missing.json")}) }); err == nil {
		t.Error("spec of a missing config should fail")
	}
	if out, err := quiet(t, func() error { return cmdSkills([]string{"-C", dir}) }); err != nil || !strings.Contains(out, "SKILL") {
		t.Fatalf("skills: %v\n%s", err, out)
	}
	if out, err := quiet(t, func() error { return cmdSkills([]string{"-C", dir, "-pack", "icm"}) }); err != nil || !strings.Contains(out, "icm-architect") {
		t.Fatalf("skills -pack: %v\n%s", err, out)
	}
	if out, err := quiet(t, func() error { return cmdSkills([]string{"-C", dir, "icm:icm-architect"}) }); err != nil || !strings.Contains(out, "walk test") {
		t.Fatalf("one skill: %v\n%.300s", err, out)
	}
	if _, err := quiet(t, func() error { return cmdSkills([]string{"no-such-skill"}) }); err == nil {
		t.Error("an unknown skill should fail")
	}
	if out, _ := quiet(t, func() error { return cmdDoctor(ctx, []string{"-c", cfg, "-C", dir}) }); !strings.Contains(out, "git") {
		t.Errorf("doctor:\n%s", out)
	}
	if _, err := quiet(t, func() error { return cmdDoctor(ctx, []string{"-c", filepath.Join(dir, "missing.json")}) }); err == nil {
		t.Error("doctor with a missing config should fail")
	}
	if out, err := quiet(t, cmdVersion); err != nil || !strings.HasPrefix(out, "relay ") {
		t.Fatalf("version: %v %q", err, out)
	}
	for _, name := range []string{"version", "-v", "--version", "help", "-h"} {
		if _, err := quiet(t, func() error { return dispatch(ctx, name, nil) }); err != nil {
			t.Errorf("dispatch %s: %v", name, err)
		}
	}
	if err := dispatch(ctx, "no-such-command", nil); err == nil {
		t.Error("an unknown command should fail")
	}
}

func TestRunRouteFlag(t *testing.T) {
	repo, cfg := scriptRepo(t)
	if err := cmdRun(context.Background(), "run", []string{"-c", cfg, "-C", repo, "-route", "sideways", "x"}); err == nil || !strings.Contains(err.Error(), "solo or team") {
		t.Errorf("a bad route: %v", err)
	}
	out, err := quiet(t, func() error {
		return cmdRun(context.Background(), "run", []string{"-c", cfg, "-C", repo, "-route", "solo", "say hello"})
	})
	if err == nil || !strings.Contains(out, "solo first: one worker") || !strings.Contains(out, "team_after_failed_solo") {
		t.Errorf("solo route: %v\n%s", err, out)
	}
}
