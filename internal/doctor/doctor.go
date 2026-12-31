// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package doctor checks, before a run, that everything relay depends on is
// in place: the repository, every configured agent, and the gates. It never
// sends a prompt, so it costs nothing to run. Each problem comes with the
// command or setting that fixes it.
package doctor

import (
	"context"
	"fmt"
	"github.com/chasehammett/relay/internal/keys"
	"github.com/chasehammett/relay/internal/localmodels"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	awscfg "github.com/aws/aws-sdk-go-v2/config"

	"github.com/chasehammett/relay/internal/clip"
	"github.com/chasehammett/relay/internal/config"
)

// Status of one check.
type Status string

const (
	OK   Status = "ok"
	Warn Status = "warn"
	Fail Status = "fail"
)

// Check is one finding.
type Check struct {
	Name   string
	Status Status
	Detail string
	Fix    string // what to do about it; empty when OK
}

// Env is what the checks touch outside relay, replaceable in tests.
type Env struct {
	LookPath  func(string) (string, error)
	Getenv    func(string) string
	HTTP      *http.Client
	AWSCreds  func(ctx context.Context, region, profile string) error
	GitConfig func(ctx context.Context, dir, key string) string
	// RunSandbox starts an empty sandbox to see that it works.
	RunSandbox func(ctx context.Context, bwrap string) error
}

// DefaultEnv uses the real system.
func DefaultEnv() Env {
	return Env{
		LookPath: exec.LookPath,
		Getenv:   keys.Lookup, // the environment, then keys saved with relay connect
		HTTP:     &http.Client{Timeout: 5 * time.Second},
		AWSCreds: awsCredentials,
		GitConfig: func(ctx context.Context, dir, key string) string {
			out, _ := exec.CommandContext(ctx, "git", "-C", dir, "config", "--get", key).Output()
			return strings.TrimSpace(string(out))
		},
		RunSandbox: func(ctx context.Context, bwrap string) error {
			out, err := exec.CommandContext(ctx, bwrap, "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-net", "true").CombinedOutput()
			if err != nil {
				return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
			}
			return nil
		},
	}
}

// Run performs every check. It never returns early, so one report shows all
// problems at once.
func Run(ctx context.Context, cfg *config.Config, repoDir string, env Env) []Check {
	var out []Check
	out = append(out, checkRepo(ctx, repoDir, env)...)
	used := usedAgents(cfg)
	names := make([]string, 0, len(cfg.Agents))
	for n := range cfg.Agents {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if !used[n] {
			out = append(out, Check{Name: "agent " + n, Status: Warn, Detail: "configured but not used by any role, pool, route or fallback",
				Fix: "remove it from agents, or reference it in roles or routing"})
			continue
		}
		out = append(out, checkAgent(ctx, n, cfg.Agents[n], env))
		if h := checkHook(n, cfg.Agents[n], env); h != nil {
			out = append(out, *h)
		}
		if p := checkPrice(n, cfg.Agents[n]); p != nil {
			out = append(out, *p)
		}
	}
	out = append(out, checkGates(cfg, env)...)
	if t := checkTeam(cfg, used, env); t != nil {
		out = append(out, *t)
	}
	out = append(out, checkSandbox(ctx, cfg, env))
	if cfg.BudgetUSD == 0 && usesAPI(cfg) {
		out = append(out, Check{Name: "budget", Status: Warn, Detail: "no budget_usd set; API spend is unlimited",
			Fix: `add "budget_usd": 10 (or your limit) to relay.json`})
	}
	return out
}

// Failed reports whether any check failed.
func Failed(cs []Check) bool {
	for _, c := range cs {
		if c.Status == Fail {
			return true
		}
	}
	return false
}

func usedAgents(c *config.Config) map[string]bool {
	used := map[string]bool{}
	for _, n := range []string{c.Roles.Planner, c.Roles.Worker, c.Roles.Escalation, c.Roles.Verifier} {
		used[n] = true
	}
	for _, n := range c.Routing.Pool {
		used[n] = true
	}
	for _, n := range c.Routing.ByDifficulty {
		used[n] = true
	}
	for from, to := range c.Resilience.Fallbacks {
		used[from], used[to] = true, true
	}
	for _, n := range c.Team.Advisors {
		used[n] = true
	}
	if c.Factory != nil { // agents that only work a station are used too
		for _, st := range c.Factory.Stages {
			for _, n := range append(append([]string{st.Agent}, st.Cascade...), st.Panel...) {
				used[n] = true
			}
		}
	}
	return used
}

func usesAPI(c *config.Config) bool {
	for _, a := range c.Agents {
		if a.Type == "bedrock" || a.Type == "openai" || a.Type == "anthropic" {
			return true
		}
	}
	return false
}

