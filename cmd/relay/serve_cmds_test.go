// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func freePort(t *testing.T, host string) string {
	t.Helper()
	ln, err := net.Listen("tcp", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// relay serve starts the line and the panel, answers on its address, and
// stops cleanly when cancelled; off loopback it makes up a token.
func TestServeCommand(t *testing.T) {
	repo, cfg := demoLine(t)
	for _, host := range []string{"127.0.0.1", "0.0.0.0"} {
		addr := freePort(t, host)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := quiet(t, func() error { return cmdServe(ctx, []string{"-c", cfg, "-C", repo, "-addr", addr}) })
			done <- err
		}()
		port := addr[strings.LastIndex(addr, ":"):]
		var code int
		for i := 0; i < 100 && code == 0; i++ {
			time.Sleep(50 * time.Millisecond)
			if resp, err := http.Get(fmt.Sprintf("http://127.0.0.1%s/api/state", port)); err == nil {
				code = resp.StatusCode
				resp.Body.Close()
			}
		}
		want := http.StatusOK
		if host != "127.0.0.1" {
			want = http.StatusUnauthorized // a token was generated
		}
		if code != want {
			t.Errorf("%s: /api/state answered %d, want %d", host, code, want)
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("%s: serve returned %v", host, err)
		}
	}
	if _, err := quiet(t, func() error {
		return cmdServe(context.Background(), []string{"-c", cfg, "-C", repo, "-addr", "not-an-address"})
	}); err == nil {
		t.Error("a bad -addr should fail")
	}
	untrusted := filepath.Join(t.TempDir(), "relay.json")
	b, _ := os.ReadFile(cfg)
	os.WriteFile(untrusted, b, 0o644)
	t.Setenv("RELAY_TRUST", "")
	if _, err := quiet(t, func() error { return cmdServe(context.Background(), []string{"-c", untrusted, "-C", repo}) }); err == nil {
		t.Error("serve ran an untrusted config")
	}
}

func TestSetupCommand(t *testing.T) {
	ctx := context.Background()
	if out, err := quiet(t, func() error { return cmdSetup(ctx, []string{"-list"}) }); err != nil || !strings.Contains(out, "OLLAMA") {
		t.Fatalf("setup -list: %v\n%s", err, out)
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, "relay.json")
	if out, err := quiet(t, func() error { return cmdSetup(ctx, []string{"-backend", "ollama", "-c", cfg, "-C", dir}) }); err != nil || !strings.Contains(out, "nothing written") {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if out, err := quiet(t, func() error { return cmdSetup(ctx, []string{"-backend", "ollama", "-c", cfg, "-C", dir, "-write"}) }); err != nil || !strings.Contains(out, "wrote") {
		t.Fatalf("setup -write: %v\n%s", err, out)
	}
	if _, err := quiet(t, func() error { return cmdSetup(ctx, []string{"-backend", "nonsense", "-c", cfg}) }); err == nil {
		t.Error("an unknown backend should fail")
	}
}
