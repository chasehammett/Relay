// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/localmodels"
)

// The Models page's local models: the profiles relay can run, what is on
// this machine, and starting, stopping and using them.

func (s *Server) models() *localmodels.Store {
	if s.Models != nil {
		return s.Models
	}
	return localmodels.Open("")
}

func (s *Server) listLocalModels(w http.ResponseWriter, r *http.Request) {
	list, err := s.models().List(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if list == nil {
		list = []localmodels.Status{}
	}
	reply(w, map[string]any{"models": list})
}

func (s *Server) scanLocalModels(w http.ResponseWriter, r *http.Request) {
	reply(w, s.models().Scan(r.Context(), nil))
}

func (s *Server) addLocalModel(w http.ResponseWriter, r *http.Request) {
	var p localmodels.Profile
	if err := decode(r, &p); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	p.Command = nil // the page adds llama-server profiles; a whole command line is for the CLI
	if p.Port == 0 {
		p.Port = 8080
	}
	if err := s.models().Add(p); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.listLocalModels(w, r)
}

// startLocalModel launches the server and returns at once: loading a model
// can take a minute, and the page shows "starting" until it is ready.
func (s *Server) startLocalModel(w http.ResponseWriter, r *http.Request) {
	st, err := s.models().Start(r.Context(), r.PathValue("name"), 1500*time.Millisecond)
	if err != nil && st.State != localmodels.Starting {
		code := http.StatusBadRequest
		if errors.Is(err, localmodels.ErrUnknown) {
			code = http.StatusNotFound
		}
		fail(w, code, err)
		return
	}
	reply(w, st)
}

func (s *Server) stopLocalModel(w http.ResponseWriter, r *http.Request) {
	if _, err := s.models().Stop(r.Context(), r.PathValue("name")); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.listLocalModels(w, r)
}

// useLocalModel adds (or replaces) an agent that runs the model, named
// after it, so roles and stations can pick it.
func (s *Server) useLocalModel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p, err := s.models().Get(name)
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	spec := config.AgentSpec{Type: "openai", Serve: name, AllowShell: true, ContextTokens: p.Ctx, MaxTokens: int32(localmodels.MaxTokens(p.Ctx)), MaxTurns: 80, TimeoutMinutes: 30, MaxConcurrency: 1}
	s.respondConfig(w, func(raw map[string]json.RawMessage) error {
		agents := map[string]json.RawMessage{}
		if b := raw["agents"]; b != nil {
			if err := json.Unmarshal(b, &agents); err != nil {
				return err
			}
		}
		b, err := json.Marshal(spec)
		if err != nil {
			return err
		}
		agents[name] = b
		out, err := json.Marshal(agents)
		raw["agents"] = out
		return err
	})
}