func checkRepo(ctx context.Context, dir string, env Env) []Check {
	git := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	if _, err := git("rev-parse", "--show-toplevel"); err != nil {
		return []Check{{Name: "repository", Status: Fail, Detail: dir + " is not a git repository", Fix: "run relay inside a git repository, or pass -C <repo>"}}
	}
	if _, err := git("rev-parse", "HEAD"); err != nil {
		return []Check{{Name: "repository", Status: Fail, Detail: "the repository has no commits", Fix: "make an initial commit"}}
	}
	out := []Check{{Name: "repository", Status: OK, Detail: "git repository with commits"}}
	if st, _ := git("status", "--porcelain", "--untracked-files=no"); st != "" {
		out = append(out, Check{Name: "working tree", Status: Fail, Detail: "uncommitted changes; relay starts from HEAD and refuses a dirty tree",
			Fix: "commit or stash your changes"})
	} else {
		out = append(out, Check{Name: "working tree", Status: OK, Detail: "clean"})
	}
	if env.GitConfig(ctx, dir, "user.name") == "" || env.GitConfig(ctx, dir, "user.email") == "" {
		out = append(out, Check{Name: "git identity", Status: Fail, Detail: "user.name or user.email is not set; relay commits as you",
			Fix: `git config --global user.name "Your Name" && git config --global user.email you@example.com`})
	} else {
		out = append(out, Check{Name: "git identity", Status: OK, Detail: env.GitConfig(ctx, dir, "user.name")})
	}
	return out
}

func placeholder(s string) bool {
	return s == "" || strings.ContainsAny(s, "<>") || strings.Contains(s, "PASTE_")
}

func checkAgent(ctx context.Context, name string, a config.AgentSpec, env Env) Check {
	c := Check{Name: "agent " + name + " (" + a.Type + ")"}
	switch a.Type {
	case "cli":
		path, err := env.LookPath(a.Command[0])
		if err != nil {
			c.Status, c.Detail, c.Fix = Fail, fmt.Sprintf("%q is not installed or not on PATH", a.Command[0]),
				"install it, or put its full path in the command"
			return c
		}
		c.Status, c.Detail = OK, path
	case "bedrock":
		if placeholder(a.ModelID) {
			c.Status, c.Detail, c.Fix = Fail, "model_id is still a placeholder", "copy the model or inference profile ID from the Bedrock console into model_id"
			return c
		}
		if strings.HasPrefix(a.ModelID, "amazon.ergo-") {
			c.Status, c.Detail, c.Fix = Fail, "Ergo is served only through cross-Region inference profiles",
				"use global."+a.ModelID+" (or us."+a.ModelID+" to stay in the US)"
			return c
		}
		if err := env.AWSCreds(ctx, a.Region, a.Profile); err != nil {
			c.Status, c.Detail, c.Fix = Fail, "no usable AWS credentials: "+clip.Line(err.Error(), 0),
				"run `aws sso login` (or `aws configure`), or set AWS_PROFILE"
			return c
		}
		c.Status, c.Detail = OK, "credentials found; model "+a.ModelID
	case "openai":
		if a.Serve != "" {
			return checkServed(ctx, c, a)
		}
		return checkOpenAI(ctx, c, a, env)
	case "anthropic":
		return checkAnthropic(c, a, env)
	}
	return c
}

// checkServed checks an agent that runs its own local model: the profile
// exists and its files are there. A stopped model is fine: relay starts it
// when a run needs it.
func checkServed(ctx context.Context, c Check, a config.AgentSpec) Check {
	st, err := localmodels.Open("").Status(ctx, a.Serve)
	if err != nil {
		c.Status, c.Detail, c.Fix = Fail, clip.Line(err.Error(), 0), "add it with relay models add "+a.Serve+" -server <llama-server> -model <file.gguf> -port 8080"
		return c
	}
	for _, f := range []string{st.Server, st.Model} {
		if f == "" || len(st.Command) > 0 {
			continue
		}
		if _, err := os.Stat(f); err != nil {
			c.Status, c.Detail, c.Fix = Fail, "model "+a.Serve+": "+f+" is missing", "fix it with relay models add "+a.Serve+" (same name, new paths)"
			return c
		}
	}
	switch st.State {
	case localmodels.Ready, localmodels.External:
		c.Status, c.Detail = OK, fmt.Sprintf("model %s running at %s", a.Serve, st.URL)
	case localmodels.Starting:
		c.Status, c.Detail = OK, fmt.Sprintf("model %s is loading at %s", a.Serve, st.URL)
	default:
		c.Status, c.Detail = OK, fmt.Sprintf("model %s is stopped; relay starts it when a run needs it", a.Serve)
	}
	return c
}

