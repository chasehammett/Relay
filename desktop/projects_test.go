// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/factory"
)

func TestProjectTabsKeepSeparateLines(t *testing.T) {
	p := newProjectSessions([]string{"alpha", "beta", "alpha", ""})
	if !slices.Equal(p.paths, []string{"alpha", "beta"}) {
		t.Fatalf("restored tabs: %v", p.paths)
	}
	for _, tab := range p.tabs() {
		if tab.URL != "" {
			t.Fatalf("saved project started automatically: %v", tab)
		}
	}
	p.lines["alpha"] = &projectLine{state: "a", url: "alpha-panel"}
	p.lines["beta"] = &projectLine{state: "b", url: "beta-panel"}
	if tabs := p.tabs(); tabs[0].URL != "alpha-panel" || tabs[1].URL != "beta-panel" {
		t.Fatalf("panel URL crossed projects: %v", tabs)
	}
	if other := p.conflictingCheckout("alpha-worktree", "a"); other != "alpha" {
		t.Fatalf("second Line would acquire the same store: %q", other)
	}
	if other := p.conflictingCheckout("alpha", "a"); other != "" {
		t.Fatalf("opening the same tab should reuse it: %q", other)
	}
	if stopped := p.remove("alpha"); stopped == nil || stopped.url != "alpha-panel" {
		t.Fatalf("closed the wrong Line: %v", stopped)
	}
	if tabs := p.tabs(); len(tabs) != 1 || tabs[0].URL != "beta-panel" {
		t.Fatalf("closing alpha affected beta: %v", tabs)
	}
}

func TestLiveProjectPanelsScopeTokensAndStayIndependent(t *testing.T) {
	a, aURL, aConfig := testProjectPanel(t)
	_, bURL, bConfig := testProjectPanel(t)
	if aURL.Host == bURL.Host || aURL.Fragment == bURL.Fragment {
		t.Fatal("live panels reused an address or token")
	}

	checkProjectState(t, aURL, aURL, http.StatusOK, aConfig)
	checkProjectState(t, bURL, aURL, http.StatusUnauthorized, "")
	checkProjectState(t, bURL, bURL, http.StatusOK, bConfig)

	a.stop()
	<-a.done
	checkProjectState(t, bURL, bURL, http.StatusOK, bConfig)
}

func testProjectPanel(t *testing.T) (*projectLine, *url.URL, string) {
	t.Helper()
	root := t.TempDir()
	store, err := factory.OpenStore(filepath.Join(root, "store"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Factory: &config.Factory{}}
	cfgPath := filepath.Join(root, "relay.json")
	foreman, err := factory.NewForeman(root, cfg, cfgPath, store, func(*config.Config) *config.Builder { return nil })
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	line, err := startProjectLine(context.Background(), foreman)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { line.stop(); <-line.done })
	panelURL, err := url.Parse(line.url)
	if err != nil {
		t.Fatal(err)
	}
	return line, panelURL, cfgPath
}

func checkProjectState(t *testing.T, dest, credential *url.URL, wantStatus int, wantConfig string) {
	t.Helper()
	req, err := http.NewRequest("GET", "http://"+dest.Host+"/api/state", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+credential.Fragment[len("token="):])
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != wantStatus {
		t.Fatalf("status = %d, want %d", resp.StatusCode, wantStatus)
	}
	if wantConfig == "" {
		return
	}
	var state struct {
		Config string `json:"config_path"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	if state.Config != wantConfig {
		t.Fatalf("config = %q, want %q", state.Config, wantConfig)
	}
}
