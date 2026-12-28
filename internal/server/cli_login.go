// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/config"
)

func cliLoginProfile(name string) (config.AgentSpec, []string, error) {
	spec := config.AgentSpec{Type: "cli", Stdin: true, TimeoutMinutes: 2, MaxConcurrency: 1}
	switch name {
	case "codex":
		spec.Command = []string{"codex", "-a", "never", "exec", "--sandbox", "workspace-write", "--ephemeral",
			"--ignore-user-config", "-c", `forced_login_method="chatgpt"`, "-c", `model_reasoning_effort="low"`, "-m", "gpt-6-luna", "-"}
		spec.Env = []string{"OPENAI_API_KEY="}
		return spec, []string{"login", "status"}, nil
	case "claude":
		spec.Command = []string{"claude", "-p", "--permission-mode", "acceptEdits", "--output-format", "json", "--max-turns", "4"}
		spec.Env = []string{"ANTHROPIC_API_KEY=", "ANTHROPIC_AUTH_TOKEN=", "CLAUDE_CODE_USE_BEDROCK=0",
			"CLAUDE_CODE_USE_VERTEX=0", "CLAUDE_CODE_USE_FOUNDRY=0"}
		spec.Output = "claude-json"
		return spec, []string{"auth", "status", "--json"}, nil
	default:
		return spec, nil, errors.New("choose Codex or Claude Code")
	}
}

func cliLoginBinary(name string) (string, error) {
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
	return "", fmt.Errorf("install the %s CLI where the Relay app can find it", name)
}

func subscribedCLI(ctx context.Context, name string, args []string, spec config.AgentSpec) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, spec.Command[0], args...)
	cmd.Env = append(os.Environ(), spec.Env...)
	out, err := cmd.CombinedOutput()
	if name == "codex" {
		if err == nil && strings.Contains(string(out), "Logged in using ChatGPT") {
			return nil
		}
		return errors.New("sign in with ChatGPT by running codex login in Terminal, then retry")
	}
	var status struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
	}
	if err != nil || json.Unmarshal(out, &status) != nil || !status.LoggedIn || status.AuthMethod != "claude.ai" {
		return errors.New("sign in with your Claude account by running claude auth login in Terminal, then retry")
	}
	return nil
}

func (s *Server) addCLILogin(w http.ResponseWriter, r *http.Request) {
	if !localPanelCaller(r) {
		fail(w, http.StatusForbidden, errors.New("open the local Relay panel to use a CLI login"))
		return
	}
	name := r.PathValue("name")
	spec, args, err := cliLoginProfile(name)
	if err == nil {
		spec.Command[0], err = cliLoginBinary(name)
	}
	if err == nil {
		err = subscribedCLI(r.Context(), name, args, spec)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.respondConfig(w, func(raw map[string]json.RawMessage) error {
		agents := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw["agents"], &agents); err != nil {
			return err
		}
		id := name + "-login"
		if _, exists := agents[id]; exists {
			return fmt.Errorf("%s is already configured", id)
		}
		body, err := json.Marshal(spec)
		if err != nil {
			return err
		}
		agents[id] = body
		raw["agents"], err = json.Marshal(agents)
		return err
	})
}