// checkAnthropic checks an Anthropic agent's model and key. The key is not
// tried against the API: a test call costs money and needs the network.
func checkAnthropic(c Check, a config.AgentSpec, env Env) Check {
	if placeholder(a.ModelID) {
		c.Status, c.Detail, c.Fix = Fail, "model_id is still a placeholder", "set model_id to a Claude model, e.g. claude-sonnet-5-5"
		return c
	}
	keyEnv := a.APIKeyEnv
	if keyEnv == "" && (a.BaseURL == "" || strings.Contains(a.BaseURL, "anthropic.com")) {
		keyEnv = "ANTHROPIC_API_KEY"
	}
	if keyEnv != "" && env.Getenv(keyEnv) == "" {
		c.Status, c.Detail, c.Fix = Fail, keyEnv+" is not set", "export "+keyEnv+"=... (relay never reads keys from relay.json)"
		return c
	}
	c.Status, c.Detail = OK, "model "+a.ModelID
	return c
}

// checkPrice warns when a paid API agent has no prices: its calls then count
// as $0, so budget_usd cannot stop them. Local servers are free and exempt.
func checkPrice(name string, a config.AgentSpec) *Check {
	if a.Type == "cli" || a.PriceInPerMTok > 0 || a.PriceOutPerMTok > 0 || (a.Harness != "" && a.Harness != config.HarnessRelay) {
		return nil
	}
	if b := strings.ToLower(a.BaseURL); a.Type == "openai" && (strings.Contains(b, "localhost") || strings.Contains(b, "127.0.0.1") || strings.Contains(b, "[::1]")) {
		return nil
	}
	return &Check{Name: "price " + name, Status: Warn, Detail: "no price_in_per_mtok or price_out_per_mtok, so this agent's calls count as $0 against budget_usd",
		Fix: "copy the model's prices per million tokens from your provider's pricing page; see docs/COST.md"}
}

