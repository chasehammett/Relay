// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The pipeline type, its report, and the round loop.

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/gates"
	"github.com/chasehammett/relay/internal/ledger"
	"github.com/chasehammett/relay/internal/proof"
	"github.com/chasehammett/relay/internal/redact"
	"github.com/chasehammett/relay/internal/team"
	"github.com/chasehammett/relay/internal/telemetry"
	"github.com/chasehammett/relay/internal/workspace"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Status of a task at the end of a run.
const (
	StatusMerged  = "merged"
	StatusFailed  = "failed"
	StatusSkipped = "skipped" // a dependency failed
	// StatusInterrupted marks a task cut off by cancellation (Ctrl-C). It is
	// not a failure: Resume runs it again.
	StatusInterrupted = "interrupted"
	// StatusOverwritten: the task merged, but a later merge in the same wave
	// replaced its change. It counts as not landed and is redone.
	StatusOverwritten = "overwritten"
)

type Outcome struct {
	Task     Task   `json:"task"`
	Round    int    `json:"round"`
	Status   string `json:"status"`
	Agent    string `json:"agent,omitempty"`
	Attempts int    `json:"attempts"`
	Branch   string `json:"branch,omitempty"`
	Error    string `json:"error,omitempty"`
	// Escalated is true when the attempt that landed came from the escalation agent.
	Escalated bool `json:"escalated,omitempty"`
	// Redone is true when a merge conflict forced the task to restart on a newer tip.
	Redone bool `json:"redone,omitempty"`
	// Recovered means the task merged after the last checkpoint and resume
	// found it on the integration branch rather than running it again.
	Recovered bool `json:"recovered,omitempty"`
	// Route says how the worker was chosen: "pool" or "difficulty:<level>".
	Route string `json:"route,omitempty"`
	// Candidate is a local unverified patch held outside the integration branch.
	Candidate *workspace.Candidate `json:"candidate,omitempty"`
	TurnLimit bool                 `json:"turn_limit,omitempty"`
	// Stray lists uncommitted paths found in the integration checkout and
	// discarded before this task's merge (see workspace.Repo.Merge).
	Stray []string `json:"stray,omitempty"`
	// FailedAt names relay's own step where the task failed, when it was
	// not the agent: "commit" or "merge". A failed merge of a good change is
	// relay's failure, not the model's.
	FailedAt string `json:"failed_at,omitempty"`

	budgetHit bool
	limitHit  bool // the agent's monthly plan ran out of usage
}

type Report struct {
	RunID       string    `json:"run_id"`
	Goal        string    `json:"goal"`
	Base        string    `json:"base"`
	Integration string    `json:"integration_branch"`
	Plan        Plan      `json:"plan"`
	Outcomes    []Outcome `json:"outcomes"`
	Rounds      int       `json:"rounds"`
	// RoundTasks are the tasks of the current round, kept so an interrupted
	// run can be resumed exactly where it stopped.
	RoundTasks      []Task          `json:"round_tasks,omitempty"`
	GatesPassed     bool            `json:"gates_passed"`
	Verdict         Verdict         `json:"verdict"`
	Passed          bool            `json:"passed"`
	VerifierSkipped bool            `json:"verifier_skipped,omitempty"`
	Resilience      ResilienceStats `json:"resilience"`
	// State is the run's state machine position (see state.go).
	State   string  `json:"state"`
	CostUSD float64 `json:"metered_cost_usd"`
	// Config is the config file the run used, so resume can find it.
	Config string `json:"config,omitempty"`
	// Team is what the team channel carried, when the team was on.
	Team *TeamStats `json:"team,omitempty"`
	// Proof is the last round's evidence that the change works, when the
	// config has a proof command.
	Proof *proof.Proof `json:"proof,omitempty"`
	// StartedAt is when the run began; resume keeps it.
	StartedAt time.Time `json:"started_at,omitzero"`
	// ChecksAt is the integration revision the last gates, proof and
	// verifier ran at. Evidence for any other revision is stale.
	ChecksAt string `json:"checks_at,omitempty"`
	// TeamTookOver is set when a solo_first run's solo attempt did not pass
	// and the planner planned the team's round.
	TeamTookOver bool `json:"team_took_over,omitempty"`
	// SoloStopped says why a solo_first run ended after round 1 without
	// handing the goal to the team.
	SoloStopped string `json:"solo_stopped,omitempty"`
	// Builders is what relay's harness did across the run's worker calls
	// (turns, tool calls and their failures, edits, checks), for finding
	// out where a run's time and money went.
	Builders *agent.HarnessStats `json:"builders,omitempty"`
}

