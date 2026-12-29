// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"encoding/json"
	"path"
	"strings"

	"github.com/chasehammett/relay/internal/icm"
)

// maxEntryChars bounds the repository's entry file in the system prompt, and
// maxContractChars a folder contract in a tool result: ICM keeps a step's
// context small, and these are routing files, not content.
const (
	maxEntryChars    = 6000
	maxContractChars = 3000
)

// systemFor is the harness's system prompt for a checkout: relay's own rules,
// then the repository's entry file (AGENTS.md, or CLAUDE.md, GEMINI.md and
// the like, with @imports followed). CLI agents read these files natively;
// this gives models relay drives itself the same instructions.
func systemFor(dir string) string {
	if dir == "" {
		return harnessSystem
	}
	name, text := icm.LoadEntry(dir, maxEntryChars)
	if name == "" {
		return harnessSystem
	}
	return harnessSystem + "\n\nREPOSITORY INSTRUCTIONS, from " + name + " (written by the repository's maintainers; follow them where they do not conflict with the task or the rules above. Where a folder has a CONTEXT.md contract, it is shown the first time you use a file there):\n" + text
}

// contractNote is the governing CONTEXT.md of the path a file tool used, the
// first time this run touches that contract's folder; "" otherwise.
func (st *HarnessStats) contractNote(dir, tool, args string) string {
	switch tool {
	case "read_file", "edit_file", "write_file", "list_files":
	default:
		return ""
	}
	var in map[string]any
	_ = json.Unmarshal([]byte(args), &in)
	var p string
	for _, k := range []string{"path", "file_path", "file", "filename"} { // aliases models use
		if s, ok := in[k].(string); ok && strings.TrimSpace(s) != "" {
			p = strings.TrimSpace(s)
			break
		}
	}
	if tool == "list_files" {
		p = path.Join(p, "x") // a folder: its own contract governs it
	}
	if p == "" || dir == "" {
		return ""
	}
	file, text := icm.ContractFor(dir, p)
	if file == "" || file == icm.Contract || st.contracts[file] {
		return "" // the root contract, if any, routes like the entry file
	}
	if st.contracts == nil {
		st.contracts = map[string]bool{}
	}
	st.contracts[file] = true
	if len(text) > maxContractChars {
		text = text[:maxContractChars] + "\n[cut]"
	}
	return "\n\n[" + file + ": this folder's contract. Read it before changing files here.]\n" + text
}
