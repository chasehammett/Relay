// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"context"
	"sync"
	"testing"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// The planner and the verifier are asked read-only: planning and judging
// never need to change the code, and a verifier that could edit the
// integration worktree it reviews could also make it pass. Workers can write.
func TestPlannerAndVerifierCallsAreReadOnly(t *testing.T) {
	plan := `{"summary":"one file","tasks":[{"id":"t1","title":"add a","instructions":"write a.txt","acceptance":"a.txt"}]}`
	var mu sync.Mutex
	readOnly := map[string]bool{}
	note := func(inner agent.Agent) agent.Agent {
		return agent.Func{ID: inner.Name(), F: func(ctx context.Context, r agent.Request) (agent.Result, error) {
			mu.Lock()
			readOnly[r.Role] = r.ReadOnly
			mu.Unlock()
			return inner.Run(ctx, r)
		}}
	}
	w := &worker{do: func(_ string, _ int, dir string) error { return writeFile(dir, "a.txt", "A\n") }}
	f := setup(t, &config.Config{}, note(static("planner", plan)), note(w.agent("cheap")), nil, note(static("verifier", pass)))
	rep, err := f.p.Run(context.Background(), "make a")
	if err != nil || !rep.Passed {
		t.Fatalf("run: %v %+v", err, rep)
	}
	if !readOnly["planner"] || !readOnly["verifier"] || readOnly["worker"] {
		t.Errorf("read-only by role: %v", readOnly)
	}
}
