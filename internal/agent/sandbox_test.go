// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxConfinesCommands(t *testing.T) {
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bubblewrap is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519"), []byte("PRIVATE KEY"), 0o600)
	os.WriteFile(filepath.Join(home, ".netrc"), []byte("machine x password hunter2"), 0o600)
	os.MkdirAll(filepath.Join(home, ".cache"), 0o700)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	os.WriteFile(outside, []byte("keep"), 0o600)
	dir := t.TempDir()

	SetSandbox(&Sandbox{Kind: "bwrap"})
	defer SetSandbox(nil)
	run := func(line string) string {
		out, _ := Shell(context.Background(), dir, line, nil)
		return string(out)
	}
	if got := run("echo built > out.txt && cat out.txt && echo cached > \"$HOME/.cache/c\" && cat \"$HOME/.cache/c\""); !strings.Contains(got, "built") || !strings.Contains(got, "cached") {
		t.Fatalf("the checkout and the build cache are writable: %q", got)
	}
	got := run("cat \"$HOME/.ssh/id_ed25519\" \"$HOME/.netrc\" 2>&1; echo pwned > " + outside + " 2>&1; cat /proc/net/dev")
	if strings.Contains(got, "PRIVATE KEY") || strings.Contains(got, "hunter2") {
		t.Fatalf("keys must be hidden: %q", got)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Fatalf("a file outside the checkout was changed: %q", b)
	}
	if strings.Contains(got, "eth") {
		t.Fatalf("the network is off by default: %q", got)
	}
	// relay's harness tool goes through the same sandbox.
	if out, _ := runCommand(context.Background(), dir, "cat \"$HOME/.ssh/id_ed25519\" 2>&1 || true", 0, nil); strings.Contains(out, "PRIVATE KEY") {
		t.Fatalf("run_command must be confined too: %q", out)
	}
	// No sandbox program: the command fails, it does not run unconfined.
	t.Setenv("PATH", t.TempDir())
	if out, err := Shell(context.Background(), dir, "echo ran", nil); err == nil || strings.Contains(string(out), "ran") {
		t.Fatalf("a missing bwrap must fail closed: %q %v", out, err)
	}
}
