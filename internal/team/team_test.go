// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package team

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func board(t *testing.T) *Board {
	t.Helper()
	b, err := Open(filepath.Join(t.TempDir(), "runs", "r1", "team.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMembersSeeEachOthersMessages(t *testing.T) {
	b := board(t)
	t1, _ := NewMember(b, "t1", true)
	t2, _ := NewMember(b, "t2", true)
	if err := t1.Post(KindNote, "", "renamed Parse to ParseStrict in parse.go", []string{"parse.go"}); err != nil {
		t.Fatal(err)
	}
	if err := t1.Post(KindQuestion, "t3", "for t3 only", nil); err != nil {
		t.Fatal(err)
	}
	got, _ := t2.Unread()
	if !strings.Contains(got, "t1 [note] (parse.go): renamed Parse") || strings.Contains(got, "for t3 only") {
		t.Fatalf("t2 should see t1's note to everyone and not t1's question to t3:\n%s", got)
	}
	if again, _ := t2.Unread(); again != "" {
		t.Fatalf("a message is delivered once: %q", again)
	}
	if own, _ := t1.Unread(); own != "" {
		t.Fatalf("t1 should not be told its own messages: %q", own)
	}
}

func TestClaimsAreHeldUntilDone(t *testing.T) {
	b := board(t)
	t1, _ := NewMember(b, "t1", true)
	t2, _ := NewMember(b, "t2", true)
	if who := t1.Touch("./api/user.go"); who != "" {
		t.Fatalf("free file: %q", who)
	}
	if who := t2.Touch("api/user.go"); who != "t1" {
		t.Fatalf("t2 should be told t1 holds api/user.go, got %q", who)
	}
	if who := t1.Touch("api/user.go"); who != "" {
		t.Fatalf("t1's own claim: %q", who)
	}
	if err := t1.Done("merged", nil); err != nil {
		t.Fatal(err)
	}
	if who := t2.Touch("api/user.go"); who != "" {
		t.Fatalf("after t1 is done the file is free, got %q", who)
	}
	all, _ := b.All()
	if c := Claims(all); c["api/user.go"] != "t2" {
		t.Fatalf("claims now: %v", c)
	}
}

func TestAskWaitsOnAdvisorsAndPostsToTeammates(t *testing.T) {
	b := board(t)
	m, _ := NewMember(b, "t1", true)
	m.Advisors, m.MaxAsks = []string{"claude"}, 2
	var asked []string
	m.AskFn = func(_ context.Context, from, advisor, q string) (string, error) {
		asked = append(asked, from+">"+advisor+":"+q)
		return "use a sync.Map", nil
	}
	ans, err := m.Ask(context.Background(), "claude", "how do I make the cache safe?")
	if err != nil || ans != "use a sync.Map" {
		t.Fatalf("advisor answer: %q %v", ans, err)
	}
	if len(asked) != 1 || asked[0] != "t1>claude:how do I make the cache safe?" {
		t.Fatalf("asked: %v", asked)
	}
	all, _ := b.All()
	if len(all) != 2 || all[0].Kind != KindQuestion || all[1].Kind != KindAnswer || all[1].From != "claude" || all[1].To != "t1" {
		t.Fatalf("the question and the answer go on the board: %+v", all)
	}
	// A teammate is not waited on: the question is posted for them.
	out, err := m.Ask(context.Background(), "t2", "are you changing the Cache type?")
	if err != nil || !strings.Contains(out, "posted") {
		t.Fatalf("teammate question: %q %v", out, err)
	}
	if _, err := m.Ask(context.Background(), "claude", "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Ask(context.Background(), "claude", "third"); err == nil || !strings.Contains(err.Error(), "all 2 questions") {
		t.Fatalf("the cap holds: %v", err)
	}
	m.AskFn = func(context.Context, string, string, string) (string, error) { return "", errors.New("down") }
	m.MaxAsks = 5
	if _, err := m.Ask(context.Background(), "claude", "fourth"); err == nil || !strings.Contains(err.Error(), "could not answer") {
		t.Fatalf("a failed advisor is an error: %v", err)
	}
}

func TestConcurrentWritersNeverTearALine(t *testing.T) {
	b := board(t)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			m, _ := NewMember(b, fmt.Sprintf("t%d", w), true)
			for i := 0; i < 50; i++ {
				if err := m.Post(KindNote, "", strings.Repeat("x", 300), []string{fmt.Sprintf("f%d.go", i)}); err != nil {
					t.Error(err)
				}
			}
		}(w)
	}
	wg.Wait()
	all, err := b.All()
	if err != nil || len(all) != 400 {
		t.Fatalf("want 400 whole messages, got %d (%v)", len(all), err)
	}
	for i, m := range all {
		if m.ID != i+1 {
			t.Fatalf("IDs are line numbers: message %d has ID %d", i, m.ID)
		}
	}
}

