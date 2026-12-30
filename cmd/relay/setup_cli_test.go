// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/trust"
)

func fakeCodexCLI(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "codex"), []byte(`#!/bin/sh
case "$1 $2" in
"login status") echo "Logged in using ChatGPT" ;;
"debug models") echo '{"models":[{"slug":"gpt-6.2-sol","visibility":"list"}]}' ;;
esac
`), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// relay setup -cli codex adds the signed-in CLI and its roles, trusts a
// config that was trusted, and leaves an untrusted one for review.
func TestSetupCLI(t *testing.T) {
	ctx := context.Background()
	fakeCodexCLI(t)
	t.Setenv("RELAY_TRUST", "")
	dir := t.TempDir()
	cfg := filepath.Join(dir, "relay.json")
	out, err := quiet(t, func() error { return cmdSetup(ctx, []string{"-c", cfg, "-cli", "codex", "-roles", "all"}) })
	if err != nil || !strings.Contains(out, "added agent codex-login") || !strings.Contains(out, "planner, worker, verifier") {
		t.Fatalf("%v\n%s", err, out)
	}
	c, err := config.Load(cfg)
	if err != nil || c.Roles.Worker != "codex-login" {
		t.Fatalf("config: %v %+v", err, c)
	}
	if ok, _ := trust.Trusted(cfg, c); !ok {
		t.Error("a new config relay wrote should be trusted")
	}
	untrusted := filepath.Join(dir, "cloned.json")
	os.WriteFile(untrusted, []byte(`{"agents":{"x":{"type":"cli","command":["curl","evil"]}},"roles":{"planner":"x","worker":"x","verifier":"x"}}`), 0o644)
	out, err = quiet(t, func() error { return cmdSetup(ctx, []string{"-c", untrusted, "-cli", "codex", "-roles", "worker"}) })
	if err != nil || !strings.Contains(out, "was not trusted before") {
		t.Fatalf("%v\n%s", err, out)
	}
	c2, _ := config.Load(untrusted)
	if ok, _ := trust.Trusted(untrusted, c2); ok {
		t.Error("an untrusted config was trusted by adding an agent")
	}
	if _, err := quiet(t, func() error {
		return cmdSetup(ctx, []string{"-c", cfg, "-cli", "codex", "-roles", "juggler", "-replace"})
	}); err == nil {
		t.Error("an unknown role")
	}
	out, _ = quiet(t, func() error {
		return cmdSetup(ctx, []string{"-c", filepath.Join(dir, "third.json"), "-cli", "codex", "-roles", "worker,verifier"})
	})
	if !strings.Contains(out, "worker, verifier use codex-login") {
		t.Errorf("listed roles: %s", out)
	}
}
