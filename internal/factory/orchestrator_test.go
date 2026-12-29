// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"context"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
)

// A dispatch admits only the brief that was reviewed, once, with its
// acceptance criteria, and refuses a plan made stale by a new commit.
func TestDraftAndDispatch(t *testing.T) {
	r := newRig(t, config.Factory{Stages: []config.Stage{{Name: "review", Kind: config.StageHuman}}}, map[string]*scripted{})
	ctx := context.Background()
	for _, b := range []Brief{{}, {Task: "  "}, {Task: strings.Repeat("x", 4001)}, {Task: "t", Acceptance: strings.Repeat("y", 2001)}} {
		if _, err := r.f.DraftPlan(ctx, b); err == nil {
			t.Errorf("a bad brief was drafted: %d/%d", len(b.Task), len(b.Acceptance))
		}
	}
	long := strings.Repeat("é", 120) + "\nmore detail"
	plan, err := r.f.DraftPlan(ctx, Brief{Task: long, Acceptance: "it works"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(plan.Title, "…") || len([]rune(plan.Title)) != 97 || len(plan.Stages) != 1 || plan.ID == "" {
		t.Errorf("plan: %q %+v", plan.Title, plan.Stages)
	}
	if _, err := r.f.Dispatch(ctx, "wrong-id", Brief{Task: long, Acceptance: "it works"}); err == nil {
		t.Error("a mismatched id was admitted")
	}
	if _, err := r.f.Dispatch(ctx, "x", Brief{}); err == nil {
		t.Error("an empty brief was admitted")
	}
	bare, _ := r.f.DraftPlan(ctx, Brief{Task: "no acceptance"})
	if _, err := r.f.Dispatch(ctx, bare.ID, Brief{Task: "no acceptance"}); err == nil || !strings.Contains(err.Error(), "proves the task is done") {
		t.Errorf("a brief without acceptance: %v", err)
	}
	it, err := r.f.Dispatch(ctx, plan.ID, Brief{Task: long, Acceptance: "it works"})
	if err != nil || !strings.Contains(it.Description, "Acceptance criteria\n\nit works") {
		t.Fatalf("dispatch: %v %+v", err, it)
	}
	again, err := r.f.Dispatch(ctx, plan.ID, Brief{Task: long, Acceptance: "it works"})
	if err != nil || again.ID != it.ID || len(r.f.Store.List()) != 1 {
		t.Errorf("a retried dispatch queued twice: %v %d", err, len(r.f.Store.List()))
	}
	run(t, r.repo, "git", "commit", "-q", "--allow-empty", "-m", "move")
	if _, err := r.f.Dispatch(ctx, plan.ID, Brief{Task: long, Acceptance: "it works"}); err == nil {
		t.Error("a plan made before a new commit was admitted")
	}
}
