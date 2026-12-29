// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/factory"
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

// The console's edges: bad requests, an agent that fails, stopping a
// session, missing sessions and items, the session cap, and diffs too big
// to send whole.
func TestConsoleEdges(t *testing.T) {
	ts, f, _ := setupWith(t, "", strings.Replace(cfgJSON, `"writer":`, `"slow": {"type": "cli", "command": ["sh", "-c", "sleep 30", "{prompt}"]},
             "broken": {"type": "cli", "command": ["sh", "-c", "exit 3", "{prompt}"]},
             "nokey": {"type": "openai", "base_url": "http://127.0.0.1:1/v1", "model_id": "m", "api_key_env": "RELAY_TEST_NO_SUCH_KEY"},
             "writer":`, 1))
	for _, body := range []string{`{not json`, `{"agent":"writer","task":""}`, `{"agent":"nokey","task":"x"}`} {
		if code, _ := do(t, ts, "", "POST", "/api/console", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	_, out := do(t, ts, "", "POST", "/api/console", `{"agent":"broken","task":"fail","check":"gates","shell":true}`)
	id := out["id"].(string)
	var got map[string]any
	waitFor(t, func() bool { _, got = do(t, ts, "", "GET", "/api/console/"+id, ""); return got["status"] != "running" })
	if got["status"] != "failed" {
		t.Errorf("a failing agent: %v", got["status"])
	}
	_, out = do(t, ts, "", "POST", "/api/console", `{"agent":"slow","task":"wait"}`)
	slow := out["id"].(string)
	if code, _ := do(t, ts, "", "POST", "/api/console/"+slow+"/stop", ""); code != http.StatusOK {
		t.Errorf("stop: %d", code)
	}
	waitFor(t, func() bool {
		_, got = do(t, ts, "", "GET", "/api/console/"+slow, "")
		return got["status"] != "running"
	})
	if got["status"] != "stopped" {
		t.Errorf("a stopped session: %v %v", got["status"], got["error"])
	}
	for _, path := range []string{"/api/console/nope", "/api/items/nope/diff", "/api/items/nope/activity"} {
		if code, _ := do(t, ts, "", "GET", path, ""); code != http.StatusNotFound {
			t.Errorf("GET %s: %d", path, code)
		}
	}
	if code, _ := do(t, ts, "", "POST", "/api/console/nope/stop", ""); code != http.StatusNotFound {
		t.Errorf("stopping a missing session: %d", code)
	}
	it, _ := f.Add("an item", "")
	if code, body := do(t, ts, "", "GET", "/api/items/"+it.ID+"/diff", ""); code != http.StatusOK || body["diff"] != "" {
		t.Errorf("diff of an item with no branch: %d %v", code, body)
	}
	if code, _ := do(t, ts, "", "GET", "/api/items/"+it.ID+"/activity", ""); code != http.StatusOK {
		t.Errorf("activity: %d", code)
	}
	if got := capText(strings.Repeat("x", 10), 4); got != "xxxx\n[... diff truncated]\n" {
		t.Errorf("capText: %q", got)
	}
	c := &consoles{all: map[string]*ConsoleSession{"a": {Status: "done"}, "b": {Status: "running"}, "c": {Status: "failed"}}, keep: 1}
	c.trimLocked()
	if _, ok := c.all["b"]; !ok || len(c.all) != 1 {
		t.Errorf("trim kept %v; a running session must stay", c.all)
	}
}

// The explorer's graphs and lists with a populated line: split and ordered
// items, an item with a branch that changed files, lessons, the vault's
// notes with a link that resolves and one that does not, binary files.
func TestExplorerWithAPopulatedLine(t *testing.T) {
	ts, f, _ := setup(t, "")
	parent, _ := f.Add("an epic", "")
	child, _ := f.Add("a story", "")
	later, _ := f.Add("after the story", "")
	git(t, f.Repo, "checkout", "-q", "-b", "relay/item-x")
	os.WriteFile(filepath.Join(f.Repo, "changed.txt"), []byte("x\n"), 0o644)
	git(t, f.Repo, "add", "changed.txt")
	git(t, f.Repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "-m", "change")
	git(t, f.Repo, "checkout", "-q", "main")
	base := strings.TrimSpace(gitOut(t, f.Repo, "rev-parse", "main"))
	f.Store.Update(parent.ID, func(it *factory.Item) error {
		it.Children = []string{child.ID}
		it.Branch = "relay/item-x"
		it.Base = base
		return nil
	})
	f.Store.Update(later.ID, func(it *factory.Item) error { it.After = []string{child.ID}; return nil })
	f.Store.AddLesson(factory.Lesson{From: "ship", To: "approve", Item: child.ID, Points: []string{"say why"}})
	f.Store.AddLesson(factory.Lesson{From: "ship", To: "approve", Item: later.ID, Points: []string{"add a test"}})

	_, g := do(t, ts, "", "GET", "/api/graph", "")
	edges := fmt.Sprint(g["edges"])
	for _, want := range []string{"split", "after", "changed"} {
		if !strings.Contains(edges, want) {
			t.Errorf("line graph lacks a %s edge: %s", want, edges)
		}
	}
	if code, _ := do(t, ts, "", "GET", "/api/graph?kind=frob", ""); code != http.StatusBadRequest {
		t.Errorf("unknown graph kind: %d", code)
	}
	if err := f.WriteVault(); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(f.VaultDir(), "ghost.md"), []byte("---\nstatus: draft\ntags: [x]\n---\n# Ghost\n\n[[missing-note]] [[AGENTS]] ![[pic.png]]\n"), 0o644)
	os.WriteFile(filepath.Join(f.VaultDir(), "pic.png"), []byte{0x89, 'P', 'N', 'G', 0, 0, 0}, 0o644)
	_, ng := do(t, ts, "", "GET", "/api/graph?kind=notes", "")
	if !strings.Contains(fmt.Sprint(ng["nodes"]), "missing-note") {
		t.Errorf("notes graph lacks the unresolved link: %v", ng["nodes"])
	}
	if code, _ := do(t, ts, "", "GET", "/api/graph?kind=notes&root=nowhere", ""); code != http.StatusBadRequest {
		t.Errorf("notes graph of an unknown root: %d", code)
	}
	if code, body := do(t, ts, "", "GET", "/api/file?root=vault&path=pic.png", ""); code != http.StatusOK || body["binary"] != true {
		t.Errorf("a binary vault file: %d %v", code, body)
	}
	if code, _ := do(t, ts, "", "GET", "/api/file?root=vault&path=../relay.json", ""); code != http.StatusNotFound {
		t.Errorf("a path out of the vault: %d", code)
	}
	if code, _ := do(t, ts, "", "GET", "/api/tree?root=nowhere", ""); code != http.StatusBadRequest {
		t.Errorf("tree of an unknown root: %d", code)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/api/lessons", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if i, j := strings.Index(string(b), "add a test"), strings.Index(string(b), "say why"); i < 0 || j < 0 || i > j {
		t.Errorf("lessons should be newest first: %s", b)
	}
	if isBinary([]byte("ok \xe2\x82")) {
		t.Error("a multibyte rune cut at the end is not binary")
	}
	if !isBinary([]byte("ok\xff\xfe\xfd\xfc\xfb\xfa")) {
		t.Error("invalid bytes are binary")
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}
