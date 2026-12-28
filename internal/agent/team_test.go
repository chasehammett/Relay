// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/team"
)

// Two agents on one board: the second is warned off the first's file, gets
// the first's note delivered after its tool call without asking, and gets
// an advisor's answer from ask_teammate.
func TestHarnessTeamTools(t *testing.T) {
	dir := writeTree(t, map[string]string{"cache.go": "package c\n"})
	b, err := team.Open(filepath.Join(t.TempDir(), "team.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t1, _ := team.NewMember(b, "t1", true)
	t2, _ := team.NewMember(b, "t2", true)
	t2.Advisors = []string{"claude"}
	t2.AskFn = func(context.Context, string, string, string) (string, error) { return "guard it with a mutex", nil }

	// t1 edits cache.go and tells the team.
	one := &script{next: func(n int, _ []hMsg) hTurn {
		switch n {
		case 1:
			return hTurn{Calls: []hCall{call("write_file", map[string]any{"path": "cache.go", "content": "package c\n\ntype Cache struct{}\n"})}}
		case 2:
			return hTurn{Calls: []hCall{call("team_post", map[string]any{"text": "added type Cache in cache.go; build on it", "files": []any{"cache.go"}})}}
		}
		return hTurn{Text: "done"}
	}}
	if _, err := testHarness().run(context.Background(), one, Request{Prompt: "add Cache", Dir: dir, Team: t1}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(one.seen[0][0].Text, `You are "t1" on a team`) {
		t.Fatalf("the prompt seats the agent on the team:\n%s", one.seen[0][0].Text)
	}

	two := &script{next: func(n int, _ []hMsg) hTurn {
		switch n {
		case 1:
			return hTurn{Calls: []hCall{call("edit_file", map[string]any{"path": "cache.go", "old": "type Cache struct{}", "new": "type Cache struct{ n int }"})}}
		case 2:
			return hTurn{Calls: []hCall{call("ask_teammate", map[string]any{"to": "claude", "question": "is Cache used concurrently?"})}}
		}
		return hTurn{Text: "done"}
	}}
	if _, err := testHarness().run(context.Background(), two, Request{Prompt: "extend Cache", Dir: dir, Team: t2}); err != nil {
		t.Fatal(err)
	}
	edit := lastTool(two.seen[1]).Text
	if !strings.Contains(edit, "t1 is also changing cache.go") {
		t.Fatalf("t2 should be warned that t1 holds cache.go:\n%s", edit)
	}
	if !strings.Contains(edit, "[team channel, new since your last turn]") || !strings.Contains(edit, "added type Cache in cache.go") {
		t.Fatalf("t1's note should arrive with t2's next tool result:\n%s", edit)
	}
	if got := lastTool(two.seen[2]).Text; !strings.HasPrefix(got, "guard it with a mutex") {
		t.Fatalf("advisor answer: %q", got)
	}
	names := toolNames(two.tools[0])
	for _, want := range []string{"team_post", "team_read", "ask_teammate", "edit_file"} {
		if !strings.Contains(names, want) {
			t.Errorf("tools lack %s: %s", want, names)
		}
	}

	// A read-only teammate (a verifier) can talk but not edit.
	ro := &script{next: func(int, []hMsg) hTurn { return hTurn{Text: "ok"} }}
	if _, err := testHarness().run(context.Background(), ro, Request{Prompt: "judge", Dir: dir, Team: t1, ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	if n := toolNames(ro.tools[0]); !strings.Contains(n, "team_post") || strings.Contains(n, "edit_file") {
		t.Fatalf("read-only team tools: %s", n)
	}
	// Claims and done messages are relay's to post, not the model's.
	if _, err := runTeamTool(context.Background(), t1, "team_post", map[string]any{"kind": "claim", "text": "x"}); err == nil {
		t.Fatal("a model cannot post claims directly")
	}
}
