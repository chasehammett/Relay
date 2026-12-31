// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Turning config entries into live agents.

package config

import (
	"context"
	"fmt"
	"github.com/chasehammett/relay/internal/keys"
	"github.com/chasehammett/relay/internal/localmodels"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chasehammett/relay/internal/agent"
)

// DefaultAgentTimeout is the limit on one agent call when timeout_minutes is not set,
// so a hung CLI or a server that never answers cannot stall a run forever.
const DefaultAgentTimeout = 30 * time.Minute

func agentTimeout(s AgentSpec) time.Duration {
	if s.TimeoutMinutes > 0 {
		return time.Duration(s.TimeoutMinutes) * time.Minute
	}
	return DefaultAgentTimeout
}

// Build turns one agent spec into a live agent. Every agent type gets the
// same wall-clock limit per call (timeout_minutes, default 30): CLI agents
// enforce it on their process group, API agents through Timed.
func Build(ctx context.Context, name string, s AgentSpec) (agent.Agent, error) {
	if s.Serve != "" {
		p, err := localmodels.Ensure(ctx, s.Serve)
		if err != nil {
			return nil, fmt.Errorf("agent %s: model %s: %w", name, s.Serve, err)
		}
		s = served(s, p)
	}
	a, err := build(ctx, name, s)
	if err != nil {
		return nil, err
	}
	if s.Type != "cli" {
		a = agent.Timed{Agent: a, D: agentTimeout(s)}
	}
	if s.MaxConcurrency > 0 {
		a = agent.NewLimited(a, s.MaxConcurrency)
	}
	return a, nil
}

func build(ctx context.Context, name string, s AgentSpec) (agent.Agent, error) {
	switch s.Type {
	case "cli":
		return &agent.CLI{ID: name, Command: s.Command, Stdin: s.Stdin, Env: s.Env, Output: s.Output, ReadOnlyArgs: s.ReadOnlyArgs,
			Timeout: agentTimeout(s)}, nil
	case "openai":
		return buildOpenAI(name, s)
	case "anthropic":
		return buildAnthropic(name, s)
	case "bedrock":
		client, err := agent.NewBedrockClient(ctx, s.Region, s.Profile)
		if err != nil {
			return nil, fmt.Errorf("agent %s: %w", name, err)
		}
		return &agent.Bedrock{ID: name, ModelID: s.ModelID, Client: client, MaxTurns: s.MaxTurns,
			MaxTokens: s.MaxTokens, PriceInMTok: s.PriceInPerMTok, PriceOutMT: s.PriceOutPerMTok,
			AllowShell: s.AllowShell, ShellEnv: s.ShellEnv, PreToolHook: s.PreToolHook, ContextTokens: s.ContextTokens, MaxChecks: s.MaxChecks}, nil
	}
	return nil, fmt.Errorf("agent %s: unknown type %q", name, s.Type)
}

// served fills an agent's address and model from the profile it serves.
func served(s AgentSpec, p localmodels.Profile) AgentSpec {
	if s.BaseURL == "" {
		s.BaseURL = p.URL() + "/v1"
	}
	if s.ModelID == "" {
		s.ModelID = p.ModelID()
	}
	if s.Provider == "" {
		s.Provider = "llamacpp"
	}
	return s
}

// apiKey reads an agent's key from the environment; an empty keyEnv means
// the server needs none.
func apiKey(name, keyEnv string) (string, error) {
	if keyEnv == "" {
		return "", nil
	}
	key := keys.Lookup(keyEnv)
	if key == "" {
		return "", fmt.Errorf("agent %s: %s is not set; run relay connect, or export it", name, keyEnv)
	}
	return key, nil
}

