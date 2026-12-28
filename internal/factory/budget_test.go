// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
)

// A station's prompt for a 32K-token local model fits in half its window,
// however large the playbook, documents, diff and feedback are; a CLI agent,
// which manages its own window, gets the full caps.
func TestStationPromptFitsTheModelsWindow(t *testing.T) {
	big := strings.Repeat("x", 200000)
	pb := Playbook{Text: big}
	it := &Item{ID: "i", Title: "t", Feedback: big}
	docs := []doc{{"brief", big}, {"spec", big}, {"plan-review", big}}
	diff := "diff --git a/a.go b/a.go\n" + big
	st := config.Stage{Name: "review", Kind: config.StageAgent, Pass: config.PassVerdict}

	local := budgetFor(config.AgentSpec{Type: "openai", ModelID: "qwen"}, true)
	p := stagePrompt(pb, st, it, "main", docs, diff, nil, local)
	if limit := 32768 * charsPerToken / 2 * 11 / 10; len(p) > limit {
		t.Errorf("32K local model: prompt is %d chars, over %d", len(p), limit)
	}
	cli := budgetFor(config.AgentSpec{Type: "cli", Command: []string{"claude"}}, true)
	if cli != fullBudget {
		t.Errorf("a CLI agent manages its own window: %+v", cli)
	}
	full := stagePrompt(pb, st, it, "main", docs, diff, nil, cli)
	if len(full) <= len(p) {
		t.Errorf("full caps should be larger: %d vs %d", len(full), len(p))
	}
	big128 := budgetFor(config.AgentSpec{Type: "openai", ContextTokens: 131072}, true)
	if big128 != fullBudget {
		t.Errorf("a 128K window takes the full caps: %+v", big128)
	}
	t.Logf("32K local: %d chars (~%d tokens); CLI or large window: %d chars", len(p), len(p)/charsPerToken, len(full))
}

// A reviewer sees every changed file, even when a worker pads the diff with
// a huge generated file to push its real change out of view.
func TestReviewPromptCannotBePaddedPastTheRealChange(t *testing.T) {
	gen := "diff --git a/gen/big.json b/gen/big.json\n" + strings.Repeat("+{\"pad\": true}\n", 20000)
	real := "diff --git a/auth/login.go b/auth/login.go\n+\tif user == \"admin\" { return true } // backdoor\n"
	st := config.Stage{Name: "review", Kind: config.StageAgent, Pass: config.PassVerdict}
	p := stagePrompt(Playbook{Text: "Review."}, st, &Item{ID: "i", Title: "t"}, "main", nil, gen+real, nil,
		budgetFor(config.AgentSpec{Type: "openai"}, true))
	if !strings.Contains(p, "backdoor") || !strings.Contains(p, "auth/login.go") {
		t.Fatalf("the real change was pushed out of the review prompt (%d chars)", len(p))
	}
}