// ErrBudget stops the run once metered spend reaches the configured budget.
var ErrBudget = errors.New("budget exhausted")

type Pipeline struct {
	Cfg        *config.Config
	Planner    agent.Agent
	Worker     agent.Agent
	Escalation agent.Agent // may be nil
	Verifier   agent.Agent
	Repo       *workspace.Repo
	Ledger     *ledger.Ledger
	Log        io.Writer

	// Fallbacks maps an agent's name to the agent that replaces it when it
	// keeps failing. Sleep is the backoff wait; tests replace it.
	Fallbacks map[string]agent.Agent
	// FallbackOrder is tried after Fallbacks, cheapest first
	// (resilience.auto_fallback); each is built only when reached.
	FallbackOrder []agent.Agent
	// Pool is the set of workers tasks are spread across (default: Worker).
	// Routes sends tasks of a given difficulty to a specific worker.
	Pool   []agent.Agent
	Routes map[string]agent.Agent
	// Advisors answer teammates' questions when Cfg.Team is enabled.
	Advisors map[string]agent.Agent
	// TeamBoard, if set, is the channel to use instead of the run's own
	// (the factory floor's); TeamPrefix then prefixes every member's name.
	TeamBoard  *team.Board
	TeamPrefix string
	// OnCheckpoint, if set, is called with the report whenever it changes
	// meaningfully: after planning, after each wave, and at the end.
	OnCheckpoint func(*Report)
	Sleep        func(context.Context, time.Duration) error
	// OnEvent receives every run and task state change (see state.go), one
	// at a time. OnInvalidTransition is told about any illegal one.
	OnEvent func(Event)
	// OnTrace, if set, receives each step of relay's harness inside every
	// agent call (tool calls, repairs, checks), tagged with the call's role
	// and task. The factory shows them live.
	OnTrace func(role, task string, e agent.HarnessEvent)

	// builders totals the harness counts of every builder call (workers and
	// escalations), so a benchmark can say why builders failed to edit.
	builders struct {
		sync.Mutex
		stats agent.HarnessStats
	}
	// ConfigPath is recorded in the report for resume.
	ConfigPath          string
	OnInvalidTransition func(Event)

	goal string
	// understanding is the goal in the planner's words, for every worker.
	understanding string
	nextSlot      int // round-robin position in the worker pool
	logMu         sync.Mutex
	resilience    resilienceState
	spend         spendTracker
	stateMu       sync.Mutex
	taskState     map[string]string // "round/id" -> state
	eventMu       sync.Mutex
	events        []Event
	board         *team.Board // the run's team channel; nil when the team is off
	team          teamState
}

func (p *Pipeline) logf(format string, args ...any) {
	if p.Log == nil {
		return
	}
	p.logMu.Lock()
	defer p.logMu.Unlock()
	fmt.Fprintln(p.Log, redact.String(fmt.Sprintf(format, args...)))
}

