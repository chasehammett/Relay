// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStore(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, isNew, err := s.Add("Sam lives in Springfield", []string{"Home", "#home", "a very long tag that goes on and on past the limit"}, "cli")
	if err != nil || !isNew || len(a.Tags) != 2 || len([]rune(a.Tags[1])) != MaxTagLen {
		t.Fatalf("%+v %v %v", a, isNew, err)
	}
	b, isNew, _ := s.Add("  sam lives in   SPRINGFIELD ", []string{"place"}, "Claude")
	if isNew || b.ID != a.ID || len(b.Tags) != 3 {
		t.Fatalf("duplicate saved twice: %+v", b)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", MaxText+1)} {
		if _, _, err := s.Add(bad, nil, ""); err == nil {
			t.Errorf("accepted %q", bad[:min(len(bad), 10)])
		}
	}
	if _, err := s.Update(a.ID, "", nil); err == nil {
		t.Error("empty update accepted")
	}
	if _, err := s.Update("m_x", "x", nil); err != ErrNotFound {
		t.Errorf("update unknown: %v", err)
	}
	u, _ := s.Update(a.ID, "Sam lives in Riverton", nil)
	if len(u.Tags) != 3 {
		t.Error("nil tags dropped the tags")
	}
	u, _ = s.Update(a.ID, "Sam lives in Riverton", []string{})
	if len(u.Tags) != 0 {
		t.Error("empty tags kept the tags")
	}

	// Another process (relay memory add) writes the file: this store sees it.
	other, _ := Open(dir)
	time.Sleep(10 * time.Millisecond)
	if _, _, err := other.Add("Prefers Go for CLIs", []string{"tech"}, "cli"); err != nil {
		t.Fatal(err)
	}
	if s.Len() != 2 {
		t.Fatalf("change from another process not seen: %d", s.Len())
	}
	if g, err := s.Get(a.ID); err != nil || g.Text != "Sam lives in Riverton" {
		t.Errorf("get: %+v %v", g, err)
	}
	if _, err := s.Get("m_x"); err != ErrNotFound {
		t.Error("get unknown")
	}
	if _, err := s.Forget(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Forget(a.ID); err != ErrNotFound {
		t.Error("forgot twice")
	}
	if st, _ := os.Stat(filepath.Join(dir, "memories.json")); st.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", st.Mode().Perm())
	}

	if err := os.WriteFile(filepath.Join(dir, "memories.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("opened a broken file")
	}
	if _, _, err := s.Add("x", nil, ""); err == nil {
		t.Error("wrote over a broken file")
	}
}

func TestStoreIsCapped(t *testing.T) {
	s, _ := Open(t.TempDir())
	s.mems = make([]Memory, MaxMemories)
	s.mod = time.Now().Add(time.Hour) // keep load from rereading the empty file
	if _, err := os.Stat(s.path); err == nil {
		t.Fatal("file should not exist yet")
	}
	s.path = filepath.Join(t.TempDir(), "memories.json")
	_ = os.WriteFile(s.path, []byte("[]"), 0o600)
	st, _ := os.Stat(s.path)
	s.mod = st.ModTime()
	s.mems = make([]Memory, MaxMemories)
	if _, _, err := s.Add("one more", nil, ""); err == nil || !strings.Contains(err.Error(), "full") {
		t.Errorf("not capped: %v", err)
	}
}

