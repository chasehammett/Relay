// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

func TestTurnLimitHoldsPatchAndSkipsEmptyVerification(t *testing.T) {
	plan := `{"summary":"s","tasks":[{"id":"t1","title":"fix","instructions":"x","acceptance":"y"}]}`
	worker := &worker{do: func(_ string, _ int, dir string) error {
		if err := writeFile(dir, "README.md", "# changed\n"); err != nil {
			return err
		}
		if err := writeFile(dir, "regression.txt", "proof\n"); err != nil {
			return err
		}
		return agent.ErrTurnLimit
	}}
	verifier := &counting{inner: static("v", pass)}
	f := setup(t, &config.Config{MaxAttempts: 2, MaxRounds: 2}, static("p", plan), worker.agent("w"), nil, verifier)
	rep, err := f.p.Run(context.Background(), "goal")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || !rep.VerifierSkipped || verifier.count() != 0 || rep.Resilience.CallRetries != 0 ||
		rep.Rounds != 1 || worker.calls["t1"] != 1 || len(rep.Outcomes) != 1 {
		t.Fatalf("exhausted worker was retried, verified or passed: %+v", rep)
	}
	o := rep.Outcomes[0]
	if !o.TurnLimit || o.Status != StatusFailed || o.Candidate == nil ||
		o.Candidate.Base != rep.Base || o.Candidate.Files != 2 {
		t.Fatalf("candidate is missing or not pinned: %+v", o)
	}
	patch := filepath.Join(f.p.Repo.RunDir(), o.Candidate.Patch)
	if stat, err := os.Stat(patch); err != nil || stat.Mode().Perm() != 0o600 {
		t.Fatalf("candidate should be private and retained: %v (%v)", stat, err)
	}
	if got := run(t, f.repoDir, "git", "diff", rep.Base, rep.Integration); got != "" {
		t.Fatalf("candidate unexpectedly reached integration: %s", got)
	}
	run(t, f.repoDir, "git", "apply", patch)
	if got := run(t, f.repoDir, "git", "diff"); !strings.Contains(got, "+# changed") {
		t.Fatalf("tracked edit missing from candidate: %s", got)
	}
	if got, err := os.ReadFile(filepath.Join(f.repoDir, "regression.txt")); err != nil || string(got) != "proof\n" {
		t.Fatalf("new file missing from candidate: %q (%v)", got, err)
	}
}
