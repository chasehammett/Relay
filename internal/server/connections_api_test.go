// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectionsAPI(t *testing.T) {
	t.Setenv("RELAY_KEYS_FILE", filepath.Join(t.TempDir(), "keys.json"))
	t.Setenv("XAI_API_KEY", "")
	ts, _, cfgPath := setup(t, "tok")

	code, out := do(t, ts, "tok", "GET", "/api/connections", "")
	list, _ := out["connections"].([]any)
	if code != 200 || len(list) < 8 || list[0].(map[string]any)["id"] != "codex" {
		t.Fatalf("connections: %d %v", code, out)
	}
	for _, c := range list {
		if m := c.(map[string]any); m["id"] == "xai" && (m["connected"] != false || m["key_url"] == "") {
			t.Errorf("xai: %v", m)
		}
	}
	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/api/connections/xai/key", `{"key":""}`, 400},
		{"POST", "/api/connections/nope/key", `{"key":"x"}`, 404},
		{"POST", "/api/connections/xai/signin", "{}", 400},
		{"GET", "/api/connections/xai/models", "", 400},
		{"POST", "/api/connections/xai/use", `{"model":""}`, 400},
		{"DELETE", "/api/connections/codex/key", "", 400},
	} {
		if code, out := do(t, ts, "tok", c.method, c.path, c.body); code != c.want {
			t.Errorf("%s %s: %d %v, want %d", c.method, c.path, code, out, c.want)
		}
	}
	if code, _ := do(t, ts, "", "GET", "/api/connections", ""); code != 401 && code != 403 {
		t.Errorf("connections without the token: %d", code)
	}

	t.Setenv("XAI_API_KEY", "env-key")
	if code, out := do(t, ts, "tok", "POST", "/api/connections/xai/use", `{"model":"grok-test","name":"grok"}`); code != 200 {
		t.Fatalf("use: %d %v", code, out)
	}
	b, _ := os.ReadFile(cfgPath)
	s := string(b)
	if !strings.Contains(s, `"grok"`) || !strings.Contains(s, "XAI_API_KEY") || !strings.Contains(s, "https://api.x.ai/v1") || strings.Contains(s, "env-key") {
		t.Errorf("agent not written right, or the key leaked:\n%s", s)
	}
}

func TestAutoFallbackSwitch(t *testing.T) {
	ts, _, cfgPath := setup(t, "tok")
	if code, out := do(t, ts, "tok", "PUT", "/api/config/auto-fallback", `{"on":true}`); code != 200 {
		t.Fatalf("on: %d %v", code, out)
	}
	if b, _ := os.ReadFile(cfgPath); !strings.Contains(string(b), `"auto_fallback": true`) && !strings.Contains(string(b), `"auto_fallback":true`) {
		t.Errorf("not written:\n%s", b)
	}
	if _, st := do(t, ts, "tok", "GET", "/api/state", ""); st["auto_fallback"] != true {
		t.Errorf("state does not show it: %v", st["auto_fallback"])
	}
	do(t, ts, "tok", "PUT", "/api/config/auto-fallback", `{"on":false}`)
	if b, _ := os.ReadFile(cfgPath); strings.Contains(string(b), "auto_fallback") {
		t.Errorf("still there after turning it off:\n%s", b)
	}
}
