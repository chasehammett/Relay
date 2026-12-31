// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package config loads relay.json and builds agents from it.
//
//	config.go    the schema, defaults, and loading
//	validate.go  one check per section, with deterministic error messages
//	build.go     turning config entries into live agents, shared across roles
//	sample.go    the starter config written by relay init
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chasehammett/relay/internal/agent"
)

type AgentSpec struct {
	Type string `json:"type"` // "cli", "bedrock", "openai" or "anthropic"

	// cli
	Command        []string `json:"command,omitempty"`
	Stdin          bool     `json:"stdin,omitempty"`
	Env            []string `json:"env,omitempty"`
	TimeoutMinutes int      `json:"timeout_minutes,omitempty"`
	Output         string   `json:"output,omitempty"` // "text" (default) or "claude-json"
	// ReadOnlyArgs are flags for read-only calls (planner, verifier, plan
	// mode): ["--permission-mode", "plan"] for Claude Code, ["--sandbox",
	// "read-only"] for Codex. A flag already in command has its value swapped.
	ReadOnlyArgs []string `json:"read_only_args,omitempty"`

	// bedrock
	ModelID         string  `json:"model_id,omitempty"`
	Region          string  `json:"region,omitempty"`
	Profile         string  `json:"profile,omitempty"`
	MaxTurns        int     `json:"max_turns,omitempty"`
	MaxTokens       int32   `json:"max_tokens,omitempty"`
	PriceInPerMTok  float64 `json:"price_in_per_mtok,omitempty"`
	PriceOutPerMTok float64 `json:"price_out_per_mtok,omitempty"`
	// PriceCachedInPerMTok is the price of an input token the server served
	// from its prompt cache. Unset: the input price for openai agents, so
	// nothing is assumed, and Anthropic's published rate for anthropic ones.
	PriceCachedInPerMTok float64 `json:"price_cached_in_per_mtok,omitempty"`
	// PromptCache asks an anthropic agent's server to cache the prompt.
	// Default: on for Anthropic's own API, off for other servers, which may
	// not accept the cache markers.
	PromptCache *bool `json:"prompt_cache,omitempty"`
	AllowShell  bool  `json:"allow_shell,omitempty"`
	// ShellEnv names extra environment variables run_command may see. By
	// default it gets only PATH, HOME, locale, proxy and toolchain variables,
	// never API keys or cloud credentials.
	ShellEnv []string `json:"shell_env,omitempty"`
	// PreToolHook is a command that sees every tool call relay's harness is
	// about to run, as JSON on stdin, and blocks it with a non-zero exit;
	// what it prints is the reason the model reads. "./" paths resolve
	// against the config file. CLI agents have their own hooks.
	PreToolHook []string `json:"pre_tool_hook,omitempty"`

	// openai: any Chat Completions server (OpenAI, OpenRouter, Groq, Ollama,
	// vLLM, ...). model_id, max_turns, max_tokens, prices and allow_shell
	// above apply too. The key is read from the environment, never the file.
	BaseURL   string            `json:"base_url,omitempty"`    // default https://api.openai.com/v1
	APIKeyEnv string            `json:"api_key_env,omitempty"` // default OPENAI_API_KEY for api.openai.com
	Provider  string            `json:"provider,omitempty"`    // for traces: openai, ollama, groq, ...
	Headers   map[string]string `json:"headers,omitempty"`
	// ExtraBody is added to every request body, for server options the
	// Chat Completions API does not define. With OpenRouter,
	// {"provider": {"only": ["google-vertex"], "allow_fallbacks": false}}
	// pins one host, so every call (and every benchmark arm) hits the same
	// deployment. It may not set model, messages, tools or max_tokens.
	ExtraBody map[string]any `json:"extra_body,omitempty"`

	// Serve names a local model profile (relay models add) that this
	// agent's model runs from: relay starts it the first time a run needs
	// it, and fills in base_url and model_id when they are empty.
	Serve string `json:"serve,omitempty"`

	// MaxConcurrency caps calls to this agent in flight at once, across every
	// role and factory stage that uses it. Set it to the server's slot count
	// (OLLAMA_NUM_PARALLEL, or vLLM's --max-num-seqs) so relay keeps a local
	// server's batch full without queueing past it. 0: no limit.
	MaxConcurrency int `json:"max_concurrency,omitempty"`

	// Harness is the agent loop that drives an openai agent's model:
	// "relay" (default, relay's own loop), "claude-code" (Claude Code pointed
	// at the server's Anthropic Messages endpoint) or "codex" (Codex pointed
	// at its Responses endpoint). See docs/HARNESS.md.
	Harness string `json:"harness,omitempty"`
	// ContextTokens is the model's context window, so relay's harness
	// compacts the conversation before it fills. Default 32768 for openai
	// agents, 128000 for bedrock.
	ContextTokens int `json:"context_tokens,omitempty"`
	// MaxChecks is how many times relay's harness runs the gates inside one
	// worker call and hands failures back before returning. Default 2;
	// negative turns it off.
	MaxChecks int `json:"max_checks,omitempty"`
}

