// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package config

// Validation: one function per config section, run in a fixed order and over
// sorted names, so the same mistake always produces the same message.

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chasehammett/relay/internal/agent"
)

// Validate reports the first problem in the config, or nil.
func (c *Config) Validate() error {
	for _, check := range []func() error{c.validateAgents, c.validateRoles, c.validateRouting, c.validateTeam, c.validateFallbacks, c.validateGates, c.validateFactory} {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateAgents() error {
	for _, name := range slices.Sorted(maps.Keys(c.Agents)) {
		a := c.Agents[name]
		switch a.Type {
		case "cli":
			if len(a.Command) == 0 {
				return fmt.Errorf("agent %s: cli agents need a command", name)
			}
			if a.Output != "" && a.Output != "text" && a.Output != agent.OutputClaudeJSON {
				return fmt.Errorf("agent %s: output %q is not text or %s", name, a.Output, agent.OutputClaudeJSON)
			}
			if len(a.PreToolHook) > 0 {
				return fmt.Errorf("agent %s: pre_tool_hook works with relay's harness; a cli agent uses its own hooks", name)
			}
		case "bedrock", "openai", "anthropic":
			if err := validModelAgent(name, a); err != nil {
				return err
			}
		default:
			return fmt.Errorf("agent %s: unknown type %q (want cli, bedrock, openai or anthropic)", name, a.Type)
		}
	}
	return nil
}

// validExtraBody allows extra_body only on relay-harness openai agents, and
// never for the fields relay sets itself.
func validExtraBody(name string, a AgentSpec) error {
	if len(a.ExtraBody) == 0 {
		return nil
	}
	if a.Type != "openai" || (a.Harness != "" && a.Harness != HarnessRelay) {
		return fmt.Errorf("agent %s: extra_body works with openai agents on relay's harness", name)
	}
	for _, k := range agent.ReservedBodyFields {
		if _, ok := a.ExtraBody[k]; ok {
			return fmt.Errorf("agent %s: extra_body cannot set %q; relay sets it", name, k)
		}
	}
	return nil
}

func (c *Config) validateGates() error {
	for _, g := range c.Gates {
		if g.Scope != "" && g.Scope != "all" && g.Scope != ScopeChanged {
			return fmt.Errorf("gate %s: scope %q is not all or changed", g.Name, g.Scope)
		}
		if g.Scope == ScopeChanged && !strings.Contains(g.Run, "{packages}") && !strings.Contains(g.Run, "{files}") {
			return fmt.Errorf("gate %s: scope changed needs {packages} or {files} in run", g.Name)
		}
	}
	return nil
}

func (c *Config) validateRoles() error {
	required := []struct{ role, name string }{
		{"planner", c.Roles.Planner}, {"worker", c.Roles.Worker}, {"verifier", c.Roles.Verifier},
	}
	for _, r := range required {
		if r.name == "" {
			return fmt.Errorf("roles.%s is required", r.role)
		}
		if err := c.known("roles."+r.role+" refers to", r.name); err != nil {
			return err
		}
	}
	if c.Roles.Escalation != "" {
		return c.known("roles.escalation refers to", c.Roles.Escalation)
	}
	return nil
}

func (c *Config) validateTeam() error {
	for _, name := range c.Team.Advisors {
		if err := c.known("team.advisors:", name); err != nil {
			return err
		}
	}
	if err := c.validateTeamNames(); err != nil {
		return err
	}
	if c.Team.MaxAsks < 0 {
		return fmt.Errorf("team.max_asks must not be negative")
	}
	if c.Sandbox != nil && c.Sandbox.Kind != "bwrap" {
		return fmt.Errorf("sandbox.kind %q is not supported; use \"bwrap\" (bubblewrap, Linux)", c.Sandbox.Kind)
	}
	if c.VerifierEvidence != "" && c.VerifierEvidence != "strict" && c.VerifierEvidence != "lenient" {
		return fmt.Errorf("verifier_evidence %q: want \"strict\" (the default) or \"lenient\"", c.VerifierEvidence)
	}
	if c.Proof != nil && strings.TrimSpace(c.Proof.Run) == "" {
		return fmt.Errorf("proof.run is empty: give the command that shows the change works")
	}
	if len(c.Team.Advisors) > 0 && !c.Team.Enabled {
		return fmt.Errorf("team.advisors is set but team.enabled is false; enable the team or remove the advisors")
	}
	return nil
}

// validateTeamNames checks team.names: one word each, unique, and never a
// name the channel uses for something else.
func (c *Config) validateTeamNames() error {
	seen := map[string]bool{}
	for _, n := range c.Team.Names {
		k := strings.ToLower(strings.TrimSpace(n))
		if k == "" || k == "all" || k == "human" || strings.ContainsAny(n, "/# \t") || seen[k] || slices.Contains(c.Team.Advisors, n) {
			return fmt.Errorf("team.names: %q must be one unique word, not all, human or an advisor's name", n)
		}
		seen[k] = true
	}
	return nil
}

func (c *Config) validateRouting() error {
	for _, name := range c.Routing.Pool {
		if err := c.known("routing.pool:", name); err != nil {
			return err
		}
	}
	for _, level := range slices.Sorted(maps.Keys(c.Routing.ByDifficulty)) {
		if !slices.Contains(Difficulties, level) {
			return fmt.Errorf("routing.by_difficulty: %q is not one of %v", level, Difficulties)
		}
		if err := c.known("routing.by_difficulty."+level+":", c.Routing.ByDifficulty[level]); err != nil {
			return err
		}
	}
	return nil
}

// validateFallbacks checks every fallback names a known agent and that no
// chain of fallbacks loops back on itself.
func (c *Config) validateFallbacks() error {
	fb := c.Resilience.Fallbacks
	for _, from := range slices.Sorted(maps.Keys(fb)) {
		if err := c.known("resilience.fallbacks:", from); err != nil {
			return err
		}
		if err := c.known("resilience.fallbacks: "+from+" falls back to", fb[from]); err != nil {
			return err
		}
		seen := map[string]bool{from: true}
		for next, ok := fb[from], true; ok; next, ok = fb[next] {
			if seen[next] {
				return fmt.Errorf("resilience.fallbacks: cycle through %q", next)
			}
			seen[next] = true
		}
	}
	return nil
}

// known returns an error if name is not a configured agent.
func (c *Config) known(context, name string) error {
	if _, ok := c.Agents[name]; !ok {
		return fmt.Errorf("%s unknown agent %q", context, name)
	}
	return nil
}

// validateTimeout checks a human stage's default decision.
func (s Stage) validateTimeout() error {
	switch {
	case s.OnTimeout == "":
		return nil
	case s.Kind != StageHuman:
		return fmt.Errorf("on_timeout is for human stages")
	case s.OnTimeout != OnTimeoutApprove && s.OnTimeout != OnTimeoutReject:
		return fmt.Errorf("on_timeout %q is not approve or reject", s.OnTimeout)
	case s.TimeoutMinutes <= 0:
		return fmt.Errorf("on_timeout needs timeout_minutes")
	}
	return nil
}

// validateSchedules checks each schedule has a name, a title and one timetable.
func validateSchedules(list []Schedule) error {
	seen := map[string]bool{}
	for i, sc := range list {
		where := fmt.Sprintf("factory schedule %d (%s)", i+1, sc.Name)
		switch {
		case strings.TrimSpace(sc.Name) == "":
			return fmt.Errorf("%s: a name is required", where)
		case seen[sc.Name]:
			return fmt.Errorf("%s: duplicate schedule name", where)
		case strings.TrimSpace(sc.Title) == "":
			return fmt.Errorf("%s: a title is required; it becomes the item's title", where)
		case (sc.EveryHours > 0) == (sc.At != ""):
			return fmt.Errorf("%s: set every_hours or at, not both", where)
		case sc.EveryHours < 0:
			return fmt.Errorf("%s: every_hours must be positive", where)
		}
		if sc.At != "" {
			if _, err := ParseClock(sc.At); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
		}
		seen[sc.Name] = true
	}
	return nil
}

// ParseClock reads "HH:MM" as minutes after midnight.
func ParseClock(s string) (int, error) {
	var h, m int
	if n, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil || n != 2 || h < 0 || h > 23 || m < 0 || m > 59 || len(s) != 5 {
		return 0, fmt.Errorf("at %q is not a time like 03:30", s)
	}
	return h*60 + m, nil
}

// validModelAgent checks an agent that calls a model API directly.
func validModelAgent(name string, a AgentSpec) error {
	if a.Serve != "" && a.Type != "openai" {
		return fmt.Errorf("agent %s: serve works with openai agents (a local OpenAI-compatible server)", name)
	}
	if a.ModelID == "" && a.Serve == "" {
		return fmt.Errorf("agent %s: %s agents need model_id", name, a.Type)
	}
	if err := validHarness(name, a); err != nil {
		return err
	}
	if err := validExtraBody(name, a); err != nil {
		return err
	}
	if len(a.PreToolHook) > 0 && a.Harness != "" && a.Harness != HarnessRelay {
		return fmt.Errorf("agent %s: pre_tool_hook works with relay's harness, not %s", name, a.Harness)
	}
	return nil
}
