// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// The RTX 5090 clamp retest, in the pipeline: the planner edited the
// integration checkout (relay's harness refuses that, but a CLI agent with
// no read-only mode can ignore it), and the worker's correct fix was then
// refused by Git and lost. The fix must land and the stray edit be logged.
func TestPlannerEditDoesNotBlockTheFix(t *testing.T) {
	plan := `{"summary":"fix clamp","tasks":[{"id":"t1","title":"clamp","instructions":"return upper","acceptance":"tests pass"}]}`
	planner := agent.Func{ID: "p", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
		if !req.ReadOnly {
			t.Error("the planner's call must be read-only")
		}
		// Misbehaves anyway, in the integration checkout it was given.
		if err := writeFile(req.Dir, "clamp.go", "return min(v, upper)\n"); err != nil {
			return agent.Result{}, err
		}
		return agent.Result{Output: plan}, nil
	}}
	worker := agent.Func{ID: "w", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
		return agent.Result{Output: "done"}, writeFile(req.Dir, "clamp.go", "return upper\n")
	}}
	var log bytes.Buffer
	f := setup(t, &config.Config{MaxAttempts: 1, MaxRounds: 1}, planner, worker, nil, static("v", pass))
	f.p.Log = &log
	rep, err := f.p.Run(context.Background(), "fix the clamp")
	if err != nil {
		t.Fatal(err)
	}
	if got := branchFile(t, f.repoDir, rep.Integration, "clamp.go"); got != "return upper\n" {
		t.Fatalf("integration has %q, want the worker's fix\n%s", got, log.String())
	}
	if len(rep.Outcomes) != 1 || strings.Join(rep.Outcomes[0].Stray, ",") != "clamp.go" {
		t.Fatalf("the outcome should list the stray path: %+v", rep.Outcomes)
	}
	if !strings.Contains(log.String(), "discarded uncommitted changes in the integration checkout before merging: clamp.go") {
		t.Fatalf("the stray edit was not reported:\n%s", log.String())
	}
}
