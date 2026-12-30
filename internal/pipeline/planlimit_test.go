// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// A worker whose plan ran out stops the run after its wave, with the CLI's
// reset time, instead of retrying or starting later waves.
func TestPlanLimitStopsTheRun(t *testing.T) {
	planner := static("p", `{"summary":"s","tasks":[{"id":"t1","title":"one","instructions":"i","acceptance":"a"},{"id":"t2","title":"two","instructions":"i","acceptance":"a","depends_on":["t1"]}]}`)
	var calls atomic.Int32
	worker := agent.Func{ID: "codex-login", F: func(context.Context, agent.Request) (agent.Result, error) {
		calls.Add(1)
		return agent.Result{}, fmt.Errorf("agent codex-login: %w: You've hit your usage limit. Try again at Dec 30th, 3:12 AM.", agent.ErrPlanLimit)
	}}
	f := setup(t, &config.Config{MaxAttempts: 3, MaxRounds: 2}, planner, worker, nil, static("v", pass))
	rep, err := f.p.Run(context.Background(), "goal")
	if !errors.Is(err, agent.ErrPlanLimit) || !strings.Contains(err.Error(), "Try again at Dec 30th") {
		t.Fatalf("err: %v", err)
	}
	if calls.Load() != 1 || rep.Passed {
		t.Errorf("one call, then stop: calls=%d passed=%v", calls.Load(), rep.Passed)
	}
}
