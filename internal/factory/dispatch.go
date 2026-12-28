// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

// Dispatch: the scheduler's pass over the queue. It finds items whose turn
// has come, and starts each at its station, within the station's WIP limit.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// schedule starts every queued item that has a free slot in its stage.
func (f *Foreman) schedule(ctx context.Context) {
	f.flow.Lock()
	defer f.flow.Unlock()
	if stopped, _ := f.Line(); stopped || ctx.Err() != nil || f.holdForBudget() {
		return
	}
	cfg := f.config()
	bp := cfg.Factory
	items := f.Store.List()
	sort.Slice(items, func(i, j int) bool { return items[i].Created.Before(items[j].Created) })
	busy := map[string]int{}
	for _, it := range items {
		if it.Status == Running {
			busy[it.Stage]++
		}
	}
	byID := make(map[string]*Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	for _, it := range items {
		if !f.ready(it, byID) {
			continue
		}
		i := bp.Index(it.Stage)
		if i < 0 {
			f.fail(it.ID, fmt.Sprintf("stage %q is no longer in the blueprint", it.Stage))
			continue
		}
		st := bp.Stages[i]
		if err := f.requireProof(ctx, it, bp, i); err != nil {
			f.fail(it.ID, err.Error())
			continue
		}
		if st.Kind == config.StageHuman {
			f.enterHuman(it.ID, st)
			continue
		}
		if busy[st.Name] >= bp.StageWIP(st) {
			continue
		}
		if f.start(ctx, it, st) {
			busy[st.Name]++
		}
	}
}

// ready reports whether a queued item may move now: its time has come and
// every item it waits on has shipped. An item whose dependency failed fails.
func (f *Foreman) ready(it *Item, byID map[string]*Item) bool {
	if it.Status != Queued || time.Now().Before(it.NotBefore) {
		return false
	}
	wait, dead := blocked(it, byID)
	if dead != "" {
		f.failBlocked(it.ID, dead)
		return false
	}
	if wait {
		return false
	}
	f.release(it, byID)
	return true
}

// start moves a queued item into its station and runs the station in the
// background. It reports whether the item started.
func (f *Foreman) start(ctx context.Context, it *Item, st config.Stage) bool {
	f.mu.Lock()
	_, leaving := f.cancel[it.ID]
	f.mu.Unlock()
	if leaving { // canceled and retried, but the old visit has not stopped yet
		return false
	}
	visit := it.Visits[st.Name] + 1
	ag, err := f.stageAgent(st, visit-1)
	if err != nil {
		f.fail(it.ID, err.Error())
		return false
	}
	step := Step{Stage: st.Name, Visit: visit, Started: time.Now()}
	who := st.Kind
	if len(st.Panel) > 0 {
		step.Agent, who = "panel: "+strings.Join(st.Panel, ", "), "panel"
		step.Harness = "panel"
	}
	if ag != nil {
		step.Agent, who = ag.Name(), ag.Name()
		step.Harness = agent.HarnessOf(ag)
	}
	started, err := f.Store.Update(it.ID, func(x *Item) error {
		if x.Status != Queued || x.Stage != st.Name {
			return errSkip
		}
		x.Status, x.NotBefore = Running, time.Time{}
		x.Visits[st.Name] = visit
		x.History = append(x.History, step)
		return nil
	})
	if err != nil {
		return false
	}
	sctx, cancel := context.WithCancel(ctx)
	f.mu.Lock()
	f.cancel[it.ID] = cancel
	f.mu.Unlock()
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		defer cancel()
		f.logf("%s: %s visit %d (%s)", started.ID, st.Name, visit, who)
		o := f.runStage(sctx, started, st, visit, ag)
		if ctx.Err() != nil && o.result != "pass" {
			o.result, o.summary = interrupted, "relay stopped while this station ran"
		}
		f.mu.Lock()
		delete(f.cancel, started.ID)
		f.mu.Unlock()
		f.finish(started.ID, st, visit, o)
		f.Wake()
	}()
	return true
}

// stageAgent resolves the cascade entry for a visit. nil means the stage
// kind's default (roles.worker for relay stages, none for gates).
func (f *Foreman) stageAgent(st config.Stage, visit int) (agent.Agent, error) {
	name := st.AgentFor(visit)
	if name == "" || len(st.Panel) > 0 {
		return nil, nil
	}
	f.mu.Lock()
	b := f.agents
	f.mu.Unlock()
	return b.Get(name)
}

func (f *Foreman) runStage(ctx context.Context, it *Item, st config.Stage, visit int, ag agent.Agent) outcome {
	switch st.Kind {
	case config.StageAgent:
		return f.runAgentStage(ctx, it, st, visit, ag)
	case config.StageGate:
		if st.TestProof != nil {
			return f.runTestProof(ctx, it, st)
		}
		return f.runGateStage(ctx, it, st, visit)
	case config.StagePublish:
		revision, err := f.HandoffRef(ctx, it)
		if err != nil {
			return outcome{result: "fail", summary: err.Error()}
		}
		if revision != it.Branch {
			it.PublishRevision = revision
		}
		return f.runPublishStage(ctx, it, st)
	case config.StageRelay:
		return f.runRelayStage(ctx, it, st, visit, ag)
	case config.StageSplit:
		return f.runSplitStage(ctx, it, st, visit, ag)
	}
	return outcome{result: "error", summary: "unknown stage kind " + st.Kind}
}
