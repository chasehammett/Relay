// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeTeam struct {
	postErr, readErr error
	unread           string
	posted           []string
}

func (f *fakeTeam) Name() string { return "t1" }
func (f *fakeTeam) Post(kind, to, text string, files []string) error {
	f.posted = append(f.posted, kind+":"+to+":"+text+":"+strings.Join(files, ","))
	return f.postErr
}
func (f *fakeTeam) Unread() (string, error) { return f.unread, f.readErr }
func (f *fakeTeam) Ask(_ context.Context, to, q string) (string, error) {
	return "answer from " + to, nil
}
func (f *fakeTeam) Touch(string) string    { return "" }
func (f *fakeTeam) AdvisorNames() []string { return []string{"opus"} }
func (f *fakeTeam) Env() []string          { return nil }

func TestTeamToolsAndPrompt(t *testing.T) {
	ctx := context.Background()
	ft := &fakeTeam{}
	if out, err := runTeamTool(ctx, ft, "team_post", map[string]any{"text": "hi", "files": []any{"a.go", 3}}); err != nil || out != "posted" || ft.posted[0] != "note::hi:a.go" {
		t.Errorf("post: %v %s %v", err, out, ft.posted)
	}
	if _, err := runTeamTool(ctx, ft, "team_post", map[string]any{"kind": "claim", "text": "x"}); err == nil {
		t.Error("a claim was posted by hand")
	}
	ft.postErr = errors.New("full")
	if _, err := runTeamTool(ctx, ft, "team_post", map[string]any{"text": "x"}); err == nil {
		t.Error("a failed post was reported as posted")
	}
	if out, _ := runTeamTool(ctx, ft, "team_read", nil); out != "nothing new from the team" {
		t.Errorf("empty read: %s", out)
	}
	ft.unread = "t2: hello"
	if out, _ := runTeamTool(ctx, ft, "team_read", nil); out != "t2: hello" {
		t.Errorf("read: %s", out)
	}
	ft.readErr = errors.New("gone")
	if _, err := runTeamTool(ctx, ft, "team_read", nil); err == nil {
		t.Error("a failed read")
	}
	if out, _ := runTeamTool(ctx, ft, "ask_teammate", map[string]any{"to": "opus", "question": "?"}); out != "answer from opus" {
		t.Errorf("ask: %s", out)
	}
	if _, err := runTeamTool(ctx, ft, "team_dance", nil); err == nil {
		t.Error("an unknown team tool")
	}
	if p := teamPrompt(ft); !strings.Contains(p, `"t1"`) || !strings.Contains(p, "opus") {
		t.Errorf("prompt: %s", p)
	}
	if teamClaim(nil, "write_file", nil) != "" || teamClaim(ft, "read_file", nil) != "" || teamClaim(ft, "write_file", map[string]any{}) != "" {
		t.Error("teamClaim without a team, a write or a path")
	}
}

func TestLimitedPassesThrough(t *testing.T) {
	l := NewLimited(describedAgent{stub{out: "ok"}}, 2)
	if l.Cap() != 2 || l.Provider() != "p" || l.Model() != "m" || l.Unwrap() == nil {
		t.Error("limited describes its agent")
	}
	plain := NewLimited(stub{}, 1)
	if plain.Provider() != "" || plain.Model() != "" {
		t.Error("a plain agent")
	}
	ctx, cancel := context.WithCancel(context.Background())
	busy := NewLimited(blocking{}, 1)
	go busy.Run(context.Background(), Request{})
	for len(busy.slots) == 0 {
	}
	cancel()
	if _, err := busy.Run(ctx, Request{}); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled wait: %v", err)
	}
	b := &Bedrock{ID: "b", ModelID: "m"}
	if b.Name() != "b" || b.Provider() != "aws.bedrock" || b.Model() != "m" || b.Harness() != "relay" {
		t.Error("bedrock identity")
	}
}

type blocking struct{}

func (blocking) Name() string { return "block" }
func (blocking) Run(ctx context.Context, _ Request) (Result, error) {
	select {}
}