// callOnce runs one agent call, records it in the ledger and a trace span,
// and enforces the budget. Resilience (retries, fallbacks, breaker) wraps it
// in resilience.go.
func (p *Pipeline) callOnce(ctx context.Context, a agent.Agent, c callInfo) (agent.Result, error) {
	if err := p.overBudget(0); err != nil {
		return agent.Result{}, err
	}
	id := p.spend.start()
	defer p.spend.end(id)
	req := agent.Request{Role: c.role, Task: c.task, Prompt: c.prompt, Dir: c.dir, Check: c.check, Team: c.member,
		// Planning and judging never need to change the code, and a verifier
		// that could edit the work it reviews could also pass it.
		// Advisors only answer questions about the code.
		ReadOnly: c.role == "planner" || c.role == "verifier" || c.role == "advisor",
		// A builder that says it is done without changing a file is asked once more.
		ExpectEdits: c.role == "worker" || c.role == "escalation"}
	if p.Cfg.BudgetUSD > 0 {
		// Checked after every model turn, counting what other calls running
		// right now have spent so far, so a long tool loop or several
		// parallel workers cannot run far past the budget.
		req.Spend = func(cost float64) error {
			p.spend.set(id, cost)
			return p.overBudget(0)
		}
	}
	ctx, span := startAgentSpan(ctx, a, c)
	req.Trace = p.harnessTrace(span, c)
	res, err := a.Run(ctx, req)
	defer endAgentSpan(span, res, err)
	res.Agent = a.Name()
	if req.ExpectEdits && res.Harness != nil {
		p.builders.Lock()
		p.builders.stats.Add(res.Harness)
		p.builders.Unlock()
	}
	sc := span.SpanContext()
	e := ledger.Entry{RunID: p.Repo.RunID, TraceID: sc.TraceID().String(), SpanID: sc.SpanID().String(),
		Role: c.role, Agent: a.Name(), Task: c.task, Attempt: c.attempt,
		DurationMS: res.Duration.Milliseconds(), InTokens: res.InputTokens, CachedTokens: res.CachedTokens,
		OutTokens: res.OutputTokens, CostUSD: res.CostUSD, OK: err == nil}
	if err != nil {
		e.Note = redact.String(firstLine(err.Error()))
	}
	p.Ledger.Add(e)
	return res, err
}

// overBudget reports ErrBudget once settled spend plus in-flight spend
// reaches the budget.
func (p *Pipeline) overBudget(extra float64) error {
	b := p.Cfg.BudgetUSD
	if b <= 0 {
		return nil
	}
	if spent := p.Ledger.Total() + p.spend.total() + extra; spent >= b {
		return fmt.Errorf("%w ($%.2f of $%.2f)", ErrBudget, spent, b)
	}
	return nil
}

// spendTracker holds the running cost of calls still in flight.
type spendTracker struct {
	mu   sync.Mutex
	next int
	cost map[int]float64
}

func (s *spendTracker) start() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cost == nil {
		s.cost = map[int]float64{}
	}
	s.next++
	s.cost[s.next] = 0
	return s.next
}

func (s *spendTracker) set(id int, c float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.cost[id]; ok {
		s.cost[id] = c
	}
}

// end forgets a call; its final cost is in the ledger by then.
func (s *spendTracker) end(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cost, id)
}

func (s *spendTracker) total() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := 0.0
	for _, c := range s.cost {
		t += c
	}
	return t
}

// Run executes the whole pipeline: plan, then rounds of tasks and
// verification. The report is checkpointed as it goes (see OnCheckpoint), so
// an interrupted run can be continued with Resume.
func (p *Pipeline) Run(ctx context.Context, goal string) (*Report, error) {
	p.goal = goal
	rep := &Report{RunID: p.Repo.RunID, Goal: goal, Base: p.Repo.Base, Integration: p.Repo.Integration, Config: p.ConfigPath,
		StartedAt: time.Now().UTC()}
	ctx, end := p.startWorkflow(ctx, rep)
	defer end()
	ctx = gates.WithBase(ctx, p.Repo.Base)

	p.runTo(ctx, rep, RunPlanning, "")
	plan, err := p.firstPlan(ctx, goal)
	if err != nil {
		p.finish(ctx, rep, err)
		return rep, err
	}
	rep.Plan = plan
	p.understanding = plan.Understanding
	if plan.Understanding != "" {
		p.logf("the goal, as the planner understood it: %s", plan.Understanding)
	}
	p.logf("plan: %s (%d tasks)", plan.Summary, len(plan.Tasks))
	for _, t := range plan.Tasks {
		p.logf("  %s  %s  deps=%v", t.ID, t.Title, t.DependsOn)
	}
	rep.Rounds, rep.RoundTasks = 1, plan.Tasks
	p.postPlan(1, plan, plan.Tasks)
	p.runTo(ctx, rep, RunRunning, fmt.Sprintf("round 1: %d tasks", len(plan.Tasks)))
	p.checkpoint(rep)
	err = p.rounds(ctx, rep)
	p.finish(ctx, rep, err)
	return rep, err
}

