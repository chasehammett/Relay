// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

// Re-reads. A call that only reads (a review, a plan) changes no file, so
// when its conversation is compacted its notes have little to say under
// "files changed", and the model reads the same files again, compacts
// again, and loops until the turn limit. Found on a plan-review where a 4B
// local model read the same ten files for 29 minutes. Three things break
// the loop: every compaction carries one current list of the files already
// read; the third read of a file is told the notes already cover it; and a
// read-only call that has lost its context maxLostContext times is asked
// for its answer.

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	// rereadAfter is the read of the same file that gets a note.
	rereadAfter = 3
	// maxLostContext is how many compactions that lose the conversation
	// (summaries and drops) a read-only call gets before it must answer.
	maxLostContext = 3
	// readsHead starts the list of files already read; it always ends the
	// task message, so a later compaction can replace it.
	readsHead = "\n\n## Files you have already read\n\n"
	// wrapUpNote asks a read-only call for its answer.
	wrapUpNote = "No more reads: the conversation has been compacted %d times while you read, and reading again will not keep the findings. Give your final answer now, from your notes and what you know, in the format the task asks for."
)

// readLog counts read_file calls per file, in first-read order.
type readLog struct {
	counts map[string]int
	order  []string
}

// argPath is a read or edit call's file, cleaned, or "".
func argPath(tool, args string) string {
	var in map[string]any
	if json.Unmarshal([]byte(args), &in) != nil {
		return ""
	}
	p, _ := canonicalArgs(tool, in)["path"].(string)
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	return filepath.ToSlash(filepath.Clean(p))
}

// note records a successful tool call and returns what the model should be
// told about it: the third read of a file says the notes cover it. An edit
// resets the file's count, since reading a changed file is new.
func (st *HarnessStats) noteRead(tool, args string) string {
	switch tool {
	case "read_file":
	case "write_file", "edit_file":
		if p := argPath(tool, args); p != "" && st.reads.counts != nil {
			delete(st.reads.counts, p)
		}
		return ""
	default:
		return ""
	}
	p := argPath(tool, args)
	if p == "" {
		return ""
	}
	if st.reads.counts == nil {
		st.reads.counts = map[string]int{}
	}
	if _, seen := st.reads.counts[p]; !seen {
		st.reads.order = append(st.reads.order, p)
	}
	st.reads.counts[p]++
	if n := st.reads.counts[p]; n >= rereadAfter {
		st.Rereads++
		return fmt.Sprintf("\n\n[You have now read %s %d times. Your notes and the list of files already read cover it; use what you learned instead of reading it again, and give your answer when you have enough.]", p, n)
	}
	return ""
}

// readList is the "files already read" section for the task message, or
// "" when nothing has been read.
func (st *HarnessStats) readList() string {
	var b strings.Builder
	for _, p := range st.reads.order {
		if n := st.reads.counts[p]; n > 0 {
			fmt.Fprintf(&b, "- %s (%s)\n", p, plural(n, "read"))
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return readsHead + "You read these before the conversation was compacted. What you learned from them is in your notes; read one again only for exact text you still need.\n\n" + b.String()
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// lostContext is how many compactions replaced or cut the conversation.
func (st *HarnessStats) lostContext() int { return st.Summaries + st.Drops }

// withoutReadList drops the files-already-read section, which always ends
// the task message.
func withoutReadList(task string) string {
	if i := strings.Index(task, readsHead); i >= 0 {
		return task[:i]
	}
	return task
}

// wrapUp asks a read-only call that keeps losing its context for its
// answer. A conversation that is one message (just summarised) is sent
// with no tools, so the reply can only be the answer; otherwise the note
// rides on the newest message, so every tool call keeps its result.
func wrapUp(msgs []hMsg, tools []toolSpec, st *HarnessStats, emit func(HarnessEvent)) ([]hMsg, []toolSpec) {
	st.WrapUps++
	emit(HarnessEvent{Kind: "require", Detail: fmt.Sprintf("context lost %d times while reading; asked for the answer", st.lostContext()), Err: true})
	last := len(msgs) - 1
	msgs[last].Text += "\n\n" + fmt.Sprintf(wrapUpNote, st.lostContext())
	if len(msgs) == 1 {
		return msgs, nil
	}
	return msgs, tools
}
