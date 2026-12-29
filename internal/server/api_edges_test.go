// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/team"
)

// The API answers bad requests with the right status and changes nothing:
// malformed JSON, unknown names, edits that would leave an invalid config,
// unknown items, actions and roots.
func TestAPIRefusesBadRequests(t *testing.T) {
	ts, f, cfgPath := setup(t, "")
	before, _ := os.ReadFile(cfgPath)
	cases := []struct {
		method, path, body string
		want               int
	}{
		{"PUT", "/api/config/factory", `{not json`, 400},
		{"PUT", "/api/config/factory", `{"stages": []}`, 400},
		{"PUT", "/api/config/agents/x", `{not json`, 400},
		{"PUT", "/api/config/agents/bad%20name", `{"type": "cli", "command": ["true"]}`, 400},
		{"PUT", "/api/config/agents/y", `{"type": "nonsense"}`, 400},
		{"DELETE", "/api/config/agents/nobody", ``, 400},
		{"DELETE", "/api/config/agents/a", ``, 400}, // the roles use it
		{"PUT", "/api/config/roles", `{not json`, 400},
		{"PUT", "/api/config/roles", `{"planner": "ghost", "worker": "a", "verifier": "a"}`, 400},
		{"POST", "/api/setup", `{not json`, 400},
		{"POST", "/api/setup", `{"backend": "nonsense"}`, 400},
		{"POST", "/api/items", `{not json`, 400},
		{"POST", "/api/items", `{"title": "  "}`, 400},
		{"GET", "/api/items/nope", ``, 404},
		{"POST", "/api/items/nope/approve", `{}`, 404},
		{"POST", "/api/line/frobnicate", `{}`, 404},
		{"GET", "/api/items/nope/artifacts/x.md", ``, 404},
		{"GET", "/api/search?q=", ``, 200},
		{"GET", "/api/search?q=x&root=nowhere", ``, 400},
		{"POST", "/api/team", `{not json`, 409},
		{"POST", "/api/workflows", `{"id": "no-such-workflow"}`, 404},
		{"POST", "/api/workflows", `{not json`, 400},
		{"POST", "/api/orchestrator/draft", `{not json`, 400},
		{"POST", "/api/orchestrator/send", `{not json`, 400},
		{"GET", "/api/skill?name=no-such-skill", ``, 404},
	}
	for _, c := range cases {
		if code, body := do(t, ts, "", c.method, c.path, c.body); code != c.want {
			t.Errorf("%s %s %s: %d, want %d (%v)", c.method, c.path, c.body, code, c.want, body)
		}
	}
	if after, _ := os.ReadFile(cfgPath); string(after) != string(before) {
		t.Errorf("a refused edit changed the config:\n%s", after)
	}
	_ = f
}

// Edits that are valid go through: a new agent, header placeholders kept,
// roles, the blueprint, and deleting an unused agent.
func TestAPIConfigEdits(t *testing.T) {
	ts, f, _ := setup(t, "")
	if code, body := do(t, ts, "", "PUT", "/api/config/agents/b", `{"type": "cli", "command": ["true"]}`); code != 200 {
		t.Fatalf("add agent: %d %v", code, body)
	}
	if code, body := do(t, ts, "", "PUT", "/api/config/agents/a", `{"type": "cli", "command": ["true"], "headers": {"X-Key": "(set)"}}`); code != 200 {
		t.Fatalf("edit agent: %d %v", code, body)
	}
	cfg, _ := f.Config()
	if cfg.Agents["a"].Headers["X-Key"] != "secret-value" {
		t.Errorf("the stored header value was lost: %v", cfg.Agents["a"].Headers)
	}
	if code, body := do(t, ts, "", "PUT", "/api/config/roles", `{"planner": "b", "worker": "a", "verifier": "a"}`); code != 200 {
		t.Fatalf("roles: %d %v", code, body)
	}
	if code, body := do(t, ts, "", "PUT", "/api/config/factory", `{"stages": [{"name": "approve", "kind": "human"}]}`); code != 200 {
		t.Fatalf("factory: %d %v", code, body)
	}
	if code, body := do(t, ts, "", "PUT", "/api/config/roles", `{"planner": "a", "worker": "a", "verifier": "a"}`); code != 200 {
		t.Fatalf("roles back: %d %v", code, body)
	}
	if code, body := do(t, ts, "", "DELETE", "/api/config/agents/b", ``); code != 200 {
		t.Fatalf("delete agent: %d %v", code, body)
	}
	if code, body := do(t, ts, "", "GET", "/api/hardware?backend=ollama", ``); code != 200 || body["plan"] == nil {
		t.Errorf("hardware: %d %v", code, body)
	}
	if code, body := do(t, ts, "", "GET", "/api/hardware?backend=nonsense", ``); code != 200 || body["plan_error"] == nil {
		t.Errorf("hardware with a bad backend: %d %v", code, body)
	}
	if code, body := do(t, ts, "", "POST", "/api/setup", `{"backend": "ollama"}`); code != 200 || body["wrote"] == nil {
		t.Errorf("setup: %d %v", code, body)
	}
}

