// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The relay pipeline as a solver, its orchestration telemetry, and ablations.

package eval

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/clip"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/ledger"
	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/redact"
	"github.com/chasehammett/relay/internal/workspace"
)

// Orchestration is what relay did inside one attempt, read from its own
// report. Set against the hidden-test result, it shows which parts of the
// orchestration earned their cost and whether relay's own verdict is honest.
type Orchestration struct {
	Rounds      int  `json:"rounds"`
	Planned     int  `json:"planned_tasks"`
	FixTasks    int  `json:"fix_tasks"` // created by the verifier after round 1
	Landed      int  `json:"landed"`
	FirstTry    int  `json:"landed_first_try"`
	AfterRetry  int  `json:"landed_after_retry"` // worker, attempt > 1
	Escalated   int  `json:"landed_via_escalation"`
	Failed      int  `json:"failed"`
	Skipped     int  `json:"skipped"`
	Redone      int  `json:"conflict_redos"`
	GatesPass   bool `json:"gates_pass"`
	VerdictPass bool `json:"verifier_pass"`
	SelfPass    bool `json:"self_pass"` // relay's own final verdict: gates and verifier both passed

	VerifierSummary string `json:"verifier_summary,omitempty"`
	// VerifierEvidence is how the final verdict stood after relay checked
	// its citations (grounded, ungrounded, none); Unverified counts the
	// requirements it could not confirm either way.
	VerifierEvidence string `json:"verifier_evidence,omitempty"`
	Unverified       int    `json:"unverified_requirements,omitempty"`
	// VerifierRequirements are the final verdict's checked judgements, with
	// their citations, so a reviewer sees exactly what relay relied on.
	VerifierRequirements []pipeline.RequirementFinding `json:"verifier_requirements,omitempty"`
	VerifierSkipped      bool                          `json:"verifier_skipped,omitempty"`
	HeldCandidates       int                           `json:"held_candidates,omitempty"`
	// StrayDiscarded counts uncommitted paths cleared from the integration
	// checkout before merges. TaskErrors holds each task that did not land's
	// error, redacted and clipped, such as a merge Git refused.
	StrayDiscarded int `json:"stray_discarded,omitempty"`
	// TeamTookOver: a solo_first run's solo attempt did not pass and the
	// planner's team took round 2.
	TeamTookOver     bool                  `json:"team_took_over,omitempty"`
	TaskErrors       []string              `json:"task_errors,omitempty"`
	CandidatePatches []workspace.Candidate `json:"candidate_patches,omitempty"`

	CallRetries  int `json:"call_retries"`
	Fallbacks    int `json:"fallbacks"`
	BreakerTrips int `json:"breaker_trips"`

	LandedBy map[string]int `json:"landed_by,omitempty"` // agent -> tasks it landed
	Routed   int            `json:"routed_by_difficulty"`
}

// sanitizedRequirements copies a verdict's judgements for the results file,
// redacted and clipped, without touching the report they came from.
func sanitizedRequirements(in []pipeline.RequirementFinding) []pipeline.RequirementFinding {
	var out []pipeline.RequirementFinding
	for _, f := range in {
		f.Text, f.Why, f.Missing = clip.Text(redact.String(f.Text), 300), redact.String(f.Why), clip.Text(redact.String(f.Missing), 300)
		ev := make([]pipeline.Evidence, len(f.Evidence))
		for i, e := range f.Evidence {
			e.Ref, e.Note = clip.Text(redact.String(e.Ref), 200), redact.String(e.Note)
			ev[i] = e
		}
		f.Evidence = ev
		out = append(out, f)
	}
	return out
}

func orchestrationFrom(rep *pipeline.Report) *Orchestration {
	o := &Orchestration{Rounds: rep.Rounds, Planned: len(rep.Plan.Tasks), GatesPass: rep.GatesPassed,
		VerdictPass: rep.Verdict.Pass, SelfPass: rep.Passed, CallRetries: rep.Resilience.CallRetries,
		Fallbacks: rep.Resilience.Fallbacks, BreakerTrips: rep.Resilience.BreakerTrips}
	summary := []rune(strings.TrimSpace(redact.String(rep.Verdict.Summary)))
	if len(summary) > 600 {
		summary = append(summary[:600], '…')
	}
	o.VerifierSummary, o.VerifierSkipped, o.TeamTookOver = string(summary), rep.VerifierSkipped, rep.TeamTookOver
	o.VerifierEvidence, o.Unverified = rep.Verdict.Evidence, len(rep.Verdict.Unverified())
	o.VerifierRequirements = sanitizedRequirements(rep.Verdict.Requirements)
	for _, t := range rep.Outcomes {
		if t.Candidate != nil {
			o.HeldCandidates++
		}
		o.StrayDiscarded += len(t.Stray)
		if t.Status != pipeline.StatusMerged && t.Error != "" && len(o.TaskErrors) < 8 {
			o.TaskErrors = append(o.TaskErrors, t.Task.ID+": "+clip.Text(redact.String(t.Error), 300))
		}
		if t.Round > 1 {
			o.FixTasks++
		}
		if t.Redone {
			o.Redone++
		}
		if strings.HasPrefix(t.Route, "difficulty:") {
			o.Routed++
		}
		switch t.Status {
		case pipeline.StatusMerged:
			o.Landed++
			if o.LandedBy == nil {
				o.LandedBy = map[string]int{}
			}
			o.LandedBy[t.Agent]++
			switch {
			case t.Escalated:
				o.Escalated++
			case t.Attempts > 1:
				o.AfterRetry++
			default:
				o.FirstTry++
			}
		case pipeline.StatusSkipped:
			o.Skipped++
		default:
			o.Failed++
		}
	}
	return o
}

