// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type summaryModel struct {
	text string
	err  error
}

func (m summaryModel) turn(context.Context, string, []hMsg, []toolSpec) (hTurn, error) {
	return hTurn{Text: m.text, InTokens: 10}, m.err
}

func bigConversation(n int) []hMsg {
	msgs := []hMsg{{Role: "user", Text: "the task"}}
	for i := 0; i < n; i++ {
		args, _ := json.Marshal(map[string]string{"path": "a.go", "content": strings.Repeat("c", 600)})
		msgs = append(msgs,
			hMsg{Role: "assistant", Calls: []hCall{{ID: "c", Name: "write_file", Args: string(args)}, {ID: "d", Name: "x", Args: strings.Repeat("{", 500)}}},
			hMsg{Role: "tool", CallID: "c", Name: "write_file", Text: strings.Repeat("r", 2000)})
	}
	return msgs
}

// Compaction first elides old tool output; when that is not enough it
// replaces the conversation with the model's own notes, and when the notes
// fail it keeps the task and the newest exchanges that fit.
func TestCompactSteps(t *testing.T) {
	ctx := context.Background()
	var events []HarnessEvent
	emit := func(e HarnessEvent) { events = append(events, e) }
	h := harness{}

	// Elision alone fits a roomy window.
	w := newContextWindow(20000)
	st, res := &HarnessStats{}, &Result{}
	msgs := h.compact(ctx, summaryModel{}, bigConversation(10), w, st, res, emit)
	if len(msgs) != 21 || !strings.Contains(msgs[1].Calls[0].Args, "characters elided") || !strings.Contains(msgs[2].Text, "elided to save context") {
		t.Fatalf("elision: %d messages, %q", len(msgs), msgs[2].Text[:60])
	}
	if !strings.Contains(msgs[len(msgs)-1].Text, strings.Repeat("r", 2000)) {
		t.Error("the newest tool output was cut")
	}

	// A small window needs the model's notes.
	w = newContextWindow(2500)
	msgs = h.compact(ctx, summaryModel{text: "- Done: a.go"}, bigConversation(40), w, st, res, emit)
	if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "Your progress so far") || !strings.Contains(msgs[0].Text, "- Done: a.go") {
		t.Fatalf("summary: %+v", msgs)
	}
	if res.InputTokens != 10 {
		t.Errorf("the summary turn's tokens were not counted: %+v", res)
	}

	// No notes: drop the oldest exchanges.
	for _, m := range []summaryModel{{err: errors.New("down")}, {text: "   "}} {
		msgs = h.compact(ctx, m, bigConversation(40), w, st, res, emit)
		if !strings.Contains(msgs[0].Text, "Earlier steps were dropped") || len(msgs) >= 81 {
			t.Errorf("drop oldest: %d messages", len(msgs))
		}
	}
	// A window too small for even one exchange keeps only the task.
	tiny := &contextWindow{tokens: 1}
	if got := dropOldest(bigConversation(3), tiny, ""); len(got) != 1 || !strings.Contains(got[0].Text, "Earlier steps were dropped") {
		t.Errorf("tiny window: %+v", got)
	}
	if st.Compactions != 4 {
		t.Errorf("compactions: %d", st.Compactions)
	}
	if newContextWindow(0).tokens != 32768 {
		t.Error("the default window")
	}
}
