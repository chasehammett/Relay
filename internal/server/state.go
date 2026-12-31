// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/factory"
)

// The line's state, as the panel polls and streams it.

// AgentView is an agent as the panel shows it. Secrets are never sent:
// API keys live in the environment and only the variable's name is shown.
type AgentView struct {
	Name string `json:"name"`
	config.AgentSpec
}

type stateReply struct {
	Stopped bool              `json:"stopped"`
	Why     string            `json:"why,omitempty"`
	Held    string            `json:"held,omitempty"` // the daily budget is spent
	Items   []*factory.Item   `json:"items"`
	Factory *config.Factory   `json:"factory"`
	Agents  []AgentView       `json:"agents"`
	Roles   config.Roles      `json:"roles"`
	Stats   factory.Stats     `json:"stats"`
	Config  string            `json:"config_path"`
	Kinds   []string          `json:"kinds"`
	Books   map[string]string `json:"playbooks"` // stage -> resolved source
	Lint    []string          `json:"lint"`      // blueprint warnings
	Mermaid string            `json:"mermaid"`
	Now     time.Time         `json:"now"`
	// Schedules are the blueprint's recurring items and when each runs next.
	Schedules []factory.ScheduleStatus `json:"schedules"`
	// Desktop is true inside the desktop app, where the page asks relay to
	// open links and copy text (a frame cannot).
	Desktop bool `json:"desktop,omitempty"`
	// AutoFallback is resilience.auto_fallback.
	AutoFallback bool `json:"auto_fallback,omitempty"`
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	cfg, path := s.F.Config()
	stopped, why := s.F.Line()
	items := s.F.Store.List()
	var names []string
	books := map[string]string{}
	for _, st := range cfg.Factory.Stages {
		names = append(names, st.Name)
		if st.Kind == config.StageAgent || st.Kind == config.StageSplit {
			books[st.Name] = factory.ResolvePlaybook(st.Playbook, st.Name, cfg.Factory.PlaybooksDir, s.F.Repo).Source
		}
	}
	reply(w, stateReply{Stopped: stopped, Why: why, Held: s.F.Held(), Items: items, Factory: cfg.Factory, Agents: agentViews(cfg),
		Roles: cfg.Roles, Stats: factory.Compute(items, names), Config: path, Books: books, Now: time.Now(), Lint: cfg.Factory.Lint(), Mermaid: cfg.Factory.Mermaid(),
		Schedules: s.F.Schedules(), Desktop: s.Desktop, AutoFallback: cfg.Resilience.AutoFallback,
		Kinds: []string{config.StageAgent, config.StageSplit, config.StageRelay, config.StageGate, config.StageHuman, config.StagePublish}})
}

func agentViews(cfg *config.Config) []AgentView {
	out := []AgentView{}
	for _, n := range slices.Sorted(maps.Keys(cfg.Agents)) {
		a := cfg.Agents[n]
		a.Headers = redactHeaders(a.Headers)
		out = append(out, AgentView{Name: n, AgentSpec: a})
	}
	return out
}

// redactHeaders hides header values: they often carry keys.
func redactHeaders(h map[string]string) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := map[string]string{}
	for k := range h {
		out[k] = "(set)"
	}
	return out
}

// events streams item and line events as server-sent events.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	ch := s.F.Store.Subscribe()
	defer s.F.Store.Unsubscribe(ch)
	fmt.Fprint(w, ": connected\n\n")
	fl.Flush()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case e, ok := <-ch:
			if !ok {
				return
			}
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		}
	}
}