// RolesFactory builds the agents for one attempt.
type RolesFactory func(ctx context.Context) (config.RoleAgents, error)

// ConfigRoles builds roles from a relay.json.
func ConfigRoles(cfg *config.Config) RolesFactory {
	return func(ctx context.Context) (config.RoleAgents, error) { return config.BuildRoles(ctx, cfg) }
}

// RelaySolver is relay itself as a solver: planner, workers with gates and retries, verifier.
type RelaySolver struct {
	ID           string
	Cfg          *config.Config
	Roles        RolesFactory
	candidateDir string
}

func (s *RelaySolver) Name() string { return s.ID }

func (s *RelaySolver) Solve(ctx context.Context, in *Instance, dir string, seed int) Attempt {
	start := time.Now()
	roles, err := s.Roles(ctx)
	if err != nil {
		return Attempt{Err: err}
	}
	repo, err := workspace.Open(ctx, dir, fmt.Sprintf("eval-%d", seed))
	if err != nil {
		return Attempt{Err: err}
	}
	defer repo.Close(context.Background())
	if err := os.MkdirAll(repo.RunDir(), 0o755); err != nil {
		return Attempt{Err: err}
	}
	led, err := ledger.Open(filepath.Join(repo.RunDir(), "ledger.jsonl"))
	if err != nil {
		return Attempt{Err: err}
	}
	// The ledger lives in a throwaway checkout; cost is read from it in memory,
	// so a failed close loses nothing.
	defer func() { _ = led.Close() }()
	p := &pipeline.Pipeline{Cfg: s.Cfg, Planner: roles.Planner, Worker: roles.Worker,
		Escalation: roles.Escalation, Verifier: roles.Verifier, Fallbacks: roles.Fallbacks, Advisors: roles.Advisors, Repo: repo, Ledger: led}
	p.Pool, p.Routes = narrowRouting(roles, s.Cfg)
	rep, runErr := p.Run(ctx, in.ProblemStatement)
	builders := p.BuilderStats()
	a := Attempt{CostUSD: led.Total(), Duration: time.Since(start), Err: runErr, Harness: &builders}
	if rep != nil {
		a.Orch = orchestrationFrom(rep)
		if s.candidateDir != "" && a.Orch.HeldCandidates > 0 {
			patches, err := archiveCandidates(s.candidateDir, repo.RunDir(), rep.Outcomes)
			a.Orch.CandidatePatches = patches
			a.Err = errors.Join(a.Err, err)
		}
	}
	// Whatever landed on the integration branch is the answer, passed or not:
	// the hidden tests, not relay's own verdict, decide.
	a.Patch, err = git(ctx, dir, "diff", "--binary", in.BaseCommit, repo.Integration)
	if err != nil && a.Err == nil {
		a.Err = err
	}
	return a
}

// Ablations returns the full pipeline, one variant per orchestration feature
// switched off, and single-agent baselines for the worker and the strongest
// configured agent. Run them on the same tasks and the paired comparisons
// show what each piece of the orchestration contributes.
func Ablations(ctx context.Context, name string, cfg *config.Config, roles RolesFactory) ([]Solver, error) {
	variant := func(suffix string, mod func(c *config.Config)) Solver {
		c := *cfg
		mod(&c)
		return &RelaySolver{ID: name + suffix, Cfg: &c, Roles: roles}
	}
	out := []Solver{
		variant("", func(*config.Config) {}),
		variant("-no-retry", func(c *config.Config) { c.MaxAttempts = 1 }),
		variant("-no-verify-loop", func(c *config.Config) { c.MaxRounds = 1 }),
		variant("-bare", func(c *config.Config) { c.MaxAttempts, c.EscalationAttempts, c.MaxRounds = 1, 0, 1 }),
	}
	r, err := roles(ctx)
	if err != nil {
		return nil, err
	}
	if len(cfg.Routing.Pool) > 1 {
		out = append(out, variant("-single-worker", func(c *config.Config) { c.Routing.Pool = nil }))
	}
	if cfg.Routing.RotateOnRetry && len(cfg.Routing.Pool) > 1 {
		out = append(out, variant("-no-rotation", func(c *config.Config) { c.Routing.RotateOnRetry = false }))
	}
	if len(cfg.Routing.ByDifficulty) > 0 {
		out = append(out, variant("-no-routing", func(c *config.Config) { c.Routing.ByDifficulty = nil }))
	}
	if r.Escalation != nil && cfg.EscalationAttempts > 0 {
		out = append(out, variant("-no-escalation", func(c *config.Config) { c.EscalationAttempts = 0 }))
	}
	out = append(out, &Solo{ID: "solo-" + r.Worker.Name(), Agent: r.Worker})
	strong := r.Escalation
	if strong == nil {
		strong = r.Planner
	}
	if strong.Name() != r.Worker.Name() {
		out = append(out, &Solo{ID: "solo-" + strong.Name(), Agent: strong})
	}
	return out, nil
}

// narrowRouting keeps only the pool members and routes this solver's config
// asks for. Ablations share one roles factory but switch pooling and routing
// off in their own config copy; this is where that takes effect.
func narrowRouting(r config.RoleAgents, cfg *config.Config) ([]agent.Agent, map[string]agent.Agent) {
	byName := map[string]agent.Agent{}
	for _, a := range r.Pool {
		byName[a.Name()] = a
	}
	var pool []agent.Agent
	for _, name := range cfg.Routing.Pool {
		if a, ok := byName[name]; ok {
			pool = append(pool, a)
		}
	}
	if len(pool) == 0 {
		pool = []agent.Agent{r.Worker}
	}
	routes := map[string]agent.Agent{}
	for level := range cfg.Routing.ByDifficulty {
		if a, ok := r.Routes[level]; ok {
			routes[level] = a
		}
	}
	return pool, routes
}