func checkOpenAI(ctx context.Context, c Check, a config.AgentSpec, env Env) Check {
	if placeholder(a.ModelID) {
		c.Status, c.Detail, c.Fix = Fail, "model_id is still a placeholder", "set model_id to a model your provider serves"
		return c
	}
	base := a.BaseURL
	if base == "" {
		base = config.DefaultOpenAIURL
	}
	keyEnv := a.APIKeyEnv
	if keyEnv == "" && base == config.DefaultOpenAIURL {
		keyEnv = "OPENAI_API_KEY"
	}
	key := ""
	if keyEnv != "" {
		if key = env.Getenv(keyEnv); key == "" {
			c.Status, c.Detail, c.Fix = Fail, keyEnv+" is not set", "export "+keyEnv+"=<your key>"
			return c
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/models", nil)
	if err != nil {
		c.Status, c.Detail, c.Fix = Fail, "bad base_url: "+err.Error(), "fix base_url"
		return c
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := env.HTTP.Do(req)
	if err != nil {
		c.Status, c.Detail, c.Fix = Fail, "cannot reach "+base+": "+clip.Line(err.Error(), 0),
			"check base_url; for a local server, make sure it is running"
		return c
	}
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		c.Status, c.Detail, c.Fix = Fail, fmt.Sprintf("%s rejected the key (HTTP %d)", base, resp.StatusCode), "check the key in "+keyEnv
	case resp.StatusCode/100 == 2:
		c.Status, c.Detail = OK, base+" reachable; model "+a.ModelID
	default:
		c.Status, c.Detail = Warn, fmt.Sprintf("%s answered HTTP %d to a model listing; some providers don't offer one", base, resp.StatusCode)
		c.Fix = "if runs fail, check base_url and model_id"
	}
	return c
}

// shellBuiltins are fine as a gate's first word even though they are not files.
var shellBuiltins = map[string]bool{"test": true, "[": true, "true": true, "false": true, "cd": true, "echo": true, "!": true}

// checkHook finds an agent's pre_tool_hook. A hook that cannot run blocks
// every tool call, so a missing one fails here instead of an hour into a run.
func checkHook(name string, a config.AgentSpec, env Env) *Check {
	if len(a.PreToolHook) == 0 {
		return nil
	}
	c := Check{Name: "hook " + name, Status: OK, Detail: strings.Join(a.PreToolHook, " ")}
	if _, err := env.LookPath(a.PreToolHook[0]); err != nil {
		c.Status, c.Detail = Fail, fmt.Sprintf("pre_tool_hook %q is missing or not executable", a.PreToolHook[0])
		c.Fix = "create it and chmod +x it; until then every tool call this agent makes is blocked"
	}
	return &c
}

func checkGates(c *config.Config, env Env) []Check {
	if len(c.Gates) == 0 {
		return []Check{{Name: "gates", Status: Warn, Detail: "no gates configured; nothing objective decides whether work passes",
			Fix: `add your build and test commands, e.g. {"name": "test", "run": "go test ./..."}`}}
	}
	var out []Check
	for _, g := range c.Gates {
		ch := Check{Name: "gate " + g.Name, Status: OK, Detail: g.Run}
		if name := gateCommand(g.Run); name != "" && !shellBuiltins[name] {
			if _, err := env.LookPath(name); err != nil {
				ch.Status, ch.Detail, ch.Fix = Warn, fmt.Sprintf("%q is not on PATH here", name), "install it, or the gate will fail every attempt"
			}
		}
		out = append(out, ch)
	}
	return out
}

// gateCommand is the program a gate runs first, past leading VAR=value
// assignments; "" when the first word is shell syntax (a substitution, a
// subshell, a test) that doctor cannot resolve without running it.
func gateCommand(run string) string {
	for _, f := range strings.Fields(run) {
		if i := strings.IndexByte(f, '='); i > 0 && !strings.ContainsAny(f[:i], "$(`'\"") {
			if strings.ContainsAny(f[i+1:], "$(`") {
				return "" // an assignment from a substitution: shell, not a program
			}
			continue
		}
		if strings.ContainsAny(f, "$(`{[") {
			return ""
		}
		return f
	}
	return ""
}

func awsCredentials(ctx context.Context, region, profile string) error {
	var opts []func(*awscfg.LoadOptions) error
	if region != "" {
		opts = append(opts, awscfg.WithRegion(region))
	}
	if profile != "" {
		opts = append(opts, awscfg.WithSharedConfigProfile(profile))
	}
	cfg, err := awscfg.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err = cfg.Credentials.Retrieve(ctx)
	return err
}

// Format renders the checks as an aligned table with fixes underneath.
func Format(cs []Check) string {
	var b strings.Builder
	mark := map[Status]string{OK: "ok  ", Warn: "warn", Fail: "FAIL"}
	for _, c := range cs {
		fmt.Fprintf(&b, "%s  %-34s %s\n", mark[c.Status], c.Name, c.Detail)
		if c.Fix != "" {
			fmt.Fprintf(&b, "      %-34s fix: %s\n", "", c.Fix)
		}
	}
	return b.String()
}

// checkTeam warns when CLI agents are on a team but cannot reach it: they
// talk to the channel with relay team, so relay must be on their PATH.
func checkTeam(cfg *config.Config, used map[string]bool, env Env) *Check {
	if !cfg.Team.Enabled {
		return nil
	}
	var cli []string
	for name, a := range cfg.Agents {
		if used[name] && a.Type == "cli" {
			cli = append(cli, name)
		}
	}
	sort.Strings(cli)
	detail := fmt.Sprintf("on; advisors: %s", strings.Join(cfg.Team.Advisors, ", "))
	if len(cfg.Team.Advisors) == 0 {
		detail = "on; no advisors, so teammates can talk but cannot ask a stronger model"
	}
	if len(cli) > 0 {
		if _, err := env.LookPath("relay"); err != nil {
			return &Check{Name: "team", Status: Warn, Detail: fmt.Sprintf("CLI agents (%s) use relay team from their shell, but relay is not on PATH", strings.Join(cli, ", ")),
				Fix: "go install github.com/chasehammett/relay/cmd/relay@latest, or put the relay binary on PATH"}
		}
	}
	return &Check{Name: "team", Status: OK, Detail: detail}
}

// checkSandbox reports whether commands on agent-written code are confined,
// and whether the sandbox can start here.
func checkSandbox(ctx context.Context, cfg *config.Config, env Env) Check {
	if cfg.Sandbox == nil {
		return Check{Name: "sandbox", Status: Warn, Detail: "off: gates and run_command get a scrubbed environment but can read files such as ~/.ssh",
			Fix: `on Linux, install bubblewrap and add "sandbox": {"kind": "bwrap"} to relay.json`}
	}
	bin, err := env.LookPath("bwrap")
	if err != nil {
		return Check{Name: "sandbox", Status: Fail, Detail: "sandbox.kind is bwrap, but bubblewrap is not installed; every gate would fail",
			Fix: "install bubblewrap (apt install bubblewrap, dnf install bubblewrap)"}
	}
	if env.RunSandbox != nil {
		if err := env.RunSandbox(ctx, bin); err != nil {
			return Check{Name: "sandbox", Status: Fail, Detail: "bubblewrap could not start a sandbox here: " + err.Error(),
				Fix: "allow unprivileged user namespaces (sysctl kernel.unprivileged_userns_clone=1), or remove sandbox"}
		}
	}
	net := "network off"
	if cfg.Sandbox.Network {
		net = "network on"
	}
	return Check{Name: "sandbox", Status: OK, Detail: "bubblewrap, " + net}
}
