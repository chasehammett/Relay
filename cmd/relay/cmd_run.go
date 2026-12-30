// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay plan / relay run: execute the pipeline on a repository.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/ledger"
	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/runrecord"
	"github.com/chasehammett/relay/internal/telemetry"
	"github.com/chasehammett/relay/internal/workspace"
)

func cmdRun(ctx context.Context, mode string, args []string) error {
	fs := flag.NewFlagSet(mode, flag.ExitOnError)
	cfgPath := fs.String("c", "relay.json", "config file")
	dir := fs.String("C", ".", "repository to work in")
	goalFile := fs.String("goal-file", "", "read the goal from a file")
	route := fs.String("route", "", "solo: one worker first, the team only if its work is refused (solo_first); team: plan from the start. Default: relay.json")
	fs.StringVar(&fixtureMode.record, "record", "", "record every agent call (and the change it made) to this file")
	fs.StringVar(&fixtureMode.replay, "replay", "", "replay agent calls from a recording instead of calling the agents")
	_ = fs.Parse(args)

	goal, err := readGoal(fs.Args(), *goalFile)
	if err != nil {
		return err
	}
	p, err := newPipeline(ctx, *cfgPath)
	if err != nil {
		return err
	}
	switch *route {
	case "":
	case "solo":
		p.Cfg.SoloFirst = true
	case "team":
		p.Cfg.SoloFirst = false
	default:
		return fmt.Errorf("-route is solo or team, not %q", *route)
	}
	run, err := openRun(ctx, p, *dir, "cli run")
	if err != nil {
		return err
	}
	defer run.close()
	defer fixtureMode.close()

	if mode == "plan" {
		plan, err := p.PlanOnly(ctx, goal)
		if err != nil {
			return err
		}
		out, _ := json.MarshalIndent(plan, "", "  ")
		fmt.Println(string(out))
		return nil
	}

	fmt.Fprintf(os.Stderr, "relay run %s from %s\n", p.Repo.RunID, p.Repo.Base[:12])
	rep, runErr := p.Run(ctx, goal)
	return finishRun(ctx, p, run, rep, runErr)
}

// finishRun closes the run out (the last checkpoint, RUN.md and the outcome
// record), prints the summary and turns the outcome into the exit status.
func finishRun(ctx context.Context, p *pipeline.Pipeline, run *runFiles, rep *pipeline.Report, runErr error) error {
	if rep != nil {
		outcome := run.closeout(rep, runErr)
		printSummary(ctx, p.Repo, rep, p.Ledger)
		if outcome != nil {
			fmt.Printf("outcome: %s (%s)\n", outcome.Disposition, filepath.Join(runrecord.OutcomesDir, outcome.ID+".json"))
		}
	}
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) {
			return fmt.Errorf("%w; continue with: relay resume -c %s %s", runErr, p.ConfigPath, p.Repo.RunID)
		}
		if errors.Is(runErr, agent.ErrPlanLimit) {
			return fmt.Errorf("%w; what landed is kept. After the limit resets, continue with: relay resume -c %s %s", runErr, p.ConfigPath, p.Repo.RunID)
		}
		return runErr
	}
	if !rep.Passed {
		return errors.New("verification did not pass; see report.json and the integration branch")
	}
	return nil
}

// readGoal takes the goal from the command line, or from a file.
func readGoal(args []string, file string) (string, error) {
	goal := strings.TrimSpace(strings.Join(args, " "))
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		goal = strings.TrimSpace(string(b))
	}
	if goal == "" {
		return "", errors.New("a goal is required")
	}
	return goal, nil
}

// newPipeline loads the config and builds every agent it names.
func newPipeline(ctx context.Context, cfgPath string) (*pipeline.Pipeline, error) {
	cfg, err := loadTrusted(cfgPath)
	if err != nil {
		return nil, err
	}
	factory, err := fixtureMode.factory()
	if err != nil {
		return nil, err
	}
	roles, err := config.BuildRolesWith(ctx, cfg, factory)
	if err != nil {
		return nil, err
	}
	abs, _ := filepath.Abs(cfgPath)
	return &pipeline.Pipeline{Cfg: cfg, Log: os.Stderr, ConfigPath: abs, Planner: roles.Planner, Worker: roles.Worker,
		Escalation: roles.Escalation, Verifier: roles.Verifier, Fallbacks: roles.Fallbacks,
		Pool: roles.Pool, Routes: roles.Routes, Advisors: roles.Advisors}, nil
}

// runFiles owns what a run opens: the workspace, the ledger, the trace,
// and the writer of its records.
type runFiles struct {
	closers []func() error
	record  *runrecord.Writer
}

// closeout writes the run's last checkpoint, RUN.md and outcome record. It
// works even if the run's context was canceled (Ctrl-C), which is when an
// interrupted record matters most.
func (r *runFiles) closeout(rep *pipeline.Report, runErr error) *runrecord.RunOutcome {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := r.record.Close(ctx, rep, runErr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "relay: run record:", err)
	}
	return out
}

// close releases everything in reverse order, reporting failures rather than
// hiding them: a ledger or trace that did not flush is worth knowing about.
func (r *runFiles) close() {
	for i := len(r.closers) - 1; i >= 0; i-- {
		if err := r.closers[i](); err != nil {
			fmt.Fprintln(os.Stderr, "relay:", err)
		}
	}
}

// openRun creates a new run's workspace and attaches its files to p.
// workflow names the entry point in the run's records.
func openRun(ctx context.Context, p *pipeline.Pipeline, dir, workflow string) (*runFiles, error) {
	repo, err := workspace.Open(ctx, dir, newRunID())
	if err != nil {
		return nil, err
	}
	return attachRun(ctx, p, repo, workflow)
}

