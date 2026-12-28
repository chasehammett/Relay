// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"errors"
	"strings"
	"testing"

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
