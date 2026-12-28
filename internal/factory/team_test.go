// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// Stations share the floor channel: one item's agent posts a decision and
// asks an advisor; the next item's agent is told about it in its prompt, and
// the advisor's cost lands on the item that asked.
func TestFloorChannelAcrossItems(t *testing.T) {
	var advisorCalls int
	advisor := &scripted{answer: func(_ int, req agent.Request) (string, error) {
		advisorCalls++
		if !req.ReadOnly || !strings.Contains(req.Prompt, "QUESTION FROM Wren") {
			return "", errors.New("advisor must be read-only and see the question")
		}
		return "keep the TTL at five minutes", nil
	}}
	small := &scripted{answer: func(n int, req agent.Request) (string, error) {
		if req.Team == nil {
			return "", errors.New("station was not seated on the floor channel")
		}
		if n == 1 {
			if err := req.Team.Post("note", "", "the cache lives in internal/cache; reuse it", []string{"internal/cache/cache.go"}); err != nil {
				return "", err
			}
			ans, err := req.Team.Ask(t.Context(), "advisor", "what TTL should the cache use?")
			if err != nil {
				return "", err
			}
			return "# Brief\nCache with TTL: " + ans, nil
		}
		return "# Brief\nSecond item.", nil
	}}
	bp := config.Factory{Stages: []config.Stage{
		{Name: "office-hours", Kind: config.StageAgent, Agent: "small"},
		{Name: "ship", Kind: config.StageHuman},
	}}
	r := newRig(t, bp, map[string]*scripted{"small": small, "advisor": advisor})
	r.f.cfg.Team = config.Team{Enabled: true, Advisors: []string{"advisor"}}

	a, _ := r.f.Add("Cache the search results", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	_, _ = r.f.Add("Cache the user lookups", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	if advisorCalls != 1 {
		t.Fatalf("advisor calls: %d", advisorCalls)
	}
	second := small.last()
	// The first item's station joined as Wren, the second's as Finch.
	for _, want := range []string{"## Team", "You are Finch, the office-hours station", "- Wren: the office-hours station on " + a.ID, "Wren [note]", "the cache lives in internal/cache; reuse it", "advisor -> Wren [answer]: keep the TTL at five minutes", "[done]: office-hours finished"} {
		if !strings.Contains(second, want) {
			t.Errorf("the second item's prompt lacks %q:\n%s", want, second)
		}
	}
	got, _ := r.f.Store.Get(a.ID)
	if got.CostUSD < 0.02-1e-9 {
		t.Fatalf("the advisor's answer is charged to the item that asked: %v", got.CostUSD)
	}
	all, err := r.f.Board().All()
	if err != nil || len(all) < 5 {
		t.Fatalf("floor channel: %d messages, %v", len(all), err)
	}
}

// A proof station passes only with evidence, and keeps it on the item.
func TestProofStation(t *testing.T) {
	bp := config.Factory{Stages: []config.Stage{
		{Name: "build", Kind: config.StageRelay, Cascade: []string{"w"}},
		{Name: "prove", Kind: config.StageGate, Proof: true, OnFail: "build", MaxRework: 1, Run: `if [ -f proof-ready ]; then printf PNG > "$RELAY_PROOF_DIR/home.png"; echo ok > "$RELAY_PROOF_DIR/run.log"; fi`},
		{Name: "ship", Kind: config.StageHuman},
	}}
	r := newRig(t, bp, map[string]*scripted{})
	it, _ := r.f.Add("Ship the page", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(it.ID)
	if got.Stage == "ship" || len(got.Proof) != 0 {
		t.Fatalf("no evidence, no pass: %s at %s, proof %v", got.Status, got.Stage, got.Proof)
	}
	if h := got.History; !strings.Contains(h[1].Summary, "wrote no evidence") {
		t.Fatalf("the station says why: %+v", h[1])
	}

	os.WriteFile(filepath.Join(r.repo, "proof-ready"), []byte("1"), 0o600)
	run(t, r.repo, "git", "add", ".")
	run(t, r.repo, "git", "commit", "-q", "-m", "ready")
	it2, _ := r.f.Add("Ship the page again", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ = r.f.Store.Get(it2.ID)
	if got.Stage != "ship" || len(got.Proof) != 1 {
		t.Fatalf("with evidence the item reaches ship: %s at %s (%s)", got.Status, got.Stage, got.Reason)
	}
	p := got.Proof[0]
	if strings.Join(p.Files, ",") != "home.png,run.log" || strings.Join(p.Images, ",") != "home.png" {
		t.Fatalf("proof record: %+v", p)
	}
	if _, err := os.Stat(filepath.Join(r.f.Store.ProofDir(it2.ID, p.Name()), "home.png")); err != nil {
		t.Fatal(err)
	}
}

// The daily cap holds the whole line: once today's spend reaches it, nothing
// new starts, -until-idle says why, and the next day the line moves again.
func TestDailyBudgetHoldsTheLine(t *testing.T) {
	small := answers("# Brief\nok")
	bp := config.Factory{BudgetUSDPerDay: 0.01, Stages: []config.Stage{
		{Name: "office-hours", Kind: config.StageAgent, Agent: "small"},
		{Name: "ship", Kind: config.StageHuman},
	}}
	r := newRig(t, bp, map[string]*scripted{"small": small})
	day := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	r.f.Clock = func() time.Time { return day }
	for _, title := range []string{"first", "second", "third"} {
		if _, err := r.f.Add(title, ""); err != nil {
			t.Fatal(err)
		}
	}
	err := r.idle(t)
	if err == nil || !strings.Contains(err.Error(), "today's budget of $0.01 is spent") {
		t.Fatalf("want the line held by the budget, got %v", err)
	}
	queued := 0
	for _, it := range r.f.Store.List() {
		if it.Status == Queued {
			queued++
		}
	}
	// Each visit costs $0.01: visits already started finish, then nothing new starts.
	if spent := r.f.SpentOn(day); spent < 0.01 || queued == 0 {
		t.Fatalf("spent %v with %d items still queued; the cap holds once reached, and holds the rest", spent, queued)
	}
	if r.f.Held() == "" {
		t.Fatal("the line should report the hold")
	}
	day = day.Add(24 * time.Hour)
	if r.f.Held() != "" {
		t.Fatal("a new day lifts the hold")
	}
}
