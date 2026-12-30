// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package subscription

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// fakeCodex puts a stand-in codex on PATH: login status prints status, and
// debug models prints a two-model catalog.
func fakeCodex(t *testing.T, status string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"login status") echo "` + status + `" ;;
"debug models") echo '{"models":[{"slug":"gpt-6.2-sol","visibility":"list"},{"slug":"gpt-6-luna","visibility":"list"},{"slug":"secret","visibility":"hide"}]}' ;;
*) echo "$@" ;;
esac
`
	os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCodexAgent(t *testing.T) {
	ctx := context.Background()
	fakeCodex(t, "Logged in using ChatGPT")
	spec, err := Agent(ctx, "codex", "")
	if err != nil {
		t.Fatal(err)
	}
	cmd := strings.Join(spec.Command, " ")
	if !strings.Contains(cmd, "-m gpt-6.2-sol -") || spec.TimeoutMinutes != 30 || spec.MaxConcurrency != 1 || spec.Env[0] != "OPENAI_API_KEY=" || !filepath.IsAbs(spec.Command[0]) {
		t.Errorf("spec: %+v", spec)
	}
	ro := withReadOnly(t, spec)
	if !strings.Contains(ro, "--sandbox read-only") || strings.Contains(ro, "workspace-write") {
		t.Errorf("a read-only call: %s", ro)
	}
	if _, err := Agent(ctx, "codex", "gpt-6-luna"); err != nil {
		t.Errorf("a listed model: %v", err)
	}
	if _, err := Agent(ctx, "codex", "secret"); err == nil || !strings.Contains(err.Error(), "offers gpt-6.2-sol, gpt-6-luna") {
		t.Errorf("a hidden model: %v", err)
	}
	if _, err := Agent(ctx, "gemini", ""); err == nil {
		t.Error("an unknown CLI")
	}
	fakeCodex(t, "Logged in using an API key")
	if _, err := Agent(ctx, "codex", ""); err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Errorf("an API key login: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := Agent(ctx, "codex", ""); err == nil && !exists("/usr/local/bin/codex") && !exists("/opt/homebrew/bin/codex") {
		t.Error("found codex on an empty PATH")
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestClaudeProfile(t *testing.T) {
	spec, args, err := Profile("claude", "claude-sonnet-5-6")
	if err != nil || spec.Output != "claude-json" || !strings.HasSuffix(strings.Join(spec.Command, " "), "--model claude-sonnet-5-6") || args[0] != "auth" {
		t.Errorf("claude: %+v %v %v", spec, args, err)
	}
}

// The agent is added under <cli>-login with the roles asked for, every
// other field kept; a new config gets it in every role; a clash needs
// -replace; nothing invalid is written.
func TestAddToConfig(t *testing.T) {
	spec, _, _ := Profile("codex", "")
	dir := t.TempDir()
	fresh := filepath.Join(dir, "new.json")
	if id, assigned, err := AddToConfig(fresh, "codex", spec, nil, false); err != nil || id != "codex-login" || len(assigned) != 3 {
		t.Fatalf("new config: %v", err)
	}
	c, err := config.Load(fresh)
	if err != nil || c.Roles.Planner != "codex-login" || c.Roles.Worker != "codex-login" || c.Roles.Verifier != "codex-login" {
		t.Fatalf("new config roles: %v %+v", err, c)
	}
	existing := filepath.Join(dir, "relay.json")
	os.WriteFile(existing, []byte(`{"agents":{"gemma":{"type":"cli","command":["true"]}},"roles":{"planner":"gemma","worker":"gemma","verifier":"gemma"},"budget_usd":2,"x_note":"kept"}`), 0o644)
	if _, _, err := AddToConfig(existing, "codex", spec, []string{"worker"}, false); err != nil {
		t.Fatal(err)
	}
	c, _ = config.Load(existing)
	if c.Roles.Worker != "codex-login" || c.Roles.Planner != "gemma" || c.BudgetUSD != 2 {
		t.Errorf("worker only: %+v", c.Roles)
	}
	var raw map[string]json.RawMessage
	b, _ := os.ReadFile(existing)
	json.Unmarshal(b, &raw)
	if string(raw["x_note"]) != `"kept"` {
		t.Errorf("an unknown field was dropped: %s", b)
	}
	if _, _, err := AddToConfig(existing, "codex", spec, nil, false); err == nil || !strings.Contains(err.Error(), "-replace") {
		t.Errorf("a clash: %v", err)
	}
	if _, _, err := AddToConfig(existing, "codex", spec, nil, true); err != nil {
		t.Errorf("replace: %v", err)
	}
	before, _ := os.ReadFile(existing)
	if _, _, err := AddToConfig(existing, "codex", spec, []string{"juggler"}, true); err == nil {
		t.Error("a role relay does not have was written")
	}
	if after, _ := os.ReadFile(existing); string(after) != string(before) {
		t.Error("a refused edit changed the file")
	}
	os.WriteFile(existing, []byte("{broken"), 0o644)
	if _, _, err := AddToConfig(existing, "codex", spec, nil, false); err == nil {
		t.Error("a broken config was edited")
	}
}

func TestInstallCodexSkill(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	path, err := InstallCodexSkill()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(b), "---\nname: relay\ndescription: ") || !strings.HasSuffix(filepath.Dir(path), filepath.Join("skills", "relay")) {
		t.Errorf("skill at %s: %.80s", path, b)
	}
}

// withReadOnly is the command line a read-only call runs.
func withReadOnly(t *testing.T, spec config.AgentSpec) string {
	t.Helper()
	a, err := config.Build(context.Background(), "x", spec)
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Run(context.Background(), agent.Request{ReadOnly: true, Dir: t.TempDir(), Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	return res.Output
}