// DefaultOpenAIURL is used when an openai agent sets no base_url.
const DefaultOpenAIURL = "https://api.openai.com/v1"

type Gate struct {
	Name           string `json:"name"`
	Run            string `json:"run"`
	TimeoutMinutes int    `json:"timeout_minutes,omitempty"`
	// Scope "changed" runs the gate only on what a task touched: {packages}
	// in Run becomes the changed Go packages and {files} the changed files.
	// On the merged result the gate always runs in full ({packages} = ./...,
	// {files} = .). Default "all": run as written every time.
	Scope string `json:"scope,omitempty"`
	// Env names extra environment variables the command may see. A gate runs
	// code an agent wrote, so by default it gets no keys or tokens.
	Env []string `json:"env,omitempty"`
}

// ScopeChanged limits a gate to what a task changed.
const ScopeChanged = "changed"

type Roles struct {
	Planner    string `json:"planner"`
	Worker     string `json:"worker"`
	Escalation string `json:"escalation,omitempty"`
	Verifier   string `json:"verifier"`
}

type Config struct {
	Agents             map[string]AgentSpec `json:"agents"`
	Roles              Roles                `json:"roles"`
	Gates              []Gate               `json:"gates"`
	MaxAttempts        int                  `json:"max_attempts"`        // worker tries per task
	EscalationAttempts int                  `json:"escalation_attempts"` // stronger agent tries after that
	Parallel           int                  `json:"parallel"`            // workers at once
	MaxRounds          int                  `json:"max_rounds"`          // verify -> fix -> verify cycles
	BudgetUSD          float64              `json:"budget_usd,omitempty"`
	// MaxTasks caps the plan, so a runaway planner cannot fan out hundreds
	// of agent runs. Default 30. A bigger plan is sent back to the planner.
	MaxTasks int `json:"max_tasks,omitempty"`
	// SoloFirst skips the planner for round 1: one worker takes the whole
	// goal, and the gates and verifier check the result as usual. Only if
	// it does not pass does the planner plan the team's work for round 2,
	// seeing the code as it is and the verifier's issues. Easy goals then
	// cost about what one agent costs, still checked. Needs max_rounds >= 2
	// for the team to take over.
	SoloFirst bool `json:"solo_first,omitempty"`
	// TeamAfterFailedSolo lets the team take over even when the solo worker
	// never got its change through the gates. Off by default: in measured
	// runs a team of the same workers then repeated the same failure at
	// several times the cost. The team still takes over when the solo work
	// landed and the verifier refused it, which is where planning helps.
	TeamAfterFailedSolo bool `json:"team_after_failed_solo,omitempty"`
	// MaxFixTasks caps the fix tasks a verifier can create in one round.
	// Default 10; the rest are folded into the last one.
	MaxFixTasks int        `json:"max_fix_tasks,omitempty"`
	Resilience  Resilience `json:"resilience,omitempty"`
	Routing     Routing    `json:"routing,omitempty"`
	// Team puts the agents of a run on a shared channel, so they work like a
	// dev team: they post updates, claim the files they change, and ask
	// advisors when stuck. Off unless enabled.
	Team Team `json:"team,omitempty"`
	// Proof is the command that shows the merged change works, run after the
	// gates pass and shown to the verifier. See ProofSpec.
	Proof *ProofSpec `json:"proof,omitempty"`
	// VerifierEvidence sets how much evidence a verifier's "satisfied" needs.
	// Empty: a line the merged change made plus any check that passed.
	// "strict": a named test or proof artifact instead of a whole gate, and
	// a verdict that judges no requirement cannot pass.
	VerifierEvidence string `json:"verifier_evidence,omitempty"`
	// Sandbox confines the commands that run agent-written code: gates,
	// proof, check stations and run_command. See SandboxSpec.
	Sandbox *SandboxSpec `json:"sandbox,omitempty"`
	// Factory, if set, is the blueprint relay serve and relay factory run.
	Factory *Factory `json:"factory,omitempty"`
}

