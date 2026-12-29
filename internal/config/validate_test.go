// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package config

import "testing"

func TestExtraBodyValidation(t *testing.T) {
	base := func(spec AgentSpec) *Config {
		return &Config{Agents: map[string]AgentSpec{"a": spec}, Roles: Roles{Planner: "a", Worker: "a", Verifier: "a"}}
	}
	pin := map[string]any{"provider": map[string]any{"only": []any{"google-vertex"}}}
	if err := base(AgentSpec{Type: "openai", ModelID: "m", ExtraBody: pin}).validateAgents(); err != nil {
		t.Fatalf("a provider pin should be allowed: %v", err)
	}
	for name, spec := range map[string]AgentSpec{
		"reserved field": {Type: "openai", ModelID: "m", ExtraBody: map[string]any{"messages": []any{}}},
		"anthropic":      {Type: "anthropic", ModelID: "m", ExtraBody: pin},
		"other harness":  {Type: "openai", ModelID: "m", BaseURL: "http://x", Harness: HarnessCodex, ExtraBody: pin},
	} {
		if err := base(spec).validateAgents(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