func buildOpenAI(name string, s AgentSpec) (agent.Agent, error) {
	if h := s.Harness; h != "" && h != HarnessRelay {
		return externalHarness(name, s)
	}
	base := s.BaseURL
	if base == "" {
		base = DefaultOpenAIURL
	}
	keyEnv := s.APIKeyEnv
	if keyEnv == "" && base == DefaultOpenAIURL {
		keyEnv = "OPENAI_API_KEY"
	}
	key, err := apiKey(name, keyEnv)
	if err != nil {
		return nil, err
	}
	return &agent.OpenAI{ID: name, BaseURL: base, ModelID: s.ModelID, APIKey: key, ProviderID: s.Provider,
		Headers: s.Headers, ExtraBody: s.ExtraBody, MaxTurns: s.MaxTurns, MaxTokens: int(s.MaxTokens),
		PriceInMTok: s.PriceInPerMTok, PriceOutMTok: s.PriceOutPerMTok, PriceCachedInMTok: s.PriceCachedInPerMTok, AllowShell: s.AllowShell, ShellEnv: s.ShellEnv, PreToolHook: s.PreToolHook,
		ContextTokens: s.ContextTokens, MaxChecks: s.MaxChecks}, nil
}

func buildAnthropic(name string, s AgentSpec) (agent.Agent, error) {
	keyEnv := s.APIKeyEnv
	if keyEnv == "" && (s.BaseURL == "" || strings.Contains(s.BaseURL, "anthropic.com")) {
		keyEnv = "ANTHROPIC_API_KEY"
	}
	key, err := apiKey(name, keyEnv)
	if err != nil {
		return nil, err
	}
	official := s.BaseURL == "" || strings.Contains(s.BaseURL, "anthropic.com")
	cache := official
	if s.PromptCache != nil {
		cache = *s.PromptCache
	}
	return &agent.Anthropic{ID: name, BaseURL: s.BaseURL, ModelID: s.ModelID, APIKey: key, Headers: s.Headers, PromptCache: cache, PriceCachedInMTok: s.PriceCachedInPerMTok,
		MaxTurns: s.MaxTurns, MaxTokens: int(s.MaxTokens), PriceInMTok: s.PriceInPerMTok, PriceOutMTok: s.PriceOutPerMTok,
		AllowShell: s.AllowShell, ShellEnv: s.ShellEnv, PreToolHook: s.PreToolHook, ContextTokens: s.ContextTokens, MaxChecks: s.MaxChecks}, nil
}

// RoleAgents holds the live agent for each role. Escalation may be nil.
// Fallbacks maps an agent's name to the live agent that replaces it when it
// keeps failing.
type RoleAgents struct {
	Planner, Worker, Escalation, Verifier agent.Agent
	Fallbacks                             map[string]agent.Agent
	// FallbackOrder is resilience.auto_fallback's candidates, cheapest
	// first, each built only if a call falls back to it. Empty when off.
	FallbackOrder []agent.Agent
	// Pool is the set of workers tasks are spread across; it always contains
	// at least Worker. Routes maps a planner difficulty to a worker.
	Pool   []agent.Agent
	Routes map[string]agent.Agent
	// Advisors are the team's advisors by name (team.advisors).
	Advisors map[string]agent.Agent
}

// lazyOrder is the auto-fallback candidates. An agent already built is
// shared; the rest are built only when a call reaches them, through the
// same builder, so they still share one instance afterwards.
func (b *roleBuilder) lazyOrder() []agent.Agent {
	var out []agent.Agent
	for _, name := range b.cfg.FallbackOrder() {
		if a, ok := b.built[name]; ok && a != nil {
			out = append(out, a)
			continue
		}
		name := name
		out = append(out, &agent.Lazy{ID: name, Build: func() (agent.Agent, error) { return b.buildOne(name) }})
	}
	return out
}

// BuildRoles constructs each named agent once and assigns it to its roles.
func BuildRoles(ctx context.Context, c *Config) (RoleAgents, error) {
	return BuildRolesWith(ctx, c, nil)
}

// AgentFactory builds the agent for a name, given the default builder. It is
// how relay records a run (wrap each real agent) or replays one (never build
// the real agents at all).
type AgentFactory func(name string, build func() (agent.Agent, error)) (agent.Agent, error)

// BuildRolesWith is BuildRoles with a custom factory; nil means Build.
func BuildRolesWith(ctx context.Context, c *Config, factory AgentFactory) (RoleAgents, error) {
	c.ApplySandbox()
	b := &roleBuilder{ctx: ctx, cfg: c, built: map[string]agent.Agent{}, factory: factory, lock: &sync.Mutex{}}
	return b.roles()
}

