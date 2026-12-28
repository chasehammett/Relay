// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"strings"
	"testing"
)

// A read-only call swaps the value of a flag the command already has, and
// adds a new one before the prompt, so Claude Code runs in plan mode and
// Codex in a read-only sandbox for planners and verifiers.
func TestReadOnlyArgsForCLIAgents(t *testing.T) {
	claude := []string{"claude", "-p", "--permission-mode", "acceptEdits", "--output-format", "json", "{prompt}"}
	got := strings.Join(withFlags(claude, []string{"--permission-mode", "plan"}), " ")
	if got != "claude -p --permission-mode plan --output-format json {prompt}" {
		t.Errorf("claude: %s", got)
	}
	codex := []string{"codex", "exec", "{prompt}"}
	if got := strings.Join(withFlags(codex, []string{"--sandbox", "read-only"}), " "); got != "codex exec --sandbox read-only {prompt}" {
		t.Errorf("codex: %s", got)
	}
	if got := strings.Join(withFlags([]string{"x", "--dry"}, []string{"--dry", "--quiet"}), " "); got != "x --dry --quiet" {
		t.Errorf("bare flags: %s", got)
	}
	// End to end: the read-only call carries the flags, a worker call does not.
	c := &CLI{ID: "c", Command: []string{"sh", "-c", `printf '%s ' "$@"`, "sh", "--mode", "edit", "{prompt}"}, ReadOnlyArgs: []string{"--mode", "plan"}}
	ro, err := c.Run(context.Background(), Request{Prompt: "judge it", Dir: t.TempDir(), ReadOnly: true})
	if err != nil || strings.TrimSpace(ro.Output) != "--mode plan judge it" {
		t.Errorf("read-only call: %q %v", ro.Output, err)
	}
	rw, _ := c.Run(context.Background(), Request{Prompt: "build it", Dir: t.TempDir()})
	if strings.TrimSpace(rw.Output) != "--mode edit build it" {
		t.Errorf("worker call: %q", rw.Output)
	}
}
