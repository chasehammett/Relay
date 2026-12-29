// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// solo_first: when the one worker's attempt passes the gates and the
// verifier, the planner is never called.
func TestSoloFirstPassesWithoutAPlanner(t *testing.T) {
	var planned, worked atomic.Int32
	planner := agent.Func{ID: "p", F: func(context.Context, agent.Request) (agent.Result, error) {
		planned.Add(1)
		return agent.Result{}, nil
	}}
	worker := agent.Func{ID: "w", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
		worked.Add(1)
		if !strings.Contains(req.Prompt, "make hello.txt") || req.Task != "solo" {
			t.Errorf("the solo task should carry the goal: task %q\n%s", req.Task, req.Prompt)
		}
		return agent.Result{Output: "done"}, writeFile(req.Dir, "hello.txt", "hi\n")
	}}
	f := setup(t, &config.Config{SoloFirst: true, MaxAttempts: 1, MaxRounds: 2}, planner, worker, nil, static("v", pass))
	rep, err := f.p.Run(context.Background(), "make hello.txt")
	if err != nil || !rep.Passed || !rep.Plan.Solo || rep.TeamTookOver {
		t.Fatalf("want a solo pass: %v %+v", err, rep)
	}
	if planned.Load() != 0 || worked.Load() != 1 {
		t.Fatalf("planner %d calls, worker %d calls", planned.Load(), worked.Load())
	}
	if got := branchFile(t, f.repoDir, rep.Integration, "hello.txt"); got != "hi\n" {
		t.Fatalf("integration has %q", got)
	}
}

// When the solo attempt does not pass, the planner plans round 2 with the
// verifier's reasons, and the team's tasks finish the job.
func TestSoloFirstHandsOverToTheTeam(t *testing.T) {
	var plannerPrompt string
	planner := agent.Func{ID: "p", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
		plannerPrompt = req.Prompt
		return agent.Result{Output: `{"summary":"fix it","tasks":[{"id":"t1","title":"second file","instructions":"add world.txt","acceptance":"exists"}]}`}, nil
	}}
	worker := agent.Func{ID: "w", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
		if req.Task == "solo" {
			return agent.Result{Output: "done"}, writeFile(req.Dir, "hello.txt", "hi\n")
		}
		if req.Task != "r2-t1" {
			t.Errorf("round 2 task id %q", req.Task)
		}
		return agent.Result{Output: "done"}, writeFile(req.Dir, "world.txt", "world\n")
	}}
	var verdicts atomic.Int32
	verifier := agent.Func{ID: "v", F: func(context.Context, agent.Request) (agent.Result, error) {
		if verdicts.Add(1) == 1 {
			return agent.Result{Output: `{"pass": false, "summary": "world.txt is missing", "issues": [{"title": "add world.txt", "detail": "the goal asks for both files"}]}`}, nil
		}
		return agent.Result{Output: pass}, nil
	}}
	f := setup(t, &config.Config{SoloFirst: true, MaxAttempts: 1, MaxRounds: 2}, planner, worker, nil, verifier)
	rep, err := f.p.Run(context.Background(), "make hello.txt and world.txt")
	if err != nil || !rep.Passed || !rep.TeamTookOver || rep.Plan.Solo || rep.Rounds != 2 {
		t.Fatalf("want the team to finish in round 2: %v passed=%v took=%v rounds=%d", err, rep.Passed, rep.TeamTookOver, rep.Rounds)
	}
	for _, want := range []string{"make hello.txt and world.txt", "did not pass", "world.txt is missing", "- add world.txt"} {
		if !strings.Contains(plannerPrompt, want) {
			t.Errorf("planner prompt lacks %q:\n%s", want, plannerPrompt)
		}
	}
	if branchFile(t, f.repoDir, rep.Integration, "hello.txt") != "hi\n" || branchFile(t, f.repoDir, rep.Integration, "world.txt") != "world\n" {
		t.Fatal("both the solo change and the team's change should be on integration")
	}
}

// With one round, the solo attempt is all there is.
func TestSoloFirstWithOneRoundDoesNotPlan(t *testing.T) {
	var planned atomic.Int32
	planner := agent.Func{ID: "p", F: func(context.Context, agent.Request) (agent.Result, error) {
		planned.Add(1)
		return agent.Result{}, nil
	}}
	worker := agent.Func{ID: "w", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
		return agent.Result{Output: "done"}, writeFile(req.Dir, "a.txt", "a\n")
	}}
	f := setup(t, &config.Config{SoloFirst: true, MaxAttempts: 1, MaxRounds: 1}, planner, worker, nil, static("v", `{"pass": false, "summary": "no", "issues": [{"title": "x"}]}`))
	rep, _ := f.p.Run(context.Background(), "goal")
	if rep.Passed || rep.TeamTookOver || planned.Load() != 0 {
		t.Fatalf("passed=%v took=%v planned=%d", rep.Passed, rep.TeamTookOver, planned.Load())
	}
}

// A solo worker that never gets a change through the gates ends the run:
// the team of the same workers is not paid to repeat it, unless asked.
func TestSoloFirstStopsWhenTheSoloWorkerFails(t *testing.T) {
	for _, after := range []bool{false, true} {
		var planned atomic.Int32
		planner := agent.Func{ID: "p", F: func(context.Context, agent.Request) (agent.Result, error) {
			planned.Add(1)
			return agent.Result{Output: `{"summary":"s","tasks":[{"id":"t1","title":"t","instructions":"i","acceptance":"a"}]}`}, nil
		}}
		worker := agent.Func{ID: "w", F: func(_ context.Context, req agent.Request) (agent.Result, error) {
			return agent.Result{Output: "done"}, writeFile(req.Dir, "bad.txt", "x\n")
		}}
		cfg := &config.Config{SoloFirst: true, MaxAttempts: 1, MaxRounds: 2, TeamAfterFailedSolo: after,
			Gates: []config.Gate{{Name: "never", Run: "exit 1"}}}
		f := setup(t, cfg, planner, worker, nil, static("v", pass))
		rep, err := f.p.Run(context.Background(), "goal")
		if err != nil || rep.Passed {
			t.Fatalf("after=%v: %v passed=%v", after, err, rep.Passed)
		}
		if !after && (rep.TeamTookOver || planned.Load() != 0 || !strings.Contains(rep.SoloStopped, "team_after_failed_solo")) {
			t.Errorf("stop: took=%v planned=%d stopped=%q", rep.TeamTookOver, planned.Load(), rep.SoloStopped)
		}
		if after && (!rep.TeamTookOver || planned.Load() == 0 || rep.SoloStopped != "") {
			t.Errorf("opted in: took=%v planned=%d stopped=%q", rep.TeamTookOver, planned.Load(), rep.SoloStopped)
		}
	}
}
