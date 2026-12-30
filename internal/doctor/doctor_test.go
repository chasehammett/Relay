// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
)

func repo(t *testing.T, identity bool) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("-c", "user.name=x", "-c", "user.email=x@y", "commit", "-q", "--allow-empty", "-m", "init")
	if identity {
		run("config", "user.name", "Dev")
		run("config", "user.email", "dev@example.com")
	}
	return dir
}

// fakeEnv: only "claude" and "go" are installed; AWS has no credentials.
func fakeEnv(env map[string]string, srv *httptest.Server) Env {
	e := Env{
		LookPath: func(f string) (string, error) {
			if f == "claude" || f == "go" {
				return "/usr/bin/" + f, nil
			}
			return "", errors.New("not found")
		},
		Getenv:   func(k string) string { return env[k] },
		AWSCreds: func(context.Context, string, string) error { return errors.New("no credentials") },
		GitConfig: func(ctx context.Context, dir, key string) string {
			out, _ := exec.CommandContext(ctx, "git", "-C", dir, "config", "--get", key).Output()
			return strings.TrimSpace(string(out))
		},
	}
	if srv != nil {
		e.HTTP = srv.Client()
	}
	return e
}

func find(t *testing.T, cs []Check, name string) Check {
	t.Helper()
	for _, c := range cs {
		if strings.HasPrefix(c.Name, name) {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, cs)
	return Check{}
}

func TestDoctorFindsEachProblem(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	cfg := &config.Config{
		Agents: map[string]config.AgentSpec{
			"claude": {Type: "cli", Command: []string{"claude", "-p", "{prompt}"}},
			"codex":  {Type: "cli", Command: []string{"codex", "exec"}},
			"ergo":   {Type: "bedrock", ModelID: "PASTE_ERGO_MODEL"},
			"nova":   {Type: "bedrock", ModelID: "amazon.nova-pro"},
			"bare":   {Type: "bedrock", ModelID: "amazon.ergo-1.0"},
			"gpt":    {Type: "openai", ModelID: "m", BaseURL: srv.URL, APIKeyEnv: "GOOD_KEY"},
			"badkey": {Type: "openai", ModelID: "m", BaseURL: srv.URL, APIKeyEnv: "BAD_KEY"},
			"nokey":  {Type: "openai", ModelID: "m"},
			"unused": {Type: "cli", Command: []string{"claude"}},
		},
		Roles:   config.Roles{Planner: "claude", Worker: "codex", Escalation: "ergo", Verifier: "nova"},
		Routing: config.Routing{Pool: []string{"codex", "gpt", "badkey", "nokey", "bare"}},
		Gates:   []config.Gate{{Name: "test", Run: "go test ./..."}, {Name: "lint", Run: "golangci-lint run"}, {Name: "check", Run: "test -f x"}},
	}
	cs := Run(context.Background(), cfg, repo(t, true), fakeEnv(map[string]string{"GOOD_KEY": "good", "BAD_KEY": "bad"}, srv))
	if c := find(t, cs, "agent bare"); !strings.Contains(c.Fix, "global.amazon.ergo-1.0") {
		t.Errorf("a bare Ergo model ID should point at the inference profile: %+v", c)
	}

	for name, want := range map[string]Status{
		"repository": OK, "working tree": OK, "git identity": OK,
		"agent claude": OK, "agent codex": Fail, "agent ergo": Fail, "agent nova": Fail,
		"agent gpt": OK, "agent badkey": Fail, "agent nokey": Fail, "agent unused": Warn, "agent bare": Fail,
		"gate test": OK, "gate lint": Warn, "gate check": OK, "budget": Warn,
	} {
		if got := find(t, cs, name); got.Status != want {
			t.Errorf("%s: %s (%s), want %s", name, got.Status, got.Detail, want)
		}
	}
	if c := find(t, cs, "agent nokey"); !strings.Contains(c.Detail, "OPENAI_API_KEY") {
		t.Errorf("hosted OpenAI should ask for OPENAI_API_KEY: %s", c.Detail)
	}
	if c := find(t, cs, "agent badkey"); !strings.Contains(c.Detail, "401") {
		t.Errorf("rejected key not explained: %s", c.Detail)
	}
	for _, c := range cs {
		if c.Status != OK && c.Fix == "" {
			t.Errorf("%s has no fix", c.Name)
		}
	}
	if !Failed(cs) || !strings.Contains(Format(cs), "FAIL  agent codex") {
		t.Error("formatting or failure flag wrong")
	}
}

func TestDoctorRepoProblems(t *testing.T) {
	// Ignore the machine's global git identity so "missing identity" is real.
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	cfg := &config.Config{Agents: map[string]config.AgentSpec{"a": {Type: "cli", Command: []string{"claude"}}},
		Roles: config.Roles{Planner: "a", Worker: "a", Verifier: "a"}, Gates: []config.Gate{{Name: "t", Run: "true"}}}
	cs := Run(context.Background(), cfg, repo(t, false), fakeEnv(nil, nil))
	if c := find(t, cs, "git identity"); c.Status != Fail || !strings.Contains(c.Fix, "git config") {
		t.Errorf("missing identity: %+v", c)
	}
	cs = Run(context.Background(), cfg, t.TempDir(), fakeEnv(nil, nil))
	if c := find(t, cs, "repository"); c.Status != Fail {
		t.Errorf("non-repo: %+v", c)
	}
	cfg.Gates = nil
	cs = Run(context.Background(), cfg, repo(t, true), fakeEnv(nil, nil))
	if c := find(t, cs, "gates"); c.Status != Warn {
		t.Errorf("no gates: %+v", c)
	}
	if Failed(cs) {
		t.Errorf("a clean setup should not fail: %s", Format(cs))
	}
}

// Agents that only work factory stations are checked like role agents, a
// missing tool hook fails, and an Anthropic-only config still gets the
// budget warning.
func TestDoctorChecksStationAgentsHooksAndAnthropicBudget(t *testing.T) {
	cfg := &config.Config{
		Agents: map[string]config.AgentSpec{
			"claude":   {Type: "cli", Command: []string{"claude", "{prompt}"}},
			"reviewer": {Type: "cli", Command: []string{"codex", "{prompt}"}},
			"api":      {Type: "anthropic", ModelID: "m", PreToolHook: []string{"/nowhere/guard.sh"}},
		},
		Roles:   config.Roles{Planner: "claude", Worker: "api", Verifier: "claude"},
		Factory: &config.Factory{Stages: []config.Stage{{Name: "review", Kind: config.StageAgent, Agent: "reviewer"}}},
	}
	cs := Run(context.Background(), cfg, repo(t, true), fakeEnv(map[string]string{"ANTHROPIC_API_KEY": "k"}, nil))
	if c := find(t, cs, "agent reviewer"); c.Status != Fail || !strings.Contains(c.Detail, "codex") {
		t.Errorf("a station's agent should be checked, got %+v", c)
	}
	if c := find(t, cs, "hook api"); c.Status != Fail || !strings.Contains(c.Fix, "chmod +x") {
		t.Errorf("hook: %+v", c)
	}
	if c := find(t, cs, "budget"); c.Status != Warn {
		t.Errorf("budget: %+v", c)
	}
}

// An Anthropic agent's key is checked, and a paid API agent without prices
// is flagged because budget_usd cannot meter it; a local server is not.
func TestDoctorChecksAnthropicKeysAndPrices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"data":[{"id":"m"},{"id":"qwen"}]}`)) }))
	defer srv.Close()
	cfg := &config.Config{
		Agents: map[string]config.AgentSpec{
			"claude": {Type: "anthropic", ModelID: "claude-sonnet-5-5"},
			"groq":   {Type: "openai", ModelID: "m", BaseURL: srv.URL + "/v1", APIKeyEnv: "GROQ_API_KEY", PriceInPerMTok: 0.3, PriceOutPerMTok: 0.6},
			"local":  {Type: "openai", ModelID: "qwen", BaseURL: srv.URL + "/v1"},
		},
		Roles: config.Roles{Planner: "claude", Worker: "local", Verifier: "claude", Escalation: "groq"},
	}
	cs := Run(context.Background(), cfg, repo(t, true), fakeEnv(map[string]string{"GROQ_API_KEY": "g"}, srv))
	if c := find(t, cs, "agent claude"); c.Status != Fail || !strings.Contains(c.Detail, "ANTHROPIC_API_KEY") {
		t.Errorf("anthropic key: %+v", c)
	}
	if c := find(t, cs, "price claude"); c.Status != Warn {
		t.Errorf("unpriced anthropic agent: %+v", c)
	}
	for _, c := range cs {
		if c.Name == "price groq" || c.Name == "price local" {
			t.Errorf("should not warn: %+v", c)
		}
	}
}

func TestDoctorChecksTheTeam(t *testing.T) {
	cfg := &config.Config{
		Agents: map[string]config.AgentSpec{
			"claude": {Type: "cli", Command: []string{"claude", "-p", "{prompt}"}},
			"opus":   {Type: "cli", Command: []string{"claude", "-p", "{prompt}"}},
		},
		Roles: config.Roles{Planner: "claude", Worker: "claude", Verifier: "claude"},
		Team:  config.Team{Enabled: true, Advisors: []string{"opus"}},
	}
	env := fakeEnv(nil, nil)
	env.LookPath = func(f string) (string, error) {
		if f == "relay" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + f, nil
	}
	cs := Run(context.Background(), cfg, repo(t, true), env)
	if c := find(t, cs, "team"); c.Status != Warn || !strings.Contains(c.Detail, "relay is not on PATH") {
		t.Errorf("team without relay on PATH: %+v", c)
	}
	for _, c := range cs {
		if c.Name == "agent opus" && strings.Contains(c.Detail, "not used") {
			t.Errorf("an advisor is used: %+v", c)
		}
	}
	env.LookPath = func(f string) (string, error) { return "/usr/bin/" + f, nil }
	if c := find(t, Run(context.Background(), cfg, repo(t, true), env), "team"); c.Status != OK || !strings.Contains(c.Detail, "advisors: opus") {
		t.Errorf("team ok: %+v", c)
	}
}

func TestDoctorChecksTheSandbox(t *testing.T) {
	cfg := &config.Config{Agents: map[string]config.AgentSpec{"c": {Type: "cli", Command: []string{"claude"}}},
		Roles: config.Roles{Planner: "c", Worker: "c", Verifier: "c"}}
	env := fakeEnv(nil, nil)
	if c := find(t, Run(context.Background(), cfg, repo(t, true), env), "sandbox"); c.Status != Warn || !strings.Contains(c.Detail, "off") {
		t.Errorf("no sandbox: %+v", c)
	}
	cfg.Sandbox = &config.SandboxSpec{Kind: "bwrap"}
	if c := find(t, Run(context.Background(), cfg, repo(t, true), env), "sandbox"); c.Status != Fail || !strings.Contains(c.Detail, "not installed") {
		t.Errorf("bwrap missing: %+v", c)
	}
	env.LookPath = func(f string) (string, error) { return "/usr/bin/" + f, nil }
	env.RunSandbox = func(context.Context, string) error { return errors.New("no user namespaces") }
	if c := find(t, Run(context.Background(), cfg, repo(t, true), env), "sandbox"); c.Status != Fail || !strings.Contains(c.Detail, "no user namespaces") {
		t.Errorf("bwrap cannot start: %+v", c)
	}
	env.RunSandbox = func(context.Context, string) error { return nil }
	if c := find(t, Run(context.Background(), cfg, repo(t, true), env), "sandbox"); c.Status != OK || !strings.Contains(c.Detail, "network off") {
		t.Errorf("working sandbox: %+v", c)
	}
}

func TestGateCommand(t *testing.T) {
	for run, want := range map[string]string{
		"go test ./...":                        "go",
		"CI=1 NODE_ENV=test npx vitest run":    "npx",
		`files=$(git diff --name-only); npx x`: "",
		"( cd web && npm test )":               "",
		"[ -f go.mod ] && go test ./...":       "",
		"   ":                                  "",
	} {
		if got := gateCommand(run); got != want {
			t.Errorf("%q: %q, want %q", run, got, want)
		}
	}
}