// ProofSpec is how a run proves its change works: usually the full test
// suite, writing its report as evidence. Run executes in the
// merged checkout with RELAY_PROOF_DIR set to an empty directory for the
// evidence. With Required, a run passes only when Run exits 0 and leaves at
// least one file there.
type ProofSpec struct {
	Run            string   `json:"run"`
	Required       bool     `json:"required,omitempty"`
	TimeoutMinutes int      `json:"timeout_minutes,omitempty"`
	Env            []string `json:"env,omitempty"`
	// Expect lists evidence the change must produce, as paths or patterns
	// under RELAY_PROOF_DIR, such as "exports/a.csv". Each missing one is
	// named, and a run that requires proof does not pass without them.
	Expect []string `json:"expect,omitempty"`
}

// SandboxSpec confines commands on agent-written code with bubblewrap
// (Linux): the machine read-only except the checkout, /tmp and build
// caches; SSH, cloud and registry credentials and agents' logins hidden;
// no network unless Network is true. Hide and Write add paths, absolute or
// under the home folder.
type SandboxSpec struct {
	Kind    string   `json:"kind"`
	Network bool     `json:"network,omitempty"`
	Hide    []string `json:"hide,omitempty"`
	Write   []string `json:"write,omitempty"`
}

// ApplySandbox makes the config's sandbox the one every command on
// agent-written code runs in, or turns it off.
func (c *Config) ApplySandbox() {
	if c.Sandbox == nil {
		agent.SetSandbox(nil)
		return
	}
	agent.SetSandbox(&agent.Sandbox{Kind: c.Sandbox.Kind, Network: c.Sandbox.Network, Hide: c.Sandbox.Hide, Write: c.Sandbox.Write})
}

// Team configures the channel agents share while they work at once.
type Team struct {
	Enabled bool `json:"enabled,omitempty"`
	// Advisors are agents any teammate can ask a question and wait for the
	// answer, e.g. a frontier model the cheap workers consult when stuck.
	// They answer read-only, through the run's budget.
	Advisors []string `json:"advisors,omitempty"`
	// MaxAsks caps each teammate's questions to advisors per task (default 3).
	MaxAsks int `json:"max_asks,omitempty"`
	// Names are what teammates are called, handed out in order, each once
	// per channel. Default: a list of bird names (team.Names).
	Names []string `json:"names,omitempty"`
}

// Routing decides which worker gets each task and each attempt.
type Routing struct {
	// Pool spreads tasks across several worker agents, round robin in plan
	// order. Empty means just roles.worker.
	Pool []string `json:"pool,omitempty"`
	// RotateOnRetry gives each retry of a task to the next pool member, so a
	// task one model is stuck on gets a different model's attempt.
	RotateOnRetry bool `json:"rotate_on_retry,omitempty"`
	// ByDifficulty sends tasks the planner tagged easy, medium or hard to a
	// specific agent, e.g. {"hard": "claude"}. Untagged tasks use the pool.
	ByDifficulty map[string]string `json:"by_difficulty,omitempty"`
}

// Difficulties the planner may assign.
var Difficulties = []string{"easy", "medium", "hard"}

// Resilience controls how relay survives agents that crash, time out or
// return errors. It applies to every role.
type Resilience struct {
	// CallRetries is how many extra times a failed agent call is retried
	// before moving to the agent's fallback. Default 2; set 0 to disable.
	CallRetries *int `json:"call_retries,omitempty"`
	// BackoffSeconds is the delay before the first retry. It doubles on each
	// retry, with jitter. Default 2.
	BackoffSeconds float64 `json:"backoff_seconds,omitempty"`
	// BreakerThreshold is how many consecutive failures take an agent out of
	// the rest of the run, so a dead endpoint stops costing time. Default 3.
	BreakerThreshold int `json:"breaker_threshold,omitempty"`
	// MaxBackoffSeconds caps any single retry delay, including one a server
	// asks for with Retry-After. Default 60.
	MaxBackoffSeconds float64 `json:"max_backoff_seconds,omitempty"`
	// Fallbacks maps an agent to the agent used when it keeps failing,
	// e.g. {"ergo": "claude"}. Chains are followed; cycles are rejected.
	Fallbacks map[string]string `json:"fallbacks,omitempty"`
	// AutoFallback, when an agent fails (a refused key, a plan limit, a
	// server that is down), tries the config's other agents, cheapest
	// first: plans and local models, then API models by price. Explicit
	// fallbacks come first. budget_usd still caps the spend.
	AutoFallback bool `json:"auto_fallback,omitempty"`
}

