// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package icm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const contract = "# api: the HTTP layer\n\n## Inputs\n- `routes.go`\n\n## Process\n1. x\n\n## Outputs\n- code\n\n## Check\n`go test`\n"

// Whatever file a repository keeps its instructions in, every agent gets
// them: AGENTS.md first, else the file a tool reads, with @imports followed.
func TestLoadEntry(t *testing.T) {
	root := t.TempDir()
	if n, _ := LoadEntry(root, 0); n != "" {
		t.Fatalf("empty workspace gave %q", n)
	}
	write(t, root, "CLAUDE.md", "@docs/rules.md\n")
	write(t, root, "docs/rules.md", "Use tabs.\n")
	if n, text := LoadEntry(root, 0); n != "CLAUDE.md" || !strings.Contains(text, "Use tabs.") {
		t.Fatalf("CLAUDE.md with an import: %q %q", n, text)
	}
	write(t, root, "AGENTS.md", "# repo\nRoute here.\n")
	if n, text := LoadEntry(root, 0); n != "AGENTS.md" || !strings.Contains(text, "Route here.") {
		t.Fatalf("AGENTS.md should win: %q %q", n, text)
	}
	outside := filepath.Join(t.TempDir(), "secret.md")
	write(t, filepath.Dir(outside), "secret.md", "SECRET\n")
	write(t, root, "AGENTS.md", "@../"+filepath.Base(filepath.Dir(outside))+"/secret.md\n")
	if _, text := LoadEntry(root, 0); strings.Contains(text, "SECRET") {
		t.Fatal("an import left the workspace")
	}
	write(t, root, "AGENTS.md", strings.Repeat("x", 100))
	if _, text := LoadEntry(root, 10); !strings.HasSuffix(text, "[cut]") {
		t.Fatal("the entry was not clipped")
	}
}

func TestContractFor(t *testing.T) {
	root := t.TempDir()
	write(t, root, "internal/api/CONTEXT.md", contract)
	write(t, root, "CONTEXT.md", "# root\n")
	if f, text := ContractFor(root, "internal/api/v2/routes.go"); f != "internal/api/CONTEXT.md" || !strings.Contains(text, "## Check") {
		t.Fatalf("nearest contract: %q", f)
	}
	if f, _ := ContractFor(root, "main.go"); f != "CONTEXT.md" {
		t.Fatalf("root contract: %q", f)
	}
	if f, _ := ContractFor(root, "../elsewhere/x.go"); f != "" {
		t.Fatalf("a path outside the root found %q", f)
	}
}

// Pointers are written once and never replace a file that holds real
// instructions; the walk test catches a pointer that became a second copy.
func TestPointersAndCheck(t *testing.T) {
	root := t.TempDir()
	if _, err := WritePointers(root); err == nil {
		t.Fatal("pointers written with no AGENTS.md to point at")
	}
	write(t, root, "AGENTS.md", "# repo\n\nSee [api](internal/api/CONTEXT.md).\n")
	write(t, root, "GEMINI.md", "Our own long Gemini rules that nobody moved into AGENTS.md yet.\n"+strings.Repeat("rule\n", 80))
	wrote, err := WritePointers(root)
	if err != nil || len(wrote) != len(Pointers)-1 {
		t.Fatalf("wrote %v, %v", wrote, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md")); string(b) != "@AGENTS.md\n" {
		t.Fatalf("CLAUDE.md: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".cursor/rules/agents.mdc")); !strings.Contains(string(b), "alwaysApply: true") {
		t.Fatalf("cursor rule: %q", b)
	}
	problems := strings.Join(Check(root), "\n")
	for _, want := range []string{"GEMINI.md: holds its own instructions", "AGENTS.md: link internal/api/CONTEXT.md does not resolve"} {
		if !strings.Contains(problems, want) {
			t.Errorf("check missed %q:\n%s", want, problems)
		}
	}
	write(t, root, "GEMINI.md", "@./AGENTS.md\n")
	write(t, root, "internal/api/CONTEXT.md", strings.Replace(contract, "## Check", "## Verify", 1))
	if problems := Check(root); len(problems) != 1 || !strings.Contains(problems[0], "contract lacks ## Check") {
		t.Fatalf("check: %v", problems)
	}
	write(t, root, "internal/api/CONTEXT.md", contract)
	if problems := Check(root); len(problems) != 0 {
		t.Fatalf("a sound workspace failed: %v", problems)
	}
	write(t, root, "AGENTS.md", strings.Repeat("line\n", MaxEntryLines+1))
	if problems := Check(root); len(problems) == 0 || !strings.Contains(problems[0], "routes and stays under") {
		t.Fatalf("an oversized entry passed: %v", problems)
	}
}

// relay's own repository is an ICM workspace and passes the walk test.
func TestRelayRepositoryPassesTheWalkTest(t *testing.T) {
	if problems := Check("../.."); len(problems) != 0 {
		t.Fatalf("relay's repository fails the ICM walk test:\n%s", strings.Join(problems, "\n"))
	}
}
