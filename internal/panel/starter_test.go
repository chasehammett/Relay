// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package panel

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/localmodels"
)

func starterWith(t *testing.T, f found) *config.Config {
	t.Helper()
	t.Setenv("RELAY_STARTER", "")
	old := detect
	detect = func(context.Context) found { return f }
	t.Cleanup(func() { detect = old })
	b, err := Starter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(b, &raw)
	c, err := config.Parse(b, t.TempDir())
	if err != nil {
		t.Fatalf("starter does not parse: %v\n%s", err, b)
	}
	return c
}

func TestStarterFitsTheMachine(t *testing.T) {
	dory := localmodels.Status{Profile: localmodels.Profile{Name: "dory", Ctx: 65536}, State: localmodels.Stopped}
	c := starterWith(t, found{codex: true, local: []localmodels.Status{dory}})
	if c.Roles.Worker != "dory" || c.Roles.Verifier != "codex-login" || c.Roles.Planner != "codex-login" || c.Roles.Escalation != "codex-login" {
		t.Errorf("local writes, Codex plans and judges: %+v", c.Roles)
	}
	if c.Agents["dory"].Serve != "dory" || c.Agents["dory"].ContextTokens != 65536 || c.BudgetUSD != 0 {
		t.Errorf("dory agent: %+v, budget %v", c.Agents["dory"], c.BudgetUSD)
	}
	if _, ergo := c.Agents["ergo"]; ergo {
		t.Error("the sample's Ergo is still there")
	}
	if !c.Resilience.AutoFallback || len(c.Resilience.Fallbacks) != 0 {
		t.Errorf("a fitted starter switches to the cheapest working agent: %+v", c.Resilience)
	}

	c = starterWith(t, found{claude: true})
	if c.Roles.Worker != "claude-login" || c.Roles.Escalation != "" {
		t.Errorf("only Claude Code: %+v", c.Roles)
	}
	c = starterWith(t, found{local: []localmodels.Status{{Profile: localmodels.Profile{Name: "a"}}, {Profile: localmodels.Profile{Name: "b"}, State: localmodels.Ready}}})
	if c.Roles.Worker != "b" || c.Roles.Verifier != "b" {
		t.Errorf("only local models, the running one first: %+v", c.Roles)
	}
	c = starterWith(t, found{})
	if _, ergo := c.Agents["ergo"]; !ergo {
		t.Error("with nothing found, the sample stands")
	}
}