func TestSearch(t *testing.T) {
	s, _ := Open(t.TempDir())
	clock := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	for _, m := range []struct {
		text string
		tags []string
	}{
		{"Sam builds relay, a Go CLI for coding agents", []string{"relay"}},
		{"Ledgerline is a Node app on GitLab", []string{"projects"}},
		{"Sam prefers Go for command line tools", nil},
		{"Partner is Robin", []string{"people"}},
		{"The relay repo is example/relay on GitHub", []string{"relay", "repos"}},
	} {
		if _, _, err := s.Add(m.text, m.tags, "cli"); err != nil {
			t.Fatal(err)
		}
	}
	first := func(q Query) string {
		h := s.Search(q)
		if len(h) == 0 {
			return ""
		}
		return h[0].Text
	}
	if got := first(Query{Text: "Which repos hold relay?"}); !strings.Contains(got, "example/relay") {
		t.Errorf("repos: %q", got)
	}
	if got := first(Query{Text: "robin"}); got != "Partner is Robin" {
		t.Errorf("name: %q", got)
	}
	if got := first(Query{Text: "Go CLI"}); !strings.Contains(got, "relay, a Go CLI") {
		t.Errorf("phrase: %q", got)
	}
	if h := s.Search(Query{Text: "the and of"}); len(h) != 5 || h[0].Text != "The relay repo is example/relay on GitHub" {
		t.Errorf("stop words only should list the newest: %v", h)
	}
	if h := s.Search(Query{Text: "zebra"}); len(h) != 0 {
		t.Errorf("no match: %v", h)
	}
	if h := s.Search(Query{Tags: []string{"relay"}, Limit: 1}); len(h) != 1 || !strings.Contains(h[0].Text, "repo") {
		t.Errorf("tag filter, newest first: %v", h)
	}
	if h := s.Search(Query{Text: "people"}); len(h) != 1 {
		t.Errorf("tag words match: %v", h)
	}
	if h := s.Search(Query{Limit: 500}); len(h) != 5 {
		t.Errorf("limit: %d", len(h))
	}
}

func TestWords(t *testing.T) {
	got := strings.Join(words("What are Sam's repos? The class, the repos, CLIs!"), " ")
	if got != "sam repo class cli" {
		t.Errorf("%q", got)
	}
}

func TestAuthFile(t *testing.T) {
	dir := t.TempDir()
	a, err := OpenAuth(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if a.HasPassphrase() || a.CheckPassphrase("anything at all") {
		t.Fatal("no passphrase set yet")
	}
	if err := a.SetPassphrase("short"); err == nil {
		t.Error("short passphrase accepted")
	}
	p := NewPassphrase()
	if len(p) != 29 || strings.Count(p, "-") != 5 {
		t.Errorf("passphrase shape %q", p)
	}
	if err := a.SetPassphrase(p); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "auth.json"))
	if strings.Contains(string(b), p) {
		t.Fatal("passphrase stored in the clear")
	}
	again, _ := OpenAuth(dir, "")
	if !again.HasPassphrase() || !again.CheckPassphrase(p) || again.CheckPassphrase(p+"x") {
		t.Error("passphrase check")
	}

	tok, _ := a.Personal("codex")
	if strings.Contains(string(mustRead(t, dir)), tok) {
		t.Fatal("token stored in the clear")
	}
	if name, _, ok := again.Verify(tok); !ok || name != "codex" {
		t.Error("token from another process not seen")
	}
	c, _, _ := a.Register("ChatGPT", []string{"https://chatgpt.com/cb"}, false)
	if _, err := a.Issue(c); err != nil {
		t.Fatal(err)
	}
	ss := again.Sessions()
	if len(ss) != 2 {
		t.Errorf("sessions: %+v", ss)
	}
	n, _ := again.SignOutAll()
	if n != 3 {
		t.Errorf("signed out %d tokens", n)
	}
	if _, _, ok := a.Verify(tok); ok {
		t.Error("token works after sign-out")
	}
	if _, ok := a.Client(c.ID); ok {
		t.Error("client kept after sign-out")
	}

	// Expired tokens stop working and are pruned.
	tok, _ = a.Personal("old")
	a.now = func() time.Time { return time.Now().Add(PersonalTTL + time.Hour) }
	if _, _, ok := a.Verify(tok); ok {
		t.Error("expired token works")
	}
	_, _ = a.Personal("new")
	if len(a.f.Tokens) != 1 {
		t.Errorf("expired tokens not pruned: %d", len(a.f.Tokens))
	}

	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenAuth(dir, ""); err == nil {
		t.Error("opened a broken file")
	}
}

func TestIdleClientsArePruned(t *testing.T) {
	a, _ := OpenAuth(t.TempDir(), "x")
	var keep Client
	for i := range maxClients + 20 {
		c, _, err := a.Register("app", []string{"https://a.example/cb"}, true)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			keep = c
			_, _ = a.Issue(c)
		}
	}
	if len(a.f.Clients) > maxClients {
		t.Errorf("%d clients", len(a.f.Clients))
	}
	if _, ok := a.Client(keep.ID); !ok {
		t.Error("pruned a client that holds a token")
	}
}

func mustRead(t *testing.T, dir string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
