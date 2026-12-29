// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCLI puts a stand-in for a coding CLI on PATH that prints status.
func fakeCLI(t *testing.T, name, status string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncat <<'EOF'\n" + status + "\nEOF\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The panel adds a subscribed Codex or Claude Code login as an agent only
// when the CLI says it is signed in with that subscription, only for a
// local caller, and only once.
func TestCLILogin(t *testing.T) {
	ts, f, _ := setup(t, "")
	fakeCLI(t, "claude", `{"loggedIn": true, "authMethod": "claude.ai"}`)
	fakeCLI(t, "codex", "Logged in using ChatGPT")
	for _, name := range []string{"claude", "codex"} {
		if code, body := do(t, ts, "", http.MethodPost, "/api/setup/cli/"+name, ""); code != http.StatusOK {
			t.Fatalf("%s: %d %v", name, code, body)
		}
	}
	cfg, _ := f.Config()
	if a, ok := cfg.Agents["claude-login"]; !ok || a.Output != "claude-json" || !strings.HasSuffix(a.Command[0], "claude") {
		t.Fatalf("claude-login agent: %+v", a)
	}
	if _, ok := cfg.Agents["codex-login"]; !ok {
		t.Fatal("no codex-login agent")
	}
	if code, body := do(t, ts, "", http.MethodPost, "/api/setup/cli/claude", ""); code == http.StatusOK || !strings.Contains(body["error"].(string), "already configured") {
		t.Errorf("a second claude login: %d %v", code, body)
	}
	if code, _ := do(t, ts, "", http.MethodPost, "/api/setup/cli/gemini", ""); code != http.StatusBadRequest {
		t.Errorf("an unknown CLI: %d", code)
	}
}

func TestCLILoginRefusesWithoutASubscription(t *testing.T) {
	ts, _, _ := setup(t, "")
	fakeCLI(t, "claude", `{"loggedIn": true, "authMethod": "api_key"}`)
	fakeCLI(t, "codex", "Logged in using an API key")
	for _, name := range []string{"claude", "codex"} {
		code, body := do(t, ts, "", http.MethodPost, "/api/setup/cli/"+name, "")
		if code != http.StatusBadRequest || !strings.Contains(body["error"].(string), "sign in") {
			t.Errorf("%s without a subscription: %d %v", name, code, body)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := cliLoginBinary("claude"); err == nil && !fileExists("/opt/homebrew/bin/claude") && !fileExists("/usr/local/bin/claude") {
		t.Error("found a claude binary on an empty PATH")
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// A caller that is not on this machine cannot add a login.
func TestCLILoginIsLocalOnly(t *testing.T) {
	ts, _, _ := setup(t, "tok")
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/setup/cli/claude", nil)
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Content-Type", "application/json")
	req.Host = "relay.example.com"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a remote caller got %d", resp.StatusCode)
	}
}