// A config file that went missing or bad under the panel stops edits
// instead of writing over it.
func TestAPIConfigFileProblems(t *testing.T) {
	ts, _, cfgPath := setup(t, "")
	os.WriteFile(cfgPath, []byte("{broken"), 0o644)
	if code, _ := do(t, ts, "", "PUT", "/api/config/roles", `{"planner": "a", "worker": "a", "verifier": "a"}`); code != 400 {
		t.Errorf("edit over a broken file: %d", code)
	}
	os.Remove(cfgPath)
	if code, _ := do(t, ts, "", "PUT", "/api/config/roles", `{"planner": "a", "worker": "a", "verifier": "a"}`); code != 400 {
		t.Errorf("edit of a missing file: %d", code)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(cfgPath), "relay.json")); err == nil {
		t.Error("a failed edit wrote the file")
	}
}

// The rest of the item, team and workflow handlers: an artifact read, the
// four actions and their conflicts, the team feed's cap and an existing CI
// file on the workflows page.
func TestAPIItemTeamAndWorkflowEdges(t *testing.T) {
	on := strings.Replace(cfgJSON, `"x_keep": 1`, `"x_keep": 1, "team": {"enabled": true}`, 1)
	ts, f, _ := setupWith(t, "", on)
	it, _ := f.Add("x", "")
	f.Store.WriteArtifact(it.ID, "plan.md", "the plan")
	resp, err := http.Get(ts.URL + "/api/items/" + it.ID + "/artifacts/plan.md")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "the plan" {
		t.Errorf("artifact: %d %q", resp.StatusCode, b)
	}
	for _, a := range []string{"approve", "reject", "retry"} {
		if code, _ := do(t, ts, "", "POST", "/api/items/"+it.ID+"/"+a, ""); code != 409 && code != 200 {
			t.Errorf("%s: %d", a, code)
		}
	}
	if code, _ := do(t, ts, "", "POST", "/api/items/"+it.ID+"/approve", `{bad`); code != 400 {
		t.Errorf("bad note: %d", code)
	}
	if code, _ := do(t, ts, "", "POST", "/api/items/"+it.ID+"/cancel", `{"note":"done"}`); code != 200 {
		t.Errorf("cancel: %d", code)
	}
	if code, _ := do(t, ts, "", "POST", "/api/items/"+it.ID+"/approve", ``); code != 409 {
		t.Errorf("approve a cancelled item: %d", code)
	}
	if code, _ := do(t, ts, "", "POST", "/api/team", `{bad`); code != 400 {
		t.Errorf("bad team post: %d", code)
	}
	for i := 0; i < 205; i++ {
		f.Board().Post(team.Message{From: "human", Kind: team.KindNote, Text: "n"})
	}
	if _, out := do(t, ts, "", "GET", "/api/team", ""); len(out["messages"].([]any)) != 200 {
		t.Errorf("the feed keeps the last 200, got %d", len(out["messages"].([]any)))
	}
	os.MkdirAll(filepath.Join(f.Repo, ".github", "workflows"), 0o755)
	os.WriteFile(filepath.Join(f.Repo, ".github", "workflows", "ci.yml"), []byte("on: push\n"), 0o644)
	if _, out := do(t, ts, "", "GET", "/api/workflows", ""); out["has_ci"] != true {
		t.Errorf("an existing CI file: %v", out)
	}
	if code, _ := do(t, ts, "", "POST", "/api/workflows/ci", `{bad`); code != 400 {
		t.Errorf("bad CI request: %d", code)
	}
}
