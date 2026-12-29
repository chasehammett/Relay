// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The file tools' refusals and limits: missing and escaping paths, empty
// and identical edits, replace_all, loose matching, globs, grep caps,
// binary and huge files, and skipped folders.
func TestFileToolEdges(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(s), 0o644)
	}
	write("a.go", "x := 1\nx := 1\ny := 2  \n")
	for _, c := range []struct {
		p, old, repl string
		all          bool
		want         string
	}{
		{"none.go", "a", "b", false, "does not exist"},
		{"../out.go", "a", "b", false, ""},
		{"a.go", "", "b", false, "old is empty"},
		{"a.go", "x := 1", "x := 1", false, "already contains this text"},
		{"a.go", "zzz", "zzz", false, "nothing would change"},
		{"a.go", "x := 1", "x := 3", false, "occurs 2 times"},
	} {
		_, err := editFile(root, c.p, c.old, c.repl, c.all)
		if err == nil || c.want != "" && !strings.Contains(err.Error(), c.want) {
			t.Errorf("edit %s %q: %v, want %q", c.p, c.old, err, c.want)
		}
	}
	if out, err := editFile(root, "a.go", "x := 1", "x := 3", true); err != nil || !strings.Contains(out, "replaced 2") {
		t.Errorf("replace_all: %v %s", err, out)
	}
	if out, err := editFile(root, "a.go", "y := 2\n", "y := 4\n", false); err != nil || !strings.Contains(out, "ignoring trailing whitespace") {
		t.Errorf("loose match: %v %s", err, out)
	}
	if _, _, ok := looseMatch("a\n", "\n"); ok {
		t.Error("an empty block matched")
	}
	if _, ok := uniqueBlock([]string{"a", "a"}, []string{"a"}); ok {
		t.Error("an ambiguous block matched")
	}

	write("pkg/b.go", "package pkg\nfunc B() {}\n")
	write("node_modules/x/c.go", "package x\n")
	write("bin.dat", "\x00\x01func B")
	write("big.txt", strings.Repeat("func B\n", (2<<20)/7+10))
	write("long.go", "// "+strings.Repeat("B", 400)+"\n")
	if out, err := findFiles(root, "**/*.go"); err != nil || !strings.Contains(out, "pkg/b.go") || strings.Contains(out, "node_modules") {
		t.Errorf("find **: %v %s", err, out)
	}
	if out, _ := findFiles(root, "pkg/?.go"); out != "pkg/b.go" {
		t.Errorf("find ?: %s", out)
	}
	if out, _ := findFiles(root, "./**"); !strings.Contains(out, "a.go") {
		t.Errorf("find ./**: %s", out)
	}
	if out, _ := findFiles(root, "*.rs"); !strings.Contains(out, "no files match") {
		t.Errorf("find none: %s", out)
	}
	if _, err := findFiles(root, ""); err == nil {
		t.Error("an empty pattern was accepted")
	}
	for _, c := range []struct{ pat, where, glob, want string }{
		{"func B", "", "", "pkg/b.go:2"},
		{"func B", "pkg/b.go", "", "pkg/b.go:2"},
		{"func B", "", "*.txt", "no matches"},
		{"BBBB", "", "*.go", "..."},
		{"nothing-here", "", "", "no matches"},
	} {
		if out, err := grepFiles(root, c.pat, c.where, c.glob); err != nil || !strings.Contains(out, c.want) {
			t.Errorf("grep %q %q %q: %v %s", c.pat, c.where, c.glob, err, out)
		}
	}
	for _, c := range [][3]string{{"", "", ""}, {"(", "", ""}, {"x", "../..", ""}} {
		if _, err := grepFiles(root, c[0], c[1], c[2]); err == nil {
			t.Errorf("grep %v was accepted", c)
		}
	}
	var many strings.Builder
	for i := 0; i < 250; i++ {
		many.WriteString("hit\n")
	}
	write("many.txt", many.String())
	if out, _ := grepFiles(root, "hit", "", "many.txt"); !strings.Contains(out, "more than 200 matches") {
		t.Errorf("the grep cap: %d lines", strings.Count(out, "\n"))
	}
	if got := grepFile(filepath.Join(root, "missing"), regexp.MustCompile("x"), 5); got != nil {
		t.Error("a missing file matched")
	}
	if !skipDir(".venv") || skipDir("src") {
		t.Error("skipDir")
	}
}