// attachRun gives p a run's workspace, ledger, trace file and checkpointing.
// On error, anything already opened is released.
func attachRun(ctx context.Context, p *pipeline.Pipeline, repo *workspace.Repo, workflow string) (*runFiles, error) {
	run := &runFiles{}
	fail := func(err error) (*runFiles, error) { run.close(); return nil, err }
	run.closers = append(run.closers, func() error { repo.Close(context.Background()); return nil })
	p.Repo = repo
	if err := os.MkdirAll(repo.RunDir(), 0o755); err != nil {
		return fail(err)
	}
	led, err := ledger.Open(filepath.Join(repo.RunDir(), "ledger.jsonl"))
	if err != nil {
		return fail(err)
	}
	run.closers = append(run.closers, led.Close)
	p.Ledger = led
	shutdown, err := telemetry.Setup(ctx, filepath.Join(repo.RunDir(), "trace.jsonl"))
	if err != nil {
		return fail(err)
	}
	run.closers = append(run.closers, func() error { return shutdown(context.Background()) })
	events, err := os.OpenFile(filepath.Join(repo.RunDir(), "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fail(err)
	}
	run.closers = append(run.closers, events.Close)
	enc := json.NewEncoder(events)
	p.OnEvent = func(e pipeline.Event) {
		if err := enc.Encode(e); err != nil {
			fmt.Fprintln(os.Stderr, "relay: events:", err)
		}
	}
	run.record = &runrecord.Writer{Repo: repo, Meta: runrecord.MetaFrom(p.Cfg, p.ConfigPath, runrecord.Meta{
		Workflow: workflow, RelayVersion: buildVersion(), NextAction: "`relay resume " + repo.RunID + "`"})}
	p.OnCheckpoint = func(rep *pipeline.Report) {
		if err := run.record.Checkpoint(rep); err != nil {
			fmt.Fprintln(os.Stderr, "relay: checkpoint:", err)
		}
	}
	return run, nil
}

// newRunID is sortable by time and unique even for runs started in the same second.
func newRunID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

func printSummary(ctx context.Context, repo *workspace.Repo, rep *pipeline.Report, led *ledger.Ledger) {
	fmt.Println()
	fmt.Printf("run %s: passed=%v gates=%v rounds=%d\n", rep.RunID, rep.Passed, rep.GatesPassed, rep.Rounds)
	if rep.Verdict.Summary != "" {
		fmt.Printf("verifier: %s\n", rep.Verdict.Summary)
	}
	for _, is := range rep.Verdict.Issues {
		fmt.Printf("  open issue: %s\n", is.Title)
	}
	fmt.Println("tasks:")
	for _, o := range rep.Outcomes {
		fmt.Printf("  r%d %-12s %-10s attempts=%d agent=%s\n", o.Round, o.Task.ID, o.Status, o.Attempts, o.Agent)
		if c := o.Candidate; c != nil {
			fmt.Printf("    unverified patch: %s (base %s, %d files)\n", filepath.Join(repo.RunDir(), c.Patch), c.Base, c.Files)
		}
	}
	if stat, err := repo.DiffStat(ctx); err == nil && stat != "" {
		fmt.Println("changes:")
		for _, l := range strings.Split(stat, "\n") {
			fmt.Println("  " + strings.TrimSpace(l))
		}
	}
	fmt.Println("agents:")
	fmt.Print(led.Summary())
	fmt.Printf("\nreview:  git diff %s..%s\n", rep.Base[:12], rep.Integration)
	fmt.Printf("merge:   git merge %s\n", rep.Integration)
	fmt.Printf("details: %s (report.json, ledger.jsonl, trace.jsonl)\n", repo.RunDir())
	fmt.Printf("next:    relay view %s -open   |   relay pr %s\n", rep.RunID, rep.RunID)
}

// fixtureFlags is set by run's -record and -replay flags.
type fixtureFlags struct {
	record, replay string
	fixture        *agent.FixtureFile
}

var fixtureMode fixtureFlags

// factory returns the agent factory for the current mode, or nil for a
// normal run. Recording wraps each real agent; replaying never builds them,
// so a recorded run replays with no credentials and no network.
func (m *fixtureFlags) factory() (config.AgentFactory, error) {
	switch {
	case m.record != "" && m.replay != "":
		return nil, errors.New("use -record or -replay, not both")
	case m.record != "":
		fx, err := agent.CreateFixture(m.record)
		if err != nil {
			return nil, err
		}
		m.fixture = fx
		return func(name string, build func() (agent.Agent, error)) (agent.Agent, error) {
			a, err := build()
			if err != nil {
				return nil, err
			}
			return agent.Recorder{Agent: a, Fixture: fx}, nil
		}, nil
	case m.replay != "":
		fx, err := agent.OpenFixture(m.replay)
		if err != nil {
			return nil, err
		}
		m.fixture = fx
		return func(name string, _ func() (agent.Agent, error)) (agent.Agent, error) {
			return agent.Replay{ID: name, Fixture: fx}, nil
		}, nil
	}
	return nil, nil
}

// close finishes a recording and reports replay divergence.
func (m *fixtureFlags) close() {
	if m.fixture == nil {
		return
	}
	if m.replay != "" {
		for _, u := range m.fixture.Unused() {
			fmt.Fprintln(os.Stderr, "relay: replay: recorded call never made:", u)
		}
	}
	_ = m.fixture.Close()
}
