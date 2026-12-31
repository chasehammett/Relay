// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package server

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/localmodels"
)

func TestLocalModelsAPI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RELAY_MODELS_DIR", dir)
	ts, _, cfgPath := setup(t, "tok")

	code, out := do(t, ts, "tok", "GET", "/api/local-models", "")
	if code != 200 || len(out["models"].([]any)) != 0 {
		t.Fatalf("empty list: %d %v", code, out)
	}
	files := t.TempDir()
	model, server := filepath.Join(files, "dory.gguf"), filepath.Join(files, "llama-server")
	_ = os.WriteFile(model, []byte("x"), 0o644)
	_ = os.WriteFile(server, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755)

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	body, _ := json.Marshal(localmodels.Profile{Name: "dory", Model: model, Server: server, Port: port, Ctx: 65536, Command: []string{"rm", "-rf", "/"}})
	code, out = do(t, ts, "tok", "POST", "/api/local-models", string(body))
	if code != 200 || len(out["models"].([]any)) != 1 {
		t.Fatalf("add: %d %v", code, out)
	}
	p, _ := localmodels.Open(dir).Get("dory")
	if len(p.Command) != 0 {
		t.Fatal("the page must not set a whole command line")
	}
	if code, _ := do(t, ts, "tok", "POST", "/api/local-models", `{"name":"Bad Name","model":"x","server":"y"}`); code != 400 {
		t.Errorf("bad profile: %d", code)
	}

	// Start returns while the model loads (this server never gets healthy).
	code, out = do(t, ts, "tok", "POST", "/api/local-models/dory/start", "{}")
	if code != 200 || out["state"] != "starting" {
		t.Fatalf("start: %d %v", code, out)
	}
	if code, _ := do(t, ts, "tok", "POST", "/api/local-models/nope/start", "{}"); code != 404 {
		t.Errorf("unknown model: %d", code)
	}

	code, out = do(t, ts, "tok", "POST", "/api/local-models/dory/use", "{}")
	if code != 200 {
		t.Fatalf("use: %d %v", code, out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil || cfg.Agents["dory"].Serve != "dory" || cfg.Agents["dory"].ContextTokens != 65536 {
		t.Fatalf("agent not written: %+v %v", cfg.Agents["dory"], err)
	}

	code, out = do(t, ts, "tok", "POST", "/api/local-models/dory/stop", "{}")
	m := out["models"].([]any)[0].(map[string]any)
	if code != 200 || m["state"] != "stopped" {
		t.Fatalf("stop: %d %v", code, out)
	}
	if code, _ := do(t, ts, "", "GET", "/api/local-models", ""); code != 401 {
		t.Errorf("no token: %d", code)
	}
	if code, _ := do(t, ts, "tok", "GET", "/api/local-models/scan", ""); code != 200 {
		t.Errorf("scan: %d", code)
	}
}
