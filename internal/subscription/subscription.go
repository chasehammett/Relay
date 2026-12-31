// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package subscription sets up coding CLIs signed in with a monthly plan
// (Codex with ChatGPT, Claude Code with a Claude account) as relay agents,
// so their work is paid by the plan instead of per token.
package subscription

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/fileio"
)

// DefaultCodexModel is Codex's "go-to model for coding". The cheapest one
// (gpt-6-luna) misses too much on real tasks; the newest top model spends a
// Plus plan's five-hour window fastest.
const DefaultCodexModel = "gpt-6.2-sol"

// Names are the CLIs this package knows.
var Names = []string{"codex", "claude"}

// Profile is the agent for a signed-in CLI. model is optional: for Codex it
// defaults to DefaultCodexModel, for Claude Code to the account's default.
// It also returns the arguments that ask the CLI whether it is signed in.
//
// Every profile clears the API key variables, so the CLI cannot quietly
// bill an API key instead of the plan, and runs one call at a time, since a
// plan's limits are per account.
func Profile(name, model string) (config.AgentSpec, []string, error) {
	spec := config.AgentSpec{Type: "cli", Stdin: true, TimeoutMinutes: 30, MaxConcurrency: 1}
	switch name {
	case "codex":
		if model == "" {
			model = DefaultCodexModel
		}
		spec.Command = []string{"codex", "-a", "never", "exec", "--sandbox", "workspace-write", "--ephemeral",
			"--skip-git-repo-check", "--ignore-user-config", "-c", `forced_login_method="chatgpt"`, "-m", model, "-"}
		spec.Env = []string{"OPENAI_API_KEY="}
		spec.ReadOnlyArgs = []string{"--sandbox", "read-only"} // planners, verifiers, surveys
		return spec, []string{"login", "status"}, nil
	case "claude":
		spec.Command = []string{"claude", "-p", "--permission-mode", "acceptEdits", "--output-format", "json"}
		if model != "" {
			spec.Command = append(spec.Command, "--model", model)
		}
		spec.Env = []string{"ANTHROPIC_API_KEY=", "ANTHROPIC_AUTH_TOKEN=", "CLAUDE_CODE_USE_BEDROCK=0",
			"CLAUDE_CODE_USE_VERTEX=0", "CLAUDE_CODE_USE_FOUNDRY=0"}
		spec.Output = "claude-json"
		spec.ReadOnlyArgs = []string{"--permission-mode", "plan"}
		return spec, []string{"auth", "status", "--json"}, nil
	}
	return spec, nil, fmt.Errorf("%q: choose codex or claude", name)
}

// Binary finds the CLI: on PATH, or where its installers put it.
func Binary(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
		return path, nil
	}
	candidates := []string{filepath.Join("/opt/homebrew/bin", name), filepath.Join("/usr/local/bin", name)}
	if name == "codex" {
		candidates = append(candidates, "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex")
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path, nil
		}
	}
	return "", fmt.Errorf("install the %s CLI first (for Codex: npm install -g @openai/codex)", name)
}

// SignedIn reports whether the CLI at bin is signed in with a plan, not an
// API key.
func SignedIn(ctx context.Context, name, bin string, statusArgs, env []string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, statusArgs...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if name == "codex" {
		if err == nil && strings.Contains(string(out), "Logged in using ChatGPT") {
			return nil
		}
		return errors.New("sign in with ChatGPT by running codex login in a terminal, then retry")
	}
	var status struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
	}
	if err != nil || json.Unmarshal(out, &status) != nil || !status.LoggedIn || status.AuthMethod != "claude.ai" {
		return errors.New("sign in with your Claude account by running claude auth login in a terminal, then retry")
	}
	return nil
}

// CodexModels lists the models Codex offers, from its own catalog. Empty
// when it cannot tell (an older Codex), so callers skip the check.
func CodexModels(ctx context.Context, bin string) []string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "debug", "models").Output()
	if err != nil {
		return nil
	}
	var cat struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if json.Unmarshal(out, &cat) != nil {
		return nil
	}
	var slugs []string
	for _, m := range cat.Models {
		if m.Visibility == "list" {
			slugs = append(slugs, m.Slug)
		}
	}
	return slugs
}

// Agent checks the CLI and returns its agent, ready for a config: found,
// signed in with a plan, and asked for a model the CLI offers.
func Agent(ctx context.Context, name, model string) (config.AgentSpec, error) {
	spec, status, err := Profile(name, model)
	if err != nil {
		return spec, err
	}
	bin, err := Binary(name)
	if err != nil {
		return spec, err
	}
	spec.Command[0] = bin
	if err := SignedIn(ctx, name, bin, status, spec.Env); err != nil {
		return spec, err
	}
	if name == "codex" {
		m := spec.Command[len(spec.Command)-2]
		if slugs := CodexModels(ctx, bin); len(slugs) > 0 && !contains(slugs, m) {
			return spec, fmt.Errorf("codex has no model %q; it offers %s", m, strings.Join(slugs, ", "))
		}
	}
	return spec, nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// Roles relay's pipeline fills; "all" in AddToConfig means these.
var Roles = []string{"planner", "worker", "verifier"}

// AddToConfig adds the agent as <name>-login to the config at path and
// points the given roles at it. A missing config gets one with just this
// agent, in every role (and any other asked for). The result must still be
// a valid config, or nothing is written; every other field is kept as it was.
func AddToConfig(path, name string, spec config.AgentSpec, roles []string, replace bool) (id string, assigned []string, err error) {
	id = name + "-login"
	assigned, err = AddAgent(path, id, spec, roles, replace)
	return id, assigned, err
}

// AddAgent adds the agent under exactly id and points the given roles at
// it, with AddToConfig's rules for a missing config and validation.
func AddAgent(path, id string, spec config.AgentSpec, roles []string, replace bool) (assigned []string, err error) {
	raw, isNew, err := readRaw(path)
	if err != nil {
		return nil, err
	}
	if isNew {
		roles = append(append([]string(nil), Roles...), roles...) // the only agent fills every role
	}
	for _, r := range roles {
		if r != "escalation" && !contains(Roles, r) {
			return nil, fmt.Errorf("no role %q; the roles are planner, worker, escalation and verifier", r)
		}
	}
	if err := setKey(raw, "agents", id, spec, replace, path); err != nil {
		return nil, err
	}
	for _, r := range roles {
		if err := setKey(raw, "roles", r, id, true, path); err != nil {
			return nil, err
		}
		if !contains(assigned, r) {
			assigned = append(assigned, r)
		}
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return nil, err
	}
	if _, err := config.Parse(out, filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("the config would not be valid: %w", err)
	}
	return assigned, fileio.WriteAtomic(path, append(out, '\n'), 0o644)
}

// readRaw reads a config as raw fields, keeping the ones relay does not
// know; isNew when there is no file yet.
func readRaw(path string) (raw map[string]json.RawMessage, isNew bool, err error) {
	raw = map[string]json.RawMessage{}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return raw, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	return raw, false, nil
}

// setKey sets raw[field][key] to v, refusing to overwrite unless replace.
func setKey(raw map[string]json.RawMessage, field, key string, v any, replace bool, path string) error {
	m := map[string]json.RawMessage{}
	if f := raw[field]; f != nil {
		if err := json.Unmarshal(f, &m); err != nil {
			return fmt.Errorf("%s: %s: %w", path, field, err)
		}
	}
	if _, ok := m[key]; ok && !replace {
		return fmt.Errorf("%s already has %s %s; add -replace to overwrite it", path, strings.TrimSuffix(field, "s"), key)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m[key] = b
	raw[field], err = json.Marshal(m)
	return err
}