// Retries returns the configured call retries, or the default.
func (r Resilience) Retries() int {
	if r.CallRetries == nil {
		return 2
	}
	return max(0, *r.CallRetries)
}

// Backoff returns the first retry delay in seconds.
func (r Resilience) Backoff() float64 {
	if r.BackoffSeconds <= 0 {
		return 2
	}
	return r.BackoffSeconds
}

// MaxBackoff returns the cap on one retry delay, in seconds.
func (r Resilience) MaxBackoff() float64 {
	if r.MaxBackoffSeconds <= 0 {
		return 60
	}
	return r.MaxBackoffSeconds
}

// Threshold returns the circuit-breaker threshold.
func (r Resilience) Threshold() int {
	if r.BreakerThreshold <= 0 {
		return 3
	}
	return r.BreakerThreshold
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data, filepath.Dir(path))
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse reads a config from bytes; dir is where relative agent commands
// resolve from. A config that parses but fails validation is returned
// along with the error.
func Parse(data []byte, dir string) (*Config, error) {
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	c.defaults()
	c.resolveCommands(dir)
	return &c, c.Validate()
}

// resolveCommands makes "./x" and "../x" agent commands relative to the
// config file, not to whichever worktree the agent happens to run in.
func (c *Config) resolveCommands(dir string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	for name, a := range c.Agents {
		if a.Type == "cli" {
			a.Command = relativeTo(abs, a.Command)
		}
		a.PreToolHook = relativeTo(abs, a.PreToolHook)
		c.Agents[name] = a
	}
}

// relativeTo resolves a command whose program starts with ./ or ../ against
// dir, and returns any other command unchanged.
func relativeTo(dir string, cmd []string) []string {
	if len(cmd) == 0 || !(strings.HasPrefix(cmd[0], "./") || strings.HasPrefix(cmd[0], "../")) {
		return cmd
	}
	out := append([]string(nil), cmd...)
	out[0] = filepath.Join(dir, out[0])
	return out
}

func (c *Config) defaults() {
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 3
	}
	if c.EscalationAttempts < 0 {
		c.EscalationAttempts = 0
	} else if c.EscalationAttempts == 0 && c.Roles.Escalation != "" {
		c.EscalationAttempts = 1
	}
	if c.Parallel <= 0 {
		c.Parallel = 3
	}
	if c.MaxRounds <= 0 {
		c.MaxRounds = 2
	}
	if c.MaxTasks <= 0 {
		c.MaxTasks = 30
	}
	if c.MaxFixTasks <= 0 {
		c.MaxFixTasks = 10
	}
}

// FallbackOrder is every agent, cheapest first, for auto_fallback: coding
// CLIs on a plan and local models (no charge per call), then API models by
// price per million tokens, and last those with no price set, since their
// cost is unknown. Ties keep name order.
func (c *Config) FallbackOrder() []string {
	type ranked struct {
		name string
		tier int
		cost float64
	}
	var all []ranked
	for name, a := range c.Agents {
		r := ranked{name: name, tier: 2, cost: a.PriceInPerMTok + a.PriceOutPerMTok}
		switch {
		case a.Type == "cli" || a.Serve != "" || isLocalURL(a.BaseURL):
			r.tier, r.cost = 0, 0
		case r.cost > 0:
			r.tier = 1
		}
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].tier != all[j].tier {
			return all[i].tier < all[j].tier
		}
		if all[i].cost != all[j].cost {
			return all[i].cost < all[j].cost
		}
		return all[i].name < all[j].name
	})
	out := make([]string, len(all))
	for i, r := range all {
		out[i] = r.name
	}
	return out
}

func isLocalURL(u string) bool {
	u = strings.ToLower(u)
	return strings.Contains(u, "://localhost") || strings.Contains(u, "://127.0.0.1") || strings.Contains(u, "://[::1]")
}
