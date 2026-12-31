// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package panel

import (
	"context"
	"encoding/json"
	"os"
	"sync"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/localmodels"
	"github.com/chasehammett/relay/internal/subscription"
)

// found is what a starter config can use on this machine.
type found struct {
	local  []localmodels.Status // saved local models
	codex  bool                 // Codex signed in with ChatGPT
	claude bool                 // Claude Code signed in
}

// detect looks for usable agents; tests replace it.
var detect = func(ctx context.Context) found {
	var f found
	if list, err := localmodels.Open("").List(ctx); err == nil {
		f.local = list
	}
	var wg sync.WaitGroup
	for _, name := range []string{"codex", "claude"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bin, err := subscription.Binary(name)
			if err != nil {
				return
			}
			_, status, _ := subscription.Profile(name, "")
			ok := subscription.SignedIn(ctx, name, bin, status, nil) == nil
			if name == "codex" {
				f.codex = ok
			} else {
				f.claude = ok
			}
		}()
	}
	wg.Wait()
	return f
}

// machineAgents chooses the starter's agents from what this machine has: a
// saved local model writes (free per token), a signed-in plan CLI plans and
// judges. It reports false when nothing is found, and the sample stands.
func machineAgents(ctx context.Context) (agents map[string]config.AgentSpec, roles config.Roles, ok bool) {
	f := detect(ctx)
	agents = map[string]config.AgentSpec{}
	var big, small string
	for _, name := range []string{"codex", "claude"} {
		if (name == "codex" && !f.codex) || (name == "claude" && !f.claude) {
			continue
		}
		spec, _, err := subscription.Profile(name, "")
		if err != nil {
			continue
		}
		id := name + "-login"
		agents[id] = spec
		if big == "" {
			big = id
		}
	}
	if m := pickLocal(f.local); m != nil {
		agents[m.Name] = config.AgentSpec{Type: "openai", Serve: m.Name, AllowShell: true, ContextTokens: m.Ctx,
			MaxTokens: 8192, MaxTurns: 80, TimeoutMinutes: 30, MaxConcurrency: 1}
		small = m.Name
	}
	switch {
	case big == "" && small == "":
		return nil, config.Roles{}, false
	case big == "":
		big = small
	case small == "":
		small = big
	}
	roles = config.Roles{Planner: big, Worker: small, Verifier: big}
	if big != small {
		roles.Escalation = big
	}
	return agents, roles, true
}

// pickLocal prefers a saved model that is running.
func pickLocal(list []localmodels.Status) *localmodels.Status {
	for i := range list {
		if list[i].State == localmodels.Ready {
			return &list[i]
		}
	}
	if len(list) > 0 {
		return &list[0]
	}
	return nil
}

// fitStarter replaces the sample's agents with this machine's, when it has
// any, and drops the sample's API-only settings that no longer apply.
// RELAY_STARTER=sample keeps the sample as it is.
func fitStarter(ctx context.Context, raw map[string]json.RawMessage) {
	if os.Getenv("RELAY_STARTER") == "sample" {
		return
	}
	agents, roles, ok := machineAgents(ctx)
	if !ok {
		return
	}
	raw["agents"], _ = json.Marshal(agents)
	raw["roles"], _ = json.Marshal(roles)
	// The sample's fallbacks name its own agents; switch to whatever is
	// cheapest and working instead.
	raw["resilience"] = json.RawMessage(`{"auto_fallback": true}`)
	delete(raw, "budget_usd") // local models and plans are not metered
	raw["parallel"], _ = json.Marshal(1)
}
