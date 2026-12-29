// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package icm reads and writes ICM workspaces (Interpretable Context
// Methodology, Van Clief & McDermott, arXiv:2603.16021): a small entry file
// that routes, one-line pointers for tools that look for another name, and a
// CONTEXT.md contract in each working folder (Inputs, Process, Outputs,
// Check).
//
// Every kind of agent relay runs gets the same instructions from it. CLI
// agents read their own file natively (Claude Code CLAUDE.md, Codex and
// OpenCode AGENTS.md, Gemini CLI GEMINI.md), and the pointers make each of
// those lead to AGENTS.md. Models relay drives through its own harness
// (Bedrock, OpenAI-compatible, the Anthropic API) get the entry file in
// their system prompt and a folder's contract the first time they touch it.
package icm

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Entry is the entry file's name.
const Entry = "AGENTS.md"

// Contract is a working folder's contract file.
const Contract = "CONTEXT.md"

// MaxEntryLines is the entry file's budget: it routes and holds no content.
const MaxEntryLines = 60

// Pointer is a file another tool reads instead of AGENTS.md.
type Pointer struct {
	Path string // relative to the workspace root
	Tool string
	Body string
}

// Pointers are the files agents and editors look for, each a pointer to
// AGENTS.md rather than a second copy (one home per fact). Codex, OpenCode,
// Amp and Jules read AGENTS.md itself.
var Pointers = []Pointer{
	{Path: "CLAUDE.md", Tool: "Claude Code", Body: "@AGENTS.md\n"},
	{Path: "GEMINI.md", Tool: "Gemini CLI", Body: "@./AGENTS.md\n"},
	{Path: ".github/copilot-instructions.md", Tool: "GitHub Copilot", Body: "Read AGENTS.md first: it routes every task in this repository.\n"},
	{Path: ".cursor/rules/agents.mdc", Tool: "Cursor", Body: "---\ndescription: Repository entry point\nalwaysApply: true\n---\nRead AGENTS.md first: it routes every task in this repository.\n"},
	{Path: ".windsurfrules", Tool: "Windsurf", Body: "Read AGENTS.md first: it routes every task in this repository.\n"},
}

// entryNames is where an agent's instructions may live, most specific first.
var entryNames = []string{Entry, "CLAUDE.md", "GEMINI.md", ".github/copilot-instructions.md", ".cursorrules", ".windsurfrules", "CONVENTIONS.md"}

var importLine = regexp.MustCompile(`^@(\./)?([\w./-]+\.md)\s*$`)

// LoadEntry returns the workspace's instructions for an agent: the first
// entry file that exists, with "@file" import lines (Claude Code's and
// Gemini CLI's syntax) replaced by that file's text, at most max bytes. It
// returns "" when the workspace has none. Imports stay inside root.
func LoadEntry(root string, max int) (name, text string) {
	for _, n := range entryNames {
		b, err := readInside(root, n)
		if err != nil {
			continue
		}
		t := expand(root, string(b), map[string]bool{n: true}, 0)
		if strings.TrimSpace(t) == "" {
			continue
		}
		return n, clip(t, max)
	}
	return "", ""
}

func expand(root, text string, seen map[string]bool, depth int) string {
	if depth > 2 {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		m := importLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil || seen[m[2]] {
			continue
		}
		b, err := readInside(root, m[2])
		if err != nil {
			continue
		}
		seen[m[2]] = true
		lines[i] = expand(root, string(b), seen, depth+1)
	}
	return strings.Join(lines, "\n")
}

// ContractFor returns the CONTEXT.md that governs a path: the nearest one in
// its folder or above, up to the root. rel is relative to root.
func ContractFor(root, rel string) (file, text string) {
	dir := path.Dir(path.Clean(filepath.ToSlash(rel)))
	if strings.HasPrefix(dir, "..") || path.IsAbs(dir) {
		return "", ""
	}
	for {
		p := path.Join(dir, Contract)
		if b, err := readInside(root, p); err == nil {
			return p, string(b)
		}
		if dir == "." || dir == "/" || dir == "" {
			return "", ""
		}
		dir = path.Dir(dir)
	}
}

// WritePointers writes each pointer file that does not exist yet and
// returns the paths written. An existing file is never overwritten: if it
// holds real instructions, they belong in AGENTS.md first.
func WritePointers(root string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(root, Entry)); err != nil {
		return nil, fmt.Errorf("%s has no %s to point at", root, Entry)
	}
	var wrote []string
	for _, p := range Pointers {
		full := filepath.Join(root, filepath.FromSlash(p.Path))
		if _, err := os.Lstat(full); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return wrote, err
		}
		if err := os.WriteFile(full, []byte(p.Body), 0o644); err != nil {
			return wrote, err
		}
		wrote = append(wrote, p.Path)
	}
	return wrote, nil
}

var mdLink = regexp.MustCompile(`\]\(([^)#\s]+)(?:#[^)]*)?\)`)

// Check walks a workspace cold and returns what fails ICM's walk test: a
// missing or oversized entry file, a pointer file that is a second copy, a
// contract missing one of its four sections, and a relative link in the
// entry file or a contract that does not resolve.
func Check(root string) []string {
	var out []string
	entry, err := readInside(root, Entry)
	if err != nil {
		return []string{Entry + ": missing; the workspace has no entry file"}
	}
	if n := strings.Count(string(entry), "\n"); n > MaxEntryLines {
		out = append(out, fmt.Sprintf("%s: %d lines; an entry file routes and stays under %d", Entry, n, MaxEntryLines))
	}
	for _, p := range Pointers {
		b, err := readInside(root, p.Path)
		if err == nil && !isPointer(string(b)) {
			out = append(out, fmt.Sprintf("%s: holds its own instructions; make it a pointer to %s (one home per fact)", p.Path, Entry))
		}
	}
	out = append(out, links(root, Entry, string(entry))...)
	for _, c := range contracts(root) {
		b, _ := readInside(root, c)
		for _, h := range []string{"## Inputs", "## Process", "## Outputs", "## Check"} {
			if !strings.Contains(string(b), h) {
				out = append(out, fmt.Sprintf("%s: contract lacks %s", c, h))
			}
		}
		out = append(out, links(root, c, string(b))...)
	}
	return out
}

// isPointer says whether a file only sends the reader to AGENTS.md.
func isPointer(s string) bool {
	return strings.Contains(s, Entry) && len(strings.TrimSpace(s)) <= 300
}

func links(root, file, text string) []string {
	var out []string
	for _, m := range mdLink.FindAllStringSubmatch(text, -1) {
		target := m[1]
		if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
			continue
		}
		p := path.Join(path.Dir(file), target)
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			out = append(out, fmt.Sprintf("%s: link %s does not resolve", file, target))
		}
	}
	return out
}

// contracts lists every CONTEXT.md under root, skipping VCS, dependency and
// relay's own folders.
func contracts(root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", ".relay", "vendor", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == Contract {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// readInside reads rel under root, refusing paths that leave it, links
// included.
func readInside(root, rel string) ([]byte, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	clean := path.Clean(filepath.ToSlash(rel))
	if strings.HasPrefix(clean, "../") || clean == ".." || path.IsAbs(clean) {
		return nil, errors.New("outside the workspace")
	}
	return r.ReadFile(filepath.FromSlash(clean))
}

func clip(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max] + "\n[cut]"
}