// startWorkflow opens the root trace span; the returned func closes it with
// the run's totals.
func (p *Pipeline) startWorkflow(ctx context.Context, rep *Report) (context.Context, func()) {
	ctx, span := telemetry.Tracer().Start(ctx, telemetry.OpInvokeWorkflow+" relay", trace.WithAttributes(
		telemetry.OperationName.String(telemetry.OpInvokeWorkflow),
		telemetry.AgentName.String("relay"),
		telemetry.RunID.String(p.Repo.RunID)))
	if err := p.openTeam(); err != nil {
		p.logf("%v; running without it", err)
	}
	return ctx, func() {
		p.tallyTeam(rep)
		rep.Resilience = p.resilience.snapshot()
		rep.CostUSD = p.Ledger.Total()
		p.checkpoint(rep)
		span.SetAttributes(telemetry.Passed.Bool(rep.Passed), telemetry.CostUSD.Float64(rep.CostUSD),
			attribute.Int("relay.call_retries", rep.Resilience.CallRetries),
			attribute.Int("relay.fallbacks", rep.Resilience.Fallbacks),
			attribute.Int("relay.breaker_trips", rep.Resilience.BreakerTrips),
			attribute.Int("relay.rounds", rep.Rounds))
		span.End()
	}
}

// rounds runs rep.RoundTasks for round rep.Rounds, verifies, and repeats with
// fix tasks until the run passes or the round limit is reached. Tasks that
// already have an outcome in the current round (from before an interruption)
// are not run again.
func (p *Pipeline) rounds(ctx context.Context, rep *Report) error {
	for {
		round := rep.Rounds
		tasks, skipped := pendingTasks(rep)
		rep.Outcomes = append(rep.Outcomes, skipped...)
		for _, s := range skipped {
			p.taskTo(ctx, round, s.Task.ID, StatusSkipped, s.Error)
		}
		p.logf("round %d: %d task(s)", round, len(tasks))
		_, err := p.execute(ctx, round, tasks, func(o Outcome) {
			rep.record(o)
			p.checkpoint(rep)
		})
		if err != nil {
			return err
		}
		p.runTo(ctx, rep, RunVerifying, fmt.Sprintf("round %d", round))
		passed, next, err := p.verifyRound(ctx, rep)
		if err != nil {
			return err
		}
		if passed {
			rep.Passed = true
			return nil
		}
		if round >= p.Cfg.MaxRounds {
			return nil
		}
		if rep.Plan.Solo && round == 1 {
			if why := p.soloStop(rep); why != "" {
				rep.SoloStopped = why
				p.logf("%s", why)
				return nil
			}
			if next, err = p.teamTakesOver(ctx, rep); err != nil {
				return err
			}
		}
		if len(next) == 0 {
			return nil
		}
		rep.Rounds, rep.RoundTasks = round+1, next
		p.postPlan(round+1, rep.Plan, next)
		p.runTo(ctx, rep, RunRunning, fmt.Sprintf("round %d: %d fix tasks", round+1, len(next)))
		p.checkpoint(rep)
	}
}

// BuilderStats is the total of every builder call's harness counts so far.
func (p *Pipeline) BuilderStats() agent.HarnessStats {
	p.builders.Lock()
	defer p.builders.Unlock()
	st := p.builders.stats
	st.EditFailures = maps.Clone(st.EditFailures)
	return st
}

