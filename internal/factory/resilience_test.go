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

// An agent station whose agent is down hands the call to the fallback
// resilience names, and the visit records who really did the work. Found by
// the multi-agent simulation (examples/sim, dead-with-fallback).
func TestAgentStationFallsBack(t *testing.T) {
	bp := config.Factory{Stages: []config.Stage{
		{Name: "spec", Kind: config.StageAgent, Agent: "dead"},
		{Name: "review", Kind: config.StageAgent, Agent: "dead", Pass: config.PassVerdict},
	}}
	dead := &scripted{answer: func(int, agent.Request) (string, error) {
		return "", &agent.HTTPError{Status: 503, Body: "down"}
	}}
	mid := &scripted{answer: func(int, agent.Request) (string, error) { return "", errors.New("also broken") }}
	good := &scripted{answer: func(_ int, req agent.Request) (string, error) {
		if strings.Contains(req.Role, "review") {
			return "Looks right.\n\nVERDICT: PASS", nil
		}
		return "the spec", nil
	}}
	r := newRig(t, bp, map[string]*scripted{"dead": dead, "mid": mid, "good": good})
	r.f.cfg.Resilience.Fallbacks = map[string]string{"dead": "mid", "mid": "good"}
	it, _ := r.f.Add("x", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(it.ID)
	if got.Status != Done {
		t.Fatalf("status %s: %s", got.Status, got.Reason)
	}
	for _, h := range got.History {
		if h.Agent != "good" {
			t.Errorf("%s was recorded as %q, want the agent that answered", h.Stage, h.Agent)
		}
		if h.CostUSD < 0.03-1e-9 {
			t.Errorf("%s cost %.2f: the failed attempts' cost is kept", h.Stage, h.CostUSD)
		}
	}
	var fellBack int
	for _, a := range r.f.Store.ActivityOf(it.ID) {
		if strings.Contains(a.Text, "falling back to") {
			fellBack++
		}
	}
	var retried int
	for _, a := range r.f.Store.ActivityOf(it.ID) {
		if strings.Contains(a.Text, "retrying in") {
			retried++
		}
	}
	if retried == 0 {
		t.Error("the 503s are retried before the fallback")
	}
	if fellBack != 4 {
		t.Errorf("%d fallback notes in the live activity, want 4 (two hops, two stations)", fellBack)
	}
}

// A fallback cycle is followed once round and then gives up. Retries are
// off here so the counts are each agent's tries per visit.
func TestFallbackCycleStops(t *testing.T) {
	bp := config.Factory{Stages: []config.Stage{{Name: "spec", Kind: config.StageAgent, Agent: "a"}}}
	fail := func(int, agent.Request) (string, error) { return "", errors.New("down") }
	a, b := &scripted{answer: fail}, &scripted{answer: fail}
	r := newRig(t, bp, map[string]*scripted{"a": a, "b": b})
	zero := 0
	r.f.cfg.Resilience.CallRetries = &zero
	r.f.cfg.Resilience.Fallbacks = map[string]string{"a": "b", "b": "a"}
	it, _ := r.f.Add("x", "")
	_ = r.idle(t)
	got, _ := r.f.Store.Get(it.ID)
	if got.Status != Failed {
		t.Fatalf("status %s", got.Status)
	}
	if len(a.prompts) != len(b.prompts) || len(a.prompts) != 3 {
		t.Errorf("a tried %d times, b %d: each visit tries each agent once", len(a.prompts), len(b.prompts))
	}
}

// A verdict station asks for the missing VERDICT line; others don't.
func TestRequireVerdict(t *testing.T) {
	if requireVerdict("Looks good.\n\nVERDICT: PASS") != "" || requireVerdict("") != "" {
		t.Error("an answer with a verdict, or none at all, needs no follow-up")
	}
	if !strings.Contains(requireVerdict("Looks good to me."), "VERDICT: PASS or VERDICT: FAIL") {
		t.Error("a review without a verdict is asked for one")
	}
}

// One 429 on an agent station is retried inside the visit, honouring the
// call retries; a 400 is not retried. Found by the simulation
// (flaky-provider): before, every transient error cost a station visit and
// a 5-10 s station backoff.
func TestAgentStationRetriesTransientErrors(t *testing.T) {
	bp := config.Factory{Stages: []config.Stage{
		{Name: "spec", Kind: config.StageAgent, Agent: "flaky"},
		{Name: "plan", Kind: config.StageAgent, Agent: "picky"},
	}}
	flaky := &scripted{answer: func(n int, _ agent.Request) (string, error) {
		if n == 1 {
			return "", &agent.HTTPError{Status: 429, Body: "slow down"}
		}
		return "the spec", nil
	}}
	picky := &scripted{answer: func(int, agent.Request) (string, error) {
		return "", &agent.HTTPError{Status: 400, Body: "bad request"}
	}}
	r := newRig(t, bp, map[string]*scripted{"flaky": flaky, "picky": picky})
	it, _ := r.f.Add("x", "")
	_ = r.idle(t)
	got, _ := r.f.Store.Get(it.ID)
	if got.History[0].Stage != "spec" || got.History[0].Result != "pass" || len(flaky.prompts) != 2 {
		t.Errorf("spec: %s after %d calls", got.History[0].Result, len(flaky.prompts))
	}
	if got.Status != Failed || len(picky.prompts) != 3 {
		t.Errorf("a 400 is not retried within a visit: %s after %d calls over 3 visits", got.Status, len(picky.prompts))
	}
}

// With auto_fallback, a station whose agent is refused (a 403 for billing)
// moves to the cheapest other agent: a plan or local agent before a paid
// one. Without it, the item fails as before.
func TestAutoFallbackPicksCheapest(t *testing.T) {
	bp := config.Factory{Stages: []config.Stage{{Name: "plan-review", Kind: config.StageAgent, Agent: "gemini"}}}
	refused := func(int, agent.Request) (string, error) {
		return "", &agent.HTTPError{Status: 403, Body: "The Gemini API free tier is not available for this project."}
	}
	answer := func(int, agent.Request) (string, error) { return "the review", nil }
	gemini, pricey, plan := &scripted{answer: refused}, &scripted{answer: answer}, &scripted{answer: answer}
	r := newRig(t, bp, map[string]*scripted{"gemini": gemini, "pricey": pricey, "codex-login": plan})
	r.f.cfg.Agents["gemini"] = config.AgentSpec{Type: "openai", ModelID: "g", PriceInPerMTok: 0.3, PriceOutPerMTok: 2.5}
	r.f.cfg.Agents["pricey"] = config.AgentSpec{Type: "openai", ModelID: "p", PriceInPerMTok: 3, PriceOutPerMTok: 15}
	r.f.cfg.Resilience.AutoFallback = true
	it, _ := r.f.Add("x", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(it.ID)
	if got.Status != Done {
		t.Fatalf("status %s: %s", got.Status, got.Reason)
	}
	if a := got.History[0].Agent; a == "pricey" || a == "gemini" || len(pricey.prompts) != 0 {
		t.Errorf("answered by %q (pricey asked %d times): a free agent comes before a paid one", a, len(pricey.prompts))
	}

	r2 := newRig(t, bp, map[string]*scripted{"gemini": &scripted{answer: refused}, "codex-login": &scripted{answer: answer}})
	it2, _ := r2.f.Add("x", "")
	_ = r2.idle(t)
	if got, _ := r2.f.Store.Get(it2.ID); got.Status != Failed {
		t.Errorf("without auto_fallback the refused station fails, got %s", got.Status)
	}
}

// A CLI agent cannot be asked for a missing verdict inside its call, so the
// station asks once more with its previous answer instead of failing the
// visit. Before, a codex plan-review that forgot the line errored every
// visit ("the answer has no VERDICT line").
func TestCLIAgentIsAskedForMissingVerdict(t *testing.T) {
	bp := config.Factory{Stages: []config.Stage{{Name: "plan-review", Kind: config.StageAgent, Agent: "codex-login", Pass: config.PassVerdict}}}
	codex := &scripted{answer: func(n int, req agent.Request) (string, error) {
		if !strings.Contains(req.Prompt, "## Your previous answer") {
			return "**Summary:** the spec is buildable.\n\nNo blockers found.", nil
		}
		if !strings.Contains(req.Prompt, "No blockers found.") || !strings.Contains(req.Prompt, "VERDICT: PASS or VERDICT: FAIL") {
			t.Errorf("the follow-up needs the previous answer and what is missing:\n%s", req.Prompt)
		}
		return "**Summary:** the spec is buildable.\n\nNo blockers found.\n\nVERDICT: PASS", nil
	}}
	r := newRig(t, bp, map[string]*scripted{"codex-login": codex})
	it, _ := r.f.Add("x", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(it.ID)
	if got.Status != Done || len(codex.prompts) != 2 {
		t.Fatalf("status %s after %d calls: %s", got.Status, len(codex.prompts), got.Reason)
	}
	if h := got.History[0]; h.Result != "pass" || h.CostUSD < 0.02-1e-9 {
		t.Errorf("visit %+v: one pass, both calls' cost", h)
	}

	// An agent that still gives no verdict is asked once, then the visit errors as before.
	stubborn := &scripted{answer: func(int, agent.Request) (string, error) { return "Looks fine.", nil }}
	r2 := newRig(t, bp, map[string]*scripted{"codex-login": stubborn})
	it2, _ := r2.f.Add("x", "")
	_ = r2.idle(t)
	got2, _ := r2.f.Store.Get(it2.ID)
	if len(got2.History) == 0 || got2.History[0].Result != "error" || !strings.Contains(got2.History[0].Summary, "no VERDICT line") {
		t.Errorf("history %+v", got2.History)
	}
	if visits := len(got2.History); len(stubborn.prompts) != 2*visits {
		t.Errorf("%d calls over %d visits: one follow-up per visit", len(stubborn.prompts), visits)
	}
}
