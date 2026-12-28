// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/team"
	"github.com/chasehammett/relay/internal/workspace"
)

// Foreman moves items down the line. Each tick it starts every queued item
// whose stage has a free slot (its WIP limit), oldest first. A finished
// stage either passes the item on, sends it back to an earlier stage with
// feedback (rework), or fails it. Too many failures in a row stop the line
// until an operator starts it again: the andon cord.
type Foreman struct {
	Repo  string // repository root
	Store *Store

	vaultMu sync.Mutex // one vault writer at a time: notes share .tmp names
	// flow serialises scheduling with recording a result, so an item's
	// failure and the andon it may trigger land together: the scheduler
	// never sees the freed slot before the line is stopped.
	flow sync.Mutex
	Log  io.Writer
	// Relay runs relay stages; nil means the real pipeline (runRelay).
	Relay RelayFunc
	// Publish runs publish stages; nil when no host is connected.
	Publish PublishFunc
	// Every is the scheduling interval; default one second. A new item or
	// a decision wakes the foreman early.
	Every time.Duration
	// Clock, if set, is the time the daily budget is counted by; tests set it.
	Clock func() time.Time

	mu      sync.Mutex
	cfg     *config.Config
	cfgPath string
	agents  *config.Builder
	newB    func(*config.Config) *config.Builder
	stopped bool
	why     string
	streak  int
	cancel  map[string]context.CancelFunc
	wg      sync.WaitGroup
	wake    chan struct{}

	teamOnce sync.Once
	board    *team.Board // the floor's team channel (team.go)
	gardenMu sync.Mutex  // one gardener at a time (garden.go)
	held     string      // why the scheduler last held the line (spend.go); under flow
}

// NewForeman creates a foreman for repo using cfg's blueprint. build makes
// an agent builder for a config (config.NewBuilder in production).
func NewForeman(repo string, cfg *config.Config, cfgPath string, store *Store, build func(*config.Config) *config.Builder) (*Foreman, error) {
	if cfg.Factory == nil {
		return nil, errors.New("the config has no factory blueprint; add one with: relay init -factory")
	}
	return &Foreman{Repo: repo, Store: store, cfg: cfg, cfgPath: cfgPath, newB: build, agents: build(cfg),
		cancel: map[string]context.CancelFunc{}, wake: make(chan struct{}, 1), Log: io.Discard}, nil
}

func (f *Foreman) config() *config.Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// Config returns the config in force and the file it came from.
func (f *Foreman) Config() (*config.Config, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg, f.cfgPath
}

// SetConfig swaps in a new, validated config (from the control panel).
// Stages already running finish with the agents they started with.
func (f *Foreman) SetConfig(cfg *config.Config) error {
	if cfg.Factory == nil {
		return errors.New("the config has no factory blueprint")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	f.flow.Lock()
	f.mu.Lock()
	if f.cfg.Factory.TestProofIndex() >= 0 && cfg.Factory.TestProofIndex() < 0 {
		f.mu.Unlock()
		f.flow.Unlock()
		return errors.New("the active Line's required test-proof gate cannot be removed")
	}
	f.cfg, f.agents = cfg, f.newB(cfg)
	f.mu.Unlock()
	f.flow.Unlock()
	if err := f.WriteVault(); err != nil {
		f.logf("vault: %v", err)
	}
	f.Wake()
	return nil
}

func (f *Foreman) relay() RelayFunc {
	if f.Relay != nil {
		return f.Relay
	}
	return f.runRelay
}

func (f *Foreman) logf(format string, args ...any) {
	fmt.Fprintf(f.Log, time.Now().Format("15:04:05")+" "+format+"\n", args...)
}

// Wake asks for a scheduling pass now.
func (f *Foreman) Wake() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// Line reports whether the line is stopped, and why.
func (f *Foreman) Line() (stopped bool, why string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopped, f.why
}

// Stop pulls the andon cord: no new stage starts until Start. Stages
// already running finish.
func (f *Foreman) Stop(why string) {
	f.mu.Lock()
	f.stopped, f.why = true, why
	f.mu.Unlock()
	f.Store.Emit(Event{Kind: "line", Status: "stopped", Detail: why})
	f.logf("line stopped: %s", why)
}

// Start restarts a stopped line and clears the failure streak.
func (f *Foreman) Start() {
	f.mu.Lock()
	f.stopped, f.why, f.streak = false, "", 0
	f.mu.Unlock()
	f.Store.Emit(Event{Kind: "line", Status: "running"})
	f.Wake()
}

// Add queues a new item at the first stage.
func (f *Foreman) Add(title, description string) (*Item, error) {
	return f.AddFrom(title, description, nil)
}

// AddFrom queues a work item that came from a tracker issue.
func (f *Foreman) AddFrom(title, description string, issue *IssueRef) (*Item, error) {
	cfg := f.config()
	base, err := workspace.Head(context.Background(), f.Repo)
	if err != nil {
		return nil, fmt.Errorf("the repository has no commits to build on: %w", err)
	}
	it, err := f.Store.add(title, description, cfg.Factory.Stages[0].Name, base, "", issue)
	if err != nil {
		return nil, err
	}
	f.vaultItem(it)
	f.Wake()
	return it, err
}

// Run schedules until ctx ends, then waits for running stages to stop.
func (f *Foreman) Run(ctx context.Context) {
	f.refreshVault()
	every := f.Every
	if every <= 0 {
		every = time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		f.tick(ctx)
		select {
		case <-ctx.Done():
			f.wg.Wait()
			return
		case <-t.C:
		case <-f.wake:
		}
	}
}

// RunUntilIdle schedules until nothing is queued or running (items waiting
// for a human do not count), or the line stops.
func (f *Foreman) RunUntilIdle(ctx context.Context) error {
	f.refreshVault()
	every := f.Every
	if every <= 0 {
		every = 200 * time.Millisecond
	}
	said := ""
	for {
		f.tick(ctx)
		busy, timedOnly := f.idleState()
		if msg := timedOnly; msg != "" && msg != said {
			f.logf("%s", msg)
			said = msg
		}
		stopped, why := f.Line()
		f.mu.Lock()
		inflight := len(f.cancel)
		f.mu.Unlock()
		if !busy || (stopped && inflight == 0) {
			f.wg.Wait()
			if stopped {
				return fmt.Errorf("line stopped: %s", why)
			}
			return nil
		}
		if held := f.Held(); held != "" && inflight == 0 {
			f.wg.Wait()
			return fmt.Errorf("line held: %s", held)
		}
		select {
		case <-ctx.Done():
			f.wg.Wait()
			return ctx.Err()
		case <-time.After(every):
		case <-f.wake:
		}
	}
}

// tick is one scheduling pass: decide timed-out human stages, add items
// whose schedule is due, then start what has room.
func (f *Foreman) tick(ctx context.Context) {
	now := time.Now()
	f.expireHumans(now)
	f.runSchedules(now)
	f.schedule(ctx)
}

var errSkip = errors.New("skip")

// interrupted is a visit relay itself cut short by stopping. It runs again
// and does not count as an error.
const interrupted = "interrupted"

// retryDelay is the wait before the first retry of a station that errored;
// it doubles for the second. A variable so tests can shorten it.
var retryDelay = 5 * time.Second

// refreshVault rewrites the whole vault, logging rather than failing.
func (f *Foreman) refreshVault() {
	if err := f.WriteVault(); err != nil {
		f.logf("vault: %v", err)
	}
}
