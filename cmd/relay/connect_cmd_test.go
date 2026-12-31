// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectCommand(t *testing.T) {
	t.Setenv("RELAY_KEYS_FILE", filepath.Join(t.TempDir(), "keys.json"))
	t.Setenv("GEMINI_API_KEY", "")
	ctx := context.Background()
	run := func(in string, args ...string) (string, error) {
		var out bytes.Buffer
		err := cmdConnectIO(ctx, args, strings.NewReader(in), &out)
		return out.String(), err
	}
	if out, err := run(""); err != nil || !strings.Contains(out, "gemini") || !strings.Contains(out, "aws") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if out, _ := run("", "help"); !strings.Contains(out, "relay connect PROVIDER") {
		t.Error("help")
	}
	if _, err := run("", "nope"); err == nil {
		t.Error("unknown provider")
	}
	oldTTY := stdinIsTerminal
	stdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { stdinIsTerminal = oldTTY })
	if _, err := run("", "gemini"); err == nil || !strings.Contains(err.Error(), "-key-stdin") {
		t.Errorf("no terminal: %v", err)
	}
	if _, err := run("\n", "gemini", "-key-stdin"); err == nil {
		t.Error("empty key accepted")
	}
	if _, err := run("", "rm"); err == nil {
		t.Error("rm without provider")
	}
	if out, err := run("", "rm", "gemini"); err != nil || !strings.Contains(out, "GEMINI_API_KEY") {
		t.Errorf("rm: %v %s", err, out)
	}

	dir := t.TempDir()
	cfg := filepath.Join(dir, "relay.json")
	out, err := run("", "gemini", "-use", "gemini-test", "-c", cfg, "-roles", "worker")
	if err != nil || !strings.Contains(out, "worker") {
		t.Fatalf("use: %v %s", err, out)
	}
	b, _ := os.ReadFile(cfg)
	if !strings.Contains(string(b), "generativelanguage.googleapis.com") || !strings.Contains(string(b), "GEMINI_API_KEY") {
		t.Errorf("config:\n%s", b)
	}
}