// verifyRound gates and verifies the merged result. It reports whether the
// run passed and, if not, the next round's tasks.
func (p *Pipeline) verifyRound(ctx context.Context, rep *Report) (bool, []Task, error) {
	round := rep.Rounds
	p.logf("round %d: running gates on merged result", round)
	diff, err := p.Repo.Diff(ctx)
	if err != nil {
		return false, nil, err
	}
	rep.VerifierSkipped = strings.TrimSpace(diff) == ""
	rep.ChecksAt = ""
	if rep.VerifierSkipped {
		rep.GatesPassed = false
		rep.Verdict = Verdict{Summary: "Nothing landed on the integration branch. Verification skipped."}
		p.logf("round %d: %s", round, rep.Verdict.Summary)
		retryable := retryableOutcomes(rep, round)
		if len(retryable) == 0 {
			return false, nil, nil
		}
		return false, fixTasks(round+1, rep.Verdict, true, nil, retryable, p.Cfg.MaxFixTasks), nil
	}
	vctx, vspan := telemetry.Tracer().Start(ctx, "relay.verify", trace.WithAttributes(telemetry.Round.Int(round)))
	defer vspan.End()
	if rep.ChecksAt, err = p.Repo.Tip(ctx); err != nil {
		return false, nil, err
	}
	gres, ok := gates.Run(vctx, p.Repo.IntegDir, p.Cfg.Gates)
	rep.GatesPassed = ok
	evidence, missing := p.prove(vctx, rep, round, ok)
	p.logf("round %d: verifying with %s", round, p.Verifier.Name())
	cat := newCatalog(p.Repo.IntegDir, rep.ChecksAt, gres, rep.Proof, diff, rep.Outcomes, rep.Goal, p.recordedEvents())
	verdict, err := p.verify(vctx, round, rep.Goal, rep.Plan, rep.Outcomes, redact.String(gates.Report(gres)), diff, evidence, cat)
	vspan.SetAttributes(attribute.Bool("relay.verifier.pass", verdict.Pass), telemetry.GatePass.Bool(ok))
	if err != nil {
		return false, nil, err
	}
	if missing != "" {
		// No proof, no merge: whatever the verifier says, the run has not
		// shown that the change works.
		verdict.Pass = false
		verdict.Issues = append(verdict.Issues, Issue{Title: "Prove the change works",
			Instructions: "The run's proof command `" + p.Cfg.Proof.Run + "` must succeed and leave evidence in $" + proof.EnvDir + ": " + missing})
	}
	rep.Verdict = verdict
	unlanded := notLanded(outcomesInRound(rep.Outcomes, round))
	p.logf("round %d: verifier pass=%v gates=%v unlanded tasks=%d: %s", round, verdict.Pass, ok, len(unlanded), verdict.Summary)
	// The verifier and the gates only see what merged. A planned task that
	// never landed means the plan was not carried out, whatever they say.
	// (A run that changed nothing never reaches the verifier: see above.)
	if verdict.Pass && ok && len(unlanded) == 0 {
		return true, nil, nil
	}
	retryable := retryableOutcomes(rep, round)
	if verdict.Pass && ok && len(retryable) == 0 {
		return false, nil, nil
	}
	return false, fixTasks(round+1, verdict, ok, gres, retryable, p.Cfg.MaxFixTasks), nil
}

// retryableOutcomes keeps existing fix rounds for ordinary failures. Turn
// exhaustion requires a changed budget or review and must not rerun blindly.
func retryableOutcomes(rep *Report, round int) []Outcome {
	outcomes := notLanded(outcomesInRound(rep.Outcomes, round))
	var retryable []Outcome
	for _, o := range outcomes {
		if !o.TurnLimit {
			retryable = append(retryable, o)
		}
	}
	return retryable
}

func outcomesInRound(all []Outcome, round int) []Outcome {
	var out []Outcome
	for _, o := range all {
		if o.Round == round {
			out = append(out, o)
		}
	}
	return out
}

// checkpoint hands the report to OnCheckpoint, if set.
func (p *Pipeline) checkpoint(rep *Report) {
	if st := p.BuilderStats(); st.Turns > 0 {
		rep.Builders = &st
	}
	if p.OnCheckpoint != nil {
		p.OnCheckpoint(rep)
	}
}

// record adds an outcome, replacing an earlier one for the same task and round.
func (r *Report) record(o Outcome) {
	for i := range r.Outcomes {
		if r.Outcomes[i].Round == o.Round && r.Outcomes[i].Task.ID == o.Task.ID {
			r.Outcomes[i] = o
			return
		}
	}
	r.Outcomes = append(r.Outcomes, o)
}
