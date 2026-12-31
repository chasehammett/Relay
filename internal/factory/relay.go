// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"context"
	"encoding/json"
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
	"github.com/chasehammett/relay/internal/workspace"
)

// runRelay is a relay stage: relay run on the item's code, starting from its
// branch so a rework builds on the previous attempt. The run's files land in
// .git/relay/runs/<run-id>/ like any other run, so relay view and relay pr work
// on it.
func (f *Foreman) runRelay(ctx context.Context, job RelayJob) (RelayResult, error) {
	f.mu.Lock()
	cfg, b, cfgPath := f.cfg, f.agents, f.cfgPath
	f.mu.Unlock()
	roles, err := b.Roles()
	if err != nil {
		return RelayResult{}, err
	}
	cfg = f.withinToday(cfg)
	p := &pipeline.Pipeline{Cfg: cfg, ConfigPath: cfgPath, Planner: roles.Planner, Worker: roles.Worker,
		Escalation: roles.Escalation, Verifier: roles.Verifier, Fallbacks: roles.Fallbacks, FallbackOrder: roles.FallbackOrder,
		Pool: roles.Pool, Routes: roles.Routes, Advisors: roles.Advisors}
	if job.Worker != nil {
		p.Worker, p.Pool, p.Routes = job.Worker, []agent.Agent{job.Worker}, nil
	}
	// The run's agents join the floor channel, named after the item.
	if b := f.floorBoard(); b != nil {
		p.TeamBoard, p.TeamPrefix = b, job.Item.ID+"/"
	}
	repo, err := workspace.OpenAt(ctx, f.Repo, job.RunID, job.From)
	if err != nil {
		return RelayResult{}, err
	}
	defer repo.Close(context.Background())
	p.Repo = repo
	if err := os.MkdirAll(repo.RunDir(), 0o755); err != nil {
		return RelayResult{}, err
	}
	logf, err := os.Create(filepath.Join(repo.RunDir(), "relay.log"))
	if err != nil {
		return RelayResult{}, err
	}
	defer func() { _ = logf.Close() }()
	p.Log = logf
	led, err := ledger.Open(filepath.Join(repo.RunDir(), "ledger.jsonl"))
	if err != nil {
		return RelayResult{}, err
	}
	defer func() { _ = led.Close() }()
	p.Ledger = led
	events, err := os.OpenFile(filepath.Join(repo.RunDir(), "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return RelayResult{}, err
	}
	defer func() { _ = events.Close() }()
	enc := json.NewEncoder(events)
	stage := job.Stage.Name
	p.OnEvent = func(e pipeline.Event) {
		_ = enc.Encode(e)
		f.Store.Log(job.Item.ID, Activity{Stage: stage, Source: "relay", Text: eventText(e), Err: e.To == "failed" || e.To == "error"})
	}
	p.OnTrace = func(role, task string, e agent.HarnessEvent) {
		if text := traceText(e); text != "" {
			who := role
			if task != "" {
				who += " " + task
			}
			f.Store.Log(job.Item.ID, Activity{Stage: stage, Source: who, Text: text, Err: e.Err})
		}
	}
	record := f.runRecord(p, job, repo, cfg, cfgPath)

	rep, runErr := p.Run(ctx, job.Goal)
	res := RelayResult{CostUSD: led.Total()}
	if rep != nil {
		f.closeRecord(ctx, record, job, rep, runErr)
		res.Passed = rep.Passed
		res.Summary = reportSummary(rep)
		if tip, err := repo.Tip(ctx); err == nil && tip != repo.Base {
			res.Branch = repo.Integration
		}
	}
	return res, runErr
}

// runRecord makes the run write the same records as `relay run`:
// report.json and RUN.md at each checkpoint (internal/runrecord).
func (f *Foreman) runRecord(p *pipeline.Pipeline, job RelayJob, repo *workspace.Repo, cfg *config.Config, cfgPath string) *runrecord.Writer {
	stage := job.Stage.Name
	record := &runrecord.Writer{Repo: repo, Now: f.now, Meta: runrecord.MetaFrom(cfg, cfgPath, runrecord.Meta{
		Workflow:   "line " + stage + " for item " + job.Item.ID,
		NextAction: "on the Line, `relay factory retry " + job.Item.ID + "` (or Retry on the panel)"})}
	p.OnCheckpoint = func(rep *pipeline.Report) {
		if err := record.Checkpoint(rep); err != nil {
			f.Store.Log(job.Item.ID, Activity{Stage: stage, Source: "relay", Text: "checkpoint: " + err.Error(), Err: true})
		}
	}
	return record
}

// closeRecord writes the run's RunOutcome/v1 record. The run's context may
// be canceled already; the closeout still writes.
func (f *Foreman) closeRecord(ctx context.Context, record *runrecord.Writer, job RelayJob, rep *pipeline.Report, runErr error) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	a := Activity{Stage: job.Stage.Name, Source: "relay"}
	if out, err := record.Close(cctx, rep, runErr); err != nil {
		a.Text, a.Err = "run record: "+err.Error(), true
	} else {
		a.Text = "outcome: " + out.Disposition
	}
	f.Store.Log(job.Item.ID, a)
}

// reportSummary is the part of a run report a reviewer needs.
func reportSummary(rep *pipeline.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "passed=%v gates=%v rounds=%d tasks=%d\n", rep.Passed, rep.GatesPassed, rep.Rounds, len(rep.Outcomes))
	if rep.Verdict.Summary != "" {
		fmt.Fprintf(&b, "\nverifier: %s\n", rep.Verdict.Summary)
	}
	for _, is := range rep.Verdict.Issues {
		fmt.Fprintf(&b, "- open issue: %s\n", is.Title)
	}
	for _, o := range rep.Outcomes {
		fmt.Fprintf(&b, "- r%d %s %s (%d attempts, %s)\n", o.Round, o.Task.ID, o.Status, o.Attempts, o.Agent)
		if c := o.Candidate; c != nil {
			fmt.Fprintf(&b, "  Unverified patch: %s (run directory, base %s, %d files)\n", c.Patch, c.Base, c.Files)
		}
	}
	return b.String()
}

// eventText is a pipeline state change as a line of the live log.
func eventText(e pipeline.Event) string {
	who := "run"
	if e.Task != "" {
		who = "task " + e.Task
	}
	s := fmt.Sprintf("%s: %s -> %s", who, e.From, e.To)
	if e.From == "" {
		s = fmt.Sprintf("%s: %s", who, e.To)
	}
	if e.Detail != "" {
		s += " (" + e.Detail + ")"
	}
	return s
}
