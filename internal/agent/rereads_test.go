// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// isSummaryAsk reports whether a turn is relay asking for compaction notes.
func isSummaryAsk(msgs []hMsg) bool {
	return len(msgs) > 0 && strings.Contains(msgs[len(msgs)-1].Text, "Stop working for a moment")
}

// A read-only review keeps reading the same files: every compaction loses
// what it read (its notes have nothing under "files changed"), so it reads
// them again, until the turn limit. Found on a plan-review with a 4B local
// model that read ~10 files for 29 minutes. It must be asked for its answer.
func TestReadOnlyLoopIsAskedForItsAnswer(t *testing.T) {
	files := map[string]string{}
	for i := range 10 {
		files[filepath.Join("app", fmt.Sprintf("f%d.tsx", i))] = strings.Repeat("export const x = 1\n", 250)
	}
	dir := writeTree(t, files)
	h := testHarness()
	h.contextTokens = 6000
	m := &script{}
	reads, answered := 0, false
	m.next = func(n int, msgs []hMsg) hTurn {
		if isSummaryAsk(msgs) {
			return hTurn{Text: "Still to do: review the app."} // notes that forget what was read, as small models do
		}
		if m.tools[n-1] == nil || strings.Contains(msgs[len(msgs)-1].Text, "No more reads") {
			answered = true
			return hTurn{Text: "## Findings\nThe plan holds.\n\nVERDICT: PASS"}
		}
		reads++
		return hTurn{Calls: []hCall{call("read_file", map[string]any{"path": filepath.Join("app", fmt.Sprintf("f%d.tsx", reads%10))})}}
	}
	res, err := h.run(context.Background(), m, Request{Prompt: "review the plan", Dir: dir, ReadOnly: true})
	if err != nil {
		t.Fatalf("%v (reads %d, compactions %d)", err, reads, res.Harness.Compactions)
	}
	if !answered || !strings.HasSuffix(res.Output, "VERDICT: PASS") {
		t.Fatalf("output %q", res.Output)
	}
	st := res.Harness
	if st.WrapUps == 0 || st.Summaries+st.Drops < maxLostContext || st.Turns >= 30 {
		t.Errorf("turns %d, summaries %d, drops %d, wrap-ups %d", st.Turns, st.Summaries, st.Drops, st.WrapUps)
	}
	var listed bool
	for _, conv := range m.seen {
		if len(conv) > 0 && strings.Contains(conv[0].Text, "## Files you have already read") && strings.Contains(conv[0].Text, "app/f1.tsx") {
			listed = true
		}
	}
	if !listed {
		t.Error("after a compaction the task should list the files already read")
	}
}

// The third read of a file is told the notes cover it; an edit resets the
// count, since reading a changed file is new.
func TestRereadNote(t *testing.T) {
	st := &HarnessStats{}
	args := `{"path": "./app/page.tsx"}`
	if st.noteRead("read_file", args) != "" || st.noteRead("read_file", `{"file_path": "app/page.tsx"}`) != "" {
		t.Fatal("the first two reads need no note")
	}
	if n := st.noteRead("read_file", args); !strings.Contains(n, "read app/page.tsx 3 times") || st.Rereads != 1 {
		t.Errorf("third read: %q, rereads %d", n, st.Rereads)
	}
	st.noteRead("edit_file", `{"path": "app/page.tsx", "old": "a", "new": "b"}`)
	if st.noteRead("read_file", args) != "" {
		t.Error("reading a file after editing it is a new read")
	}
	if st.noteRead("grep", `{"pattern": "x"}`) != "" {
		t.Error("only read_file is counted")
	}
}

// Each compaction carries one current list of files already read: a
// summary replaces the earlier notes and list, and a drop keeps the notes,
// says once what was dropped, and refreshes the list.
func TestCompactionsCarryOneReadList(t *testing.T) {
	st := &HarnessStats{}
	st.noteRead("read_file", `{"path": "a.go"}`)
	task := "review the plan" + progressHead + progressIntro + "old notes" + st.readList()
	st.noteRead("read_file", `{"path": "b.go"}`)
	if got := taskOnly(task); got != "review the plan" {
		t.Errorf("taskOnly = %q", got)
	}
	w := &contextWindow{tokens: 1}
	once := dropOldest([]hMsg{{Role: "user", Text: task}}, w, st.readList())
	twice := dropOldest(once, w, st.readList())
	text := twice[0].Text
	if strings.Count(text, readsHead) != 1 || strings.Count(text, droppedHead) != 1 || !strings.Contains(text, "old notes") ||
		!strings.Contains(text, "- a.go (1 read)") || !strings.Contains(text, "- b.go (1 read)") || !strings.HasSuffix(strings.TrimSpace(text), "- b.go (1 read)") {
		t.Errorf("after two drops:\n%s", text)
	}
	if strings.Contains(text, "the files on disk reflect") {
		t.Error("a review changed nothing on disk; the note must not say the files reflect its work")
	}
}

// A conversation that is one message (just summarised) is asked with no
// tools; a longer one keeps its tools and gets the note on its newest
// message, so every tool call keeps its result.
func TestWrapUpShapes(t *testing.T) {
	tools := []toolSpec{{Name: "read_file"}}
	st := &HarnessStats{Summaries: 3}
	msgs, got := wrapUp([]hMsg{{Role: "user", Text: "task"}}, tools, st, func(HarnessEvent) {})
	if got != nil || !strings.Contains(msgs[0].Text, "No more reads") {
		t.Errorf("one message: tools %v, text %q", got, msgs[0].Text)
	}
	conv := []hMsg{{Role: "user", Text: "task"}, {Role: "assistant", Calls: []hCall{call("read_file", map[string]any{"path": "a"})}}, {Role: "tool", CallID: "c-read_file", Text: "A"}}
	msgs, got = wrapUp(conv, tools, st, func(HarnessEvent) {})
	if len(got) != 1 || msgs[2].Role != "tool" || !strings.Contains(msgs[2].Text, "No more reads") || strings.Contains(msgs[0].Text, "No more reads") {
		t.Errorf("tool turn: tools %v, %+v", got, msgs)
	}
	if st.WrapUps != 2 {
		t.Errorf("wrap-ups %d", st.WrapUps)
	}
}

// A call that changes code is never cut short this way; only read-only
// calls are asked for their answer.
func TestWritingCallsAreNotWrappedUp(t *testing.T) {
	dir := writeTree(t, map[string]string{"a.txt": strings.Repeat("line\n", 400)})
	h := testHarness()
	h.contextTokens = 3000
	m := &script{}
	m.next = func(n int, msgs []hMsg) hTurn {
		if isSummaryAsk(msgs) {
			return hTurn{Text: "Still to do: everything."}
		}
		if strings.Contains(msgs[len(msgs)-1].Text, "No more reads") {
			t.Fatal("a writing call was asked to stop reading")
		}
		if n > 30 {
			return hTurn{Text: "done"}
		}
		return hTurn{Calls: []hCall{call("read_file", map[string]any{"path": "a.txt"})}}
	}
	res, err := h.run(context.Background(), m, Request{Prompt: "change it", Dir: dir})
	if err != nil || res.Harness.WrapUps != 0 || res.Harness.Rereads == 0 {
		t.Fatalf("err %v, stats %+v", err, res.Harness)
	}
}
