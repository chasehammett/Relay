// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"context"
	"testing"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// Builders are asked for edits and their harness counts are totalled, so a
// benchmark of relay records why its builders failed to edit, as solo does.
func TestBuilderStatsTotalBuildersOnly(t *testing.T) {
	plan := `{"summary":"s","tasks":[{"id":"t1","title":"a","instructions":"x","acceptance":"y"},{"id":"t2","title":"b","instructions":"x","acceptance":"y"}]}`
	builder := agent.Func{ID: "w", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
		if !req.ExpectEdits || req.ReadOnly {
			t.Errorf("builder request: expect edits %v, read-only %v", req.ExpectEdits, req.ReadOnly)
		}
		if err := writeFile(req.Dir, req.Task+".txt", "x\n"); err != nil {
			return agent.Result{}, err
		}
		return agent.Result{Output: "done", Harness: &agent.HarnessStats{Turns: 3, Edits: 1, NoEdits: 1,
			EditFailures: map[string]int{"old_not_found": 2}}}, nil
	}}
	planner := agent.Func{ID: "p", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
		if req.ExpectEdits {
			t.Error("the planner must not be asked for edits")
		}
		return agent.Result{Output: plan, Harness: &agent.HarnessStats{Turns: 50}}, nil
	}}
	f := setup(t, &config.Config{MaxAttempts: 1, MaxRounds: 1}, planner, builder, nil, static("v", pass))
	if _, err := f.p.Run(context.Background(), "goal"); err != nil {
		t.Fatal(err)
	}
	st := f.p.BuilderStats()
	if st.Turns != 6 || st.Edits != 2 || st.NoEdits != 2 || st.EditFailures["old_not_found"] != 4 {
		t.Fatalf("builder totals: %+v", st)
	}
}
