// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import "strings"

// editFailure names why an edit_file or write_file call failed, from the
// error text editFile and writeFile return. The names are stable: they go
// into HarnessStats and benchmark results, where they say what to fix in
// the harness without keeping any of the code.
func editFailure(text string) string {
	switch {
	case strings.Contains(text, "was not found in"):
		return "old_not_found"
	case strings.Contains(text, "occurs ") && strings.Contains(text, " times in "):
		return "old_not_unique"
	case strings.Contains(text, "old is empty"):
		return "old_empty"
	case strings.Contains(text, "old and new are the same"):
		return "no_change"
	case strings.Contains(text, "does not exist; create it"):
		return "missing_file"
	case strings.Contains(text, "not valid JSON"):
		return "bad_arguments"
	case strings.Contains(text, "path escapes checkout") || strings.Contains(text, "absolute paths not allowed"):
		return "path_outside_checkout"
	case strings.Contains(text, ".git is off limits"):
		return "git_dir"
	case strings.Contains(text, "hook blocked"):
		return "hook_blocked"
	}
	return "other"
}

// Add adds another call's counts to st, for totals over several calls.
func (st *HarnessStats) Add(o *HarnessStats) {
	if o == nil {
		return
	}
	st.Turns += o.Turns
	st.ToolCalls += o.ToolCalls
	st.ToolErrors += o.ToolErrors
	st.Repaired += o.Repaired
	st.Truncated += o.Truncated
	st.Compactions += o.Compactions
	st.Edits += o.Edits
	st.Checks += o.Checks
	st.ChecksFailed += o.ChecksFailed
	st.Retries += o.Retries
	st.Required += o.Required
	st.Unparsed += o.Unparsed
	st.NoEdits += o.NoEdits
	for k, n := range o.EditFailures {
		if st.EditFailures == nil {
			st.EditFailures = map[string]int{}
		}
		st.EditFailures[k] += n
	}
}

func (st *HarnessStats) countEditFailure(reason string) {
	if st.EditFailures == nil {
		st.EditFailures = map[string]int{}
	}
	st.EditFailures[reason]++
}