// Builder builds agents by name, each once, so the roles and the factory
// stages that name the same agent share one instance and one concurrency
// limit. It is safe for concurrent use.
type Builder struct {
	mu sync.Mutex
	b  *roleBuilder
}

// NewBuilder returns a Builder for c; factory may be nil.
func NewBuilder(ctx context.Context, c *Config, factory AgentFactory) *Builder {
	c.ApplySandbox()
	bl := &Builder{}
	bl.b = &roleBuilder{ctx: ctx, cfg: c, built: map[string]agent.Agent{}, factory: factory, lock: &bl.mu}
	return bl
}

// Get returns the named agent, building it on first use.
func (b *Builder) Get(name string) (agent.Agent, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.b.cfg.Agents[name]; !ok {
		return nil, fmt.Errorf("unknown agent %q", name)
	}
	b.b.err = nil
	a := b.b.get(name)
	return a, b.b.err
}

// Roles returns the role agents, sharing instances with Get.
func (b *Builder) Roles() (RoleAgents, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.b.err = nil
	return b.b.roles()
}

func (b *roleBuilder) roles() (RoleAgents, error) {
	c := b.cfg
	r := RoleAgents{
		Planner:    b.get(c.Roles.Planner),
		Worker:     b.get(c.Roles.Worker),
		Escalation: b.get(c.Roles.Escalation),
		Verifier:   b.get(c.Roles.Verifier),
		Pool:       b.list(c.Routing.Pool),
		Routes:     b.byKey(c.Routing.ByDifficulty),
		Fallbacks:  b.byKey(c.Resilience.Fallbacks),
		Advisors:   map[string]agent.Agent{},
	}
	for _, name := range c.Team.Advisors {
		r.Advisors[name] = b.get(name)
	}
	if len(r.Pool) == 0 {
		r.Pool = []agent.Agent{r.Worker}
	}
	if c.Resilience.AutoFallback {
		r.FallbackOrder = b.lazyOrder()
	}
	return r, b.err
}

// roleBuilder builds each named agent once, so roles that name the same
// agent share one instance, and keeps the first error.
type roleBuilder struct {
	ctx     context.Context
	cfg     *Config
	built   map[string]agent.Agent
	err     error
	factory AgentFactory
	// lock guards a fallback built while a run is going: the Builder's own
	// mutex when there is one, so Get and a late build never race.
	lock sync.Locker
}

// buildOne builds (or returns) one agent for a lazy fallback.
func (b *roleBuilder) buildOne(name string) (agent.Agent, error) {
	b.lock.Lock()
	defer b.lock.Unlock()
	saved := b.err
	b.err = nil
	a := b.get(name)
	err := b.err
	b.err = saved
	if err == nil && a == nil {
		err = fmt.Errorf("unknown agent %q", name)
	}
	return a, err
}

func (b *roleBuilder) get(name string) agent.Agent {
	if name == "" || b.err != nil {
		return nil
	}
	if a, ok := b.built[name]; ok {
		return a
	}
	build := func() (agent.Agent, error) { return Build(b.ctx, name, b.cfg.Agents[name]) }
	var a agent.Agent
	var err error
	if b.factory != nil {
		a, err = b.factory(name, build)
	} else {
		a, err = build()
	}
	if err != nil {
		b.err = err
		return nil
	}
	b.built[name] = a
	return a
}

func (b *roleBuilder) list(names []string) []agent.Agent {
	var out []agent.Agent
	for _, n := range names {
		if a := b.get(n); a != nil {
			out = append(out, a)
		}
	}
	return out
}

// byKey builds the agent each key maps to, e.g. difficulty -> agent.
func (b *roleBuilder) byKey(m map[string]string) map[string]agent.Agent {
	if len(m) == 0 {
		return nil
	}
	out := map[string]agent.Agent{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if a := b.get(m[k]); a != nil {
			out[k] = a
		}
	}
	return out
}
