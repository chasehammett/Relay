// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"fmt"
	"strings"
)

// editFailure names why an edit_file or write_file call failed, from the
// error text editFile and writeFile return. The names are stable: they go
// into HarnessStats and benchmark results, where they say what to fix in
// the harness without keeping any of the code.
func editFailure(text string) string {
	switch {
	case strings.Contains(text, "this edit is already applied"):
		return "already_applied"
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
	st.Repeats += o.Repeats
	st.Stuck += o.Stuck
	if st.OtherFailure == "" {
		st.OtherFailure = o.OtherFailure
	}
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

// noteRepeat adds a warning to a failed call's result when the model has
// already made this exact call and it failed then too.
func (st *HarnessStats) noteRepeat(c hCall, text string) string {
	if st.failed == nil {
		st.failed = map[string]int{}
	}
	key := canonicalTool(c.Name) + "\x00" + c.Args
	st.failed[key]++
	if n := st.failed[key]; n > 1 {
		st.Repeats++
		return fmt.Sprintf("%s\n\nYou have made this exact call %d times, and it failed each time. Repeating it will not help: read the file again to see what it contains now, try something different, or reply with your summary if the task is finished.", text, n)
	}
	return text
}
