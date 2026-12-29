// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Planner stage: ask for a plan and validate it, with one retry on bad output.

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chasehammett/relay/internal/clip"
	"github.com/chasehammett/relay/internal/telemetry"
	"go.opentelemetry.io/otel/trace"
)

// PlanOnly asks the planner for a validated plan without running anything else.
func (p *Pipeline) PlanOnly(ctx context.Context, goal string) (Plan, error) {
	files, err := p.Repo.Files(ctx)
	if err != nil {
		return Plan{}, err
	}
	ctx, span := telemetry.Tracer().Start(ctx, telemetry.OpPlan+" "+p.Planner.Name(), trace.WithAttributes(
		telemetry.OperationName.String(telemetry.OpPlan), telemetry.AgentName.String(p.Planner.Name())))
	defer span.End()
	prompt := plannerPrompt(goal, clip.Marked(files, 20000), p.Cfg.MaxTasks)
	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		res, err := p.call(ctx, p.Planner, "planner", "", attempt, prompt, p.Repo.IntegDir)
		if err != nil {
			return Plan{}, err
		}
		var plan Plan
		if err := decodeJSON(res.Output, &plan); err != nil {
			lastErr = fmt.Errorf("planner output was not valid JSON: %w", err)
		} else if err := plan.Validate(); err != nil {
			lastErr = fmt.Errorf("planner produced an invalid plan: %w", err)
		} else if max := p.Cfg.MaxTasks; max > 0 && len(plan.Tasks) > max {
			lastErr = fmt.Errorf("planner produced %d tasks; at most %d are allowed, so combine related work into fewer tasks", len(plan.Tasks), max)
		} else {
			return plan, nil
		}
		prompt += "\n\nYour previous reply was rejected: " + lastErr.Error() + "\nReply again with only valid JSON."
	}
	return Plan{}, &PlanRejected{Err: lastErr}
}

// PlanRejected is a planner that answered, but never with a usable plan.
// It is the model's failure, not the run's: a run falls back to one worker
// taking the whole goal rather than ending with nothing.
type PlanRejected struct{ Err error }

func (e *PlanRejected) Error() string { return e.Err.Error() }
func (e *PlanRejected) Unwrap() error { return e.Err }

// soloPlan hands one worker the whole goal.
func soloPlan(goal, summary string) Plan {
	return Plan{Solo: true, Summary: summary, Tasks: []Task{{
		ID: "solo", Title: "Do the whole goal", Instructions: goal,
		Acceptance: "The goal is met and the project's checks pass.",
	}}}
}

// firstPlan is round 1's plan: the planner's, or for solo_first one task
// that hands a worker the whole goal.
func (p *Pipeline) firstPlan(ctx context.Context, goal string) (Plan, error) {
	if !p.Cfg.SoloFirst {
		p.logf("planning with %s...", p.Planner.Name())
		plan, err := p.PlanOnly(ctx, goal)
		var rejected *PlanRejected
		if errors.As(err, &rejected) {
			p.logf("the planner gave no usable plan (%v); one worker takes the whole goal instead", rejected.Err)
			plan = soloPlan(goal, "The planner gave no usable plan, so one worker takes the whole goal.")
			plan.Solo = false // no team to hand over to: this is the plan
			return plan, nil
		}
		return plan, err
	}
	p.logf("solo first: one worker takes the whole goal; the team takes over only if its work lands and is refused")
	return soloPlan(goal, "One worker tries the whole goal first."), nil
}

// teamTakesOver plans round 2 of a solo_first run whose solo attempt did
// not pass. The planner sees the code as the attempt left it and why it
// did not pass, and its plan replaces the solo one.
// soloStop says why the team should not take over a failed solo attempt,
// or "" when it should: the solo worker never got its change through the
// gates, so a team of the same workers would most likely repeat it. A
// different escalation agent already had its turn inside the attempts.
func (p *Pipeline) soloStop(rep *Report) string {
	if p.Cfg.TeamAfterFailedSolo {
		return ""
	}
	for _, o := range rep.Outcomes {
		if o.Task.ID == "solo" && o.Status == StatusMerged {
			return ""
		}
	}
	return "the solo worker did not get a change through the checks on any attempt; stopping instead of handing the same work to a team of the same workers (set team_after_failed_solo to try anyway)"
}

func (p *Pipeline) teamTakesOver(ctx context.Context, rep *Report) ([]Task, error) {
	var why strings.Builder
	fmt.Fprintf(&why, "%s\n\nA first attempt by a single agent did not pass. The checkout holds whatever of it landed.", rep.Goal)
	if s := strings.TrimSpace(rep.Verdict.Summary); s != "" {
		fmt.Fprintf(&why, "\nWhy it did not pass: %s", s)
	}
	for _, is := range rep.Verdict.Issues {
		fmt.Fprintf(&why, "\n- %s", is.Title)
	}
	if !rep.GatesPassed && !rep.VerifierSkipped {
		why.WriteString("\nThe project's checks fail on it.")
	}
	p.logf("solo attempt did not pass; planning with %s for the team...", p.Planner.Name())
	plan, err := p.PlanOnly(ctx, why.String())
	var rejected *PlanRejected
	if errors.As(err, &rejected) {
		p.logf("the planner gave no usable plan (%v); one worker tries again with the reasons", rejected.Err)
		plan, err = soloPlan(why.String(), "The planner gave no usable plan, so one worker tries again."), nil
		plan.Solo = false
	}
	if err != nil {
		return nil, err
	}
	understanding := rep.Plan.Understanding
	if plan.Understanding != "" {
		understanding = plan.Understanding
	}
	rep.Plan = plan
	rep.TeamTookOver = true
	p.understanding = understanding
	tasks := make([]Task, len(plan.Tasks))
	for i, t := range plan.Tasks {
		t.ID = "r2-" + t.ID // round-2 ids never collide with "solo"
		for j, d := range t.DependsOn {
			t.DependsOn[j] = "r2-" + d
		}
		tasks[i] = t
	}
	return tasks, nil
}