func TestPostCleansInput(t *testing.T) {
	b := board(t)
	if err := b.Post(Message{From: "t1", Kind: "shout"}); err == nil {
		t.Fatal("unknown kinds are refused")
	}
	if err := b.Post(Message{Kind: KindNote}); err == nil {
		t.Fatal("a message needs a sender")
	}
	if err := b.Post(Message{From: "t1", To: Everyone, Kind: KindNote, Text: strings.Repeat("y", MaxText+50), Files: []string{"./a.go", "a.go", ""}}); err != nil {
		t.Fatal(err)
	}
	all, _ := b.All()
	m := all[0]
	if m.To != "" || !strings.HasSuffix(m.Text, "[cut]") || len(m.Files) != 1 || m.Files[0] != "a.go" {
		t.Fatalf("cleaned message: to=%q files=%v len=%d", m.To, m.Files, len(m.Text))
	}
	if m2, _ := NewMember(b, "late", false); m2 != nil {
		if got, _ := m2.Unread(); got != "" {
			t.Fatalf("a member seated after the history starts past it: %q", got)
		}
	}
	env := strings.Join((&Member{Board: b, Who: "t9", Advisors: []string{"a", "b"}}).Env(), " ")
	for _, want := range []string{EnvBoard + "=" + b.Path(), EnvMember + "=t9", EnvAdvisors + "=a,b", EnvMaxAsks + "=3"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %s: %s", want, env)
		}
	}
}

func TestEveryTeammateGetsAUniqueName(t *testing.T) {
	b := board(t)
	a, _ := b.Join("f-1/t1", "builder on t1", nil)
	c, _ := b.Join("f-1/t2", "builder on t2", nil)
	again, _ := b.Join("f-1/t1", "ignored", nil)
	if a != "Wren" || c != "Finch" || again != "Wren" {
		t.Fatalf("names: %s %s %s", a, c, again)
	}
	// A pool that runs out goes round again with a number.
	b2 := board(t)
	var got []string
	for i := 0; i < 5; i++ {
		n, err := b2.Join(fmt.Sprintf("s%d", i), "r", []string{"Ada", "Bo"})
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if strings.Join(got, ",") != "Ada,Bo,Ada-2,Bo-2,Ada-3" {
		t.Fatalf("names past the pool: %v", got)
	}
	all, _ := b.All()
	r := Roster(all)
	if len(r) != 2 || r[1] != (Seat{Name: "Finch", Seat: "f-1/t2", Role: "builder on t2"}) {
		t.Fatalf("roster: %+v", r)
	}
	if s := FormatRoster(r, "Wren"); s != "- Finch: builder on t2\n" {
		t.Fatalf("roster for Wren: %q", s)
	}
	if p := Pool(nil, []string{"wren"}); p[0] != "Finch" {
		t.Fatalf("an advisor's name is never handed out: %v", p[:2])
	}
	if !(Message{To: "wren"}).For("Wren") {
		t.Fatal("names are matched without case")
	}
}
