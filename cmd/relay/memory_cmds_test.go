// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func mem(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := cmdMemoryTo(context.Background(), args, &out)
	return out.String(), err
}

func mustMem(t *testing.T, args ...string) string {
	t.Helper()
	out, err := mem(t, args...)
	if err != nil {
		t.Fatalf("relay memory %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func TestMemoryCommands(t *testing.T) {
	t.Setenv("RELAY_MEMORY_DIR", t.TempDir())
	if out := mustMem(t); !strings.Contains(out, "relay memory serve") {
		t.Error("no usage")
	}
	if _, err := mem(t, "bogus"); err == nil {
		t.Error("unknown subcommand accepted")
	}

	out := mustMem(t, "init")
	if !regexp.MustCompile(`\n    [a-z2-7]{4}(-[a-z2-7]{4}){5}\n`).MatchString(out) {
		t.Errorf("init did not print a passphrase:\n%s", out)
	}
	if _, err := mem(t, "init"); err == nil {
		t.Error("init twice without -reset")
	}
	mustMem(t, "init", "-reset")

	if out := mustMem(t, "add", "-tags", "relay, go", "Prefers Go for CLIs"); !strings.HasPrefix(out, "remembered m_") {
		t.Errorf("add: %s", out)
	}
	if out := mustMem(t, "add", "prefers go for CLIs"); !strings.HasPrefix(out, "already remembered") {
		t.Errorf("add duplicate: %s", out)
	}
	if _, err := mem(t, "add"); err == nil {
		t.Error("empty add accepted")
	}

	notes := filepath.Join(t.TempDir(), "notes.md")
	_ = os.WriteFile(notes, []byte("---\nname: profile\ndescription: x\n---\n# Heading\n\n- [stated] Lives on an island\n1. Uses Codex\n  a wrapped paragraph line\nplain line\n- "+strings.Repeat("x", 2100)+"\n"), 0o600)
	if out := mustMem(t, "import", notes); !strings.Contains(out, "imported 3, already had 0, skipped 1") {
		t.Errorf("import: %s", out)
	}
	if _, err := mem(t, "import"); err == nil {
		t.Error("import without a file")
	}

	out = mustMem(t, "search", "island")
	if !strings.Contains(out, "Lives on an island  (import,") {
		t.Errorf("search: %s", out)
	}
	if out := mustMem(t, "search", "zebra"); !strings.Contains(out, "nothing found (4 memories)") {
		t.Errorf("search none: %s", out)
	}
	if out := mustMem(t, "list", "-tags", "go"); !strings.Contains(out, "#relay #go  (cli,") {
		t.Errorf("list by tag: %s", out)
	}
	var hits []struct{ ID string }
	if err := json.Unmarshal([]byte(mustMem(t, "search", "-json", "codex")), &hits); err != nil || len(hits) != 1 {
		t.Fatalf("search -json: %v %v", hits, err)
	}
	if out := mustMem(t, "forget", hits[0].ID); !strings.Contains(out, "forgot "+hits[0].ID+": Uses Codex") {
		t.Errorf("forget: %s", out)
	}
	if _, err := mem(t, "forget", hits[0].ID); err == nil {
		t.Error("forgot twice")
	}
	if _, err := mem(t, "forget"); err == nil {
		t.Error("forget without an id")
	}
	var all []map[string]any
	if err := json.Unmarshal([]byte(mustMem(t, "export")), &all); err != nil || len(all) != 3 {
		t.Errorf("export: %d %v", len(all), err)
	}

	if out := mustMem(t, "apps"); !strings.Contains(out, "no apps signed in") {
		t.Errorf("apps: %s", out)
	}
	if _, err := mem(t, "token"); err == nil {
		t.Error("token without -name")
	}
	if out := mustMem(t, "token", "-name", "codex-laptop"); !strings.Contains(out, "rmp_") {
		t.Errorf("token: %s", out)
	}
	if out := mustMem(t, "apps"); !strings.Contains(out, "codex-laptop") || !strings.Contains(out, "personal") {
		t.Errorf("apps after token: %s", out)
	}
	if out := mustMem(t, "signout"); !strings.Contains(out, "revoked 1 tokens") {
		t.Errorf("signout: %s", out)
	}
}

func TestMemoryConnect(t *testing.T) {
	out := mustMem(t, "connect", "-url", "https://mem.example.com/")
	for _, want := range []string{"Connector address:  https://mem.example.com/mcp", "Claude", "ChatGPT", "Grok", "Gemini", "codex mcp add memory -- relay memory mcp"} {
		if !strings.Contains(out, want) {
			t.Errorf("connect lacks %q", want)
		}
	}
	if out := mustMem(t, "connect"); !strings.Contains(out, "https://YOUR-ADDRESS/mcp") {
		t.Error("connect without -url")
	}
	if _, err := mem(t, "connect", "-url", "https://mem.example.com/mcp"); err == nil {
		t.Error("accepted a URL with /mcp")
	}
}

func TestBaseURL(t *testing.T) {
	for _, c := range []struct{ public, addr, want string }{
		{"", "127.0.0.1:8787", "http://127.0.0.1:8787"},
		{"", ":10000", "http://localhost:10000"},
		{"https://m.example.com/", "", "https://m.example.com"},
	} {
		if got, err := baseURL(c.public, c.addr); err != nil || got != c.want {
			t.Errorf("%q %q: %q %v", c.public, c.addr, got, err)
		}
	}
	for _, bad := range []string{"m.example.com", "ftp://m.example.com", "https://m.example.com/x"} {
		if _, err := baseURL(bad, ""); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := baseURL("", "nonsense"); err == nil {
		t.Error("accepted a bad listen address")
	}
	t.Setenv("RELAY_MEMORY_URL", "")
	t.Setenv("RENDER_EXTERNAL_URL", "https://relay-memory.onrender.com")
	if publicURL() != "https://relay-memory.onrender.com" {
		t.Error("RENDER_EXTERNAL_URL ignored")
	}
	t.Setenv("RELAY_MEMORY_URL", "https://m.example.com")
	if publicURL() != "https://m.example.com" {
		t.Error("RELAY_MEMORY_URL does not come first")
	}
	t.Setenv("PORT", "10000")
	if serveAddr() != ":10000" {
		t.Error("PORT ignored")
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestMemoryServeWithTunnel serves through a stand-in cloudflared that
// prints a quick-tunnel address, and checks the server hands it out.
func TestMemoryServeWithTunnel(t *testing.T) {
	t.Setenv("RELAY_MEMORY_DIR", t.TempDir())
	if _, err := mem(t, "serve", "-addr", "127.0.0.1:0"); err == nil || !strings.Contains(err.Error(), "relay memory init") {
		t.Errorf("served without a passphrase: %v", err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\necho 'INF |  https://quiet-river-1234.trycloudflare.com  |' >&2\nsleep 30\n"
	if err := os.WriteFile(filepath.Join(bin, "cloudflared"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("RELAY_MEMORY_PASSPHRASE", "a passphrase from the environment")

	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuf{}
	done := make(chan error, 1)
	go func() { done <- cmdMemoryTo(ctx, []string{"serve", "-addr", "127.0.0.1:0", "-tunnel"}, out) }()
	listen := regexp.MustCompile(`listening on (\S+), apps connect to https://quiet-river-1234\.trycloudflare\.com/mcp`)
	var addr string
	for range 100 {
		if m := listen.FindStringSubmatch(out.String()); m != nil {
			addr = m[1]
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if addr == "" {
		cancel()
		t.Fatalf("no tunnel address:\n%s", out.String())
	}
	var meta map[string]any
	res, err := http.Get("http://" + addr + "/.well-known/oauth-protected-resource")
	if err == nil {
		_ = json.NewDecoder(res.Body).Decode(&meta)
		res.Body.Close()
	}
	if meta["resource"] != "https://quiet-river-1234.trycloudflare.com/mcp" {
		t.Errorf("metadata: %v %v", meta, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}

	t.Setenv("PATH", t.TempDir())
	if _, err := mem(t, "serve", "-addr", "127.0.0.1:0", "-tunnel"); err == nil || !strings.Contains(err.Error(), "needs cloudflared") {
		t.Errorf("tunnel without cloudflared: %v", err)
	}
}
