// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/localmodels"
)

func TestServeAgents(t *testing.T) {
	ok := `{"agents": {"dory": {"type": "openai", "serve": "dory"}}, "roles": {"planner": "dory", "worker": "dory", "verifier": "dory"}}`
	if _, err := Parse([]byte(ok), t.TempDir()); err != nil {
		t.Errorf("an agent that serves its own model needs no model_id: %v", err)
	}
	bad := `{"agents": {"dory": {"type": "bedrock", "serve": "dory", "model_id": "x"}}, "roles": {"planner": "dory", "worker": "dory", "verifier": "dory"}}`
	if _, err := Parse([]byte(bad), t.TempDir()); err == nil || !strings.Contains(err.Error(), "serve works with openai") {
		t.Errorf("serve on a bedrock agent: %v", err)
	}
	s := served(AgentSpec{Type: "openai", Serve: "dory"}, localmodels.Profile{Name: "dory", Port: 8095})
	if s.BaseURL != "http://127.0.0.1:8095/v1" || s.ModelID != "dory" || s.Provider != "llamacpp" {
		t.Errorf("filled in: %+v", s)
	}
	kept := served(AgentSpec{Type: "openai", Serve: "dory", BaseURL: "http://gpu-box:9000/v1", ModelID: "big"}, localmodels.Profile{Name: "dory", Port: 8095})
	if kept.BaseURL != "http://gpu-box:9000/v1" || kept.ModelID != "big" {
		t.Errorf("an explicit address or model must win: %+v", kept)
	}
	t.Setenv("RELAY_MODELS_DIR", t.TempDir())
	if _, err := Build(t.Context(), "dory", AgentSpec{Type: "openai", Serve: "missing"}); err == nil || !strings.Contains(err.Error(), "model missing") {
		t.Errorf("an unknown model should fail the build clearly: %v", err)
	}
}

func TestFallbackOrder(t *testing.T) {
	c := &Config{Agents: map[string]AgentSpec{
		"opus":        {Type: "anthropic", PriceInPerMTok: 15, PriceOutPerMTok: 75},
		"flash":       {Type: "openai", PriceInPerMTok: 0.3, PriceOutPerMTok: 2.5},
		"mystery":     {Type: "openai", BaseURL: "https://api.example.com/v1"},
		"codex-login": {Type: "cli"},
		"dory":        {Type: "openai", Serve: "dory"},
		"ollama":      {Type: "openai", BaseURL: "http://localhost:11434/v1"},
	}}
	want := "codex-login dory ollama flash opus mystery"
	if got := strings.Join(c.FallbackOrder(), " "); got != want {
		t.Errorf("order %q, want %q", got, want)
	}
}
