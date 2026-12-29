// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A model relay drives itself gets the repository's entry file, whichever
// tool's file holds it, and a folder's contract the first time it touches a
// file there, as a CLI agent reading CLAUDE.md or AGENTS.md would.
func TestHarnessModelsGetTheWorkspaceInstructions(t *testing.T) {
	dir := t.TempDir()
	if systemFor(dir) != harnessSystem {
		t.Fatal("a checkout without instructions should get relay's prompt alone")
	}
	os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("Always run make check.\n"), 0o644)
	if sys := systemFor(dir); !strings.Contains(sys, "REPOSITORY INSTRUCTIONS, from CLAUDE.md") || !strings.Contains(sys, "Always run make check.") {
		t.Fatalf("system prompt:\n%s", sys)
	}
	os.MkdirAll(filepath.Join(dir, "internal", "api"), 0o755)
	os.WriteFile(filepath.Join(dir, "internal", "api", "CONTEXT.md"), []byte("# api\n\n## Check\n`go test ./internal/api/`\n"), 0o644)
	st := &HarnessStats{}
	first := st.contractNote(dir, "read_file", `{"path": "internal/api/routes.go"}`)
	if !strings.Contains(first, "[internal/api/CONTEXT.md: this folder's contract") || !strings.Contains(first, "go test ./internal/api/") {
		t.Fatalf("first touch: %q", first)
	}
	if again := st.contractNote(dir, "edit_file", `{"file_path": "internal/api/handlers.go"}`); again != "" {
		t.Errorf("the contract was shown twice: %q", again)
	}
	if other := st.contractNote(dir, "grep", `{"path": "internal/api"}`); other != "" {
		t.Errorf("grep does not touch a folder's files: %q", other)
	}
	st2 := &HarnessStats{}
	if listed := st2.contractNote(dir, "list_files", `{"path": "internal/api"}`); listed == "" {
		t.Error("listing a folder should show its contract")
	}
}
