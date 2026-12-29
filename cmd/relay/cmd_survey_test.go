// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/workspace"

	"github.com/chasehammett/relay/internal/survey"
)

// relay survey from the command line: the free pass, then goals from a
// scripted planner, written where git status does not see them.
func TestSurveyCommand(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "docs"), 0o755)
	os.WriteFile(filepath.Join(repo, "docs", "plan.md"), []byte("# Plan\n\n## Export\n\nCSV export is not yet implemented.\n"), 0o644)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	var w bytes.Buffer
	if err := surveyTo(ctx, []string{"-C", repo, "-no-checks"}, &w); err != nil || !strings.Contains(w.String(), "CSV") && !strings.Contains(w.String(), "Export") {
		t.Fatalf("free pass: %v\n%s", err, w.String())
	}
	if out, _ := exec.Command("git", "-C", repo, "status", "--short").Output(); strings.Contains(string(out), ".relay") {
		t.Errorf(".relay shows in git status: %s", out)
	}

	agents := t.TempDir()
	goals := `{"goals":[{"title":"Add CSV export","goal":"Export.\nR1: GET /export.csv returns CSV","check":"npm test","route":"solo","size":"s"}],"needs_a_person":["sign the vendor contract"]}`
	os.WriteFile(filepath.Join(agents, "planner.sh"), []byte("#!/bin/sh\ncat <<'EOF'\n"+goals+"\nEOF\n"), 0o755)
	cfg := filepath.Join(agents, "relay.json")
	os.WriteFile(cfg, []byte(`{"agents":{"p":{"type":"cli","command":["./planner.sh","{prompt}"]}},"roles":{"planner":"p","worker":"p","verifier":"p"}}`), 0o644)
	w.Reset()
	if err := surveyTo(ctx, []string{"-C", repo, "-c", cfg, "-no-checks", "-goals", "3", "-json"}, &w); err != nil {
		t.Fatalf("goals: %v\n%s", err, w.String())
	}
	var s survey.Survey
	if err := json.Unmarshal(w.Bytes(), &s); err != nil || len(s.Goals) != 1 || len(s.Human) != 1 {
		t.Fatalf("json: %v %+v", err, s)
	}
	runs, _ := filepath.Glob(filepath.Join(workspace.StateDir(repo), "survey", "*", "goal-1.md"))
	if len(runs) == 0 {
		t.Fatal("no goal file written")
	}
	if b, _ := os.ReadFile(runs[0]); !strings.Contains(string(b), "R1: GET /export.csv") {
		t.Errorf("goal file: %s", b)
	}
	for _, bad := range [][]string{{"-queue"}, {"-nope"}, {"-C", t.TempDir()}, {"-C", repo, "-no-checks", "-goals", "1", "-c", filepath.Join(agents, "missing.json")}} {
		if err := surveyTo(ctx, bad, &w); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	w.Reset()
	if err := surveyTo(ctx, []string{"-h"}, &w); err != nil || !strings.Contains(w.String(), "relay survey -goals") {
		t.Errorf("help: %v %s", err, w.String())
	}
}
