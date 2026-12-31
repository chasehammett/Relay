// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/chasehammett/relay/internal/fileio"
	"net/http"
	"os"
	"strings"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/models"
	"github.com/chasehammett/relay/internal/trust"
)

// Editing relay.json from the panel: the blueprint, agents and roles. Every
// edit is validated before it is written, and the line picks it up at once.

// editConfig applies f to the config file's JSON, validates the result,
// writes it and hands it to the foreman. Nothing is written if it fails.
func (s *Server) editConfig(f func(raw map[string]json.RawMessage) error) (*config.Config, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	current, path := s.F.Config()
	if path == "" {
		return nil, errors.New("this factory was started without a config file, so it cannot be edited here")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	if err := f(raw); err != nil {
		return nil, err
	}
	out, err := models.MarshalConfig(raw)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Parse(out, dirOf(path))
	if err != nil {
		return nil, err
	}
	if cfg.Factory == nil {
		return nil, errors.New("the factory blueprint cannot be removed while the panel runs")
	}
	if current.Factory.TestProofIndex() >= 0 && cfg.Factory.TestProofIndex() < 0 {
		return nil, errors.New("the active Line's required test-proof gate cannot be removed")
	}
	if err := fileio.WriteAtomic(path, out, 0o644); err != nil {
		return nil, err
	}
	_ = trust.Record(path) // the operator's own edit
	return cfg, s.F.SetConfig(cfg)
}

func (s *Server) putFactory(w http.ResponseWriter, r *http.Request) {
	var bp config.Factory
	if err := decode(r, &bp); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.respondConfig(w, func(raw map[string]json.RawMessage) error {
		b, err := json.Marshal(bp)
		raw["factory"] = b
		return err
	})
}

func (s *Server) putAgent(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var spec config.AgentSpec
	if err := decode(r, &spec); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if name == "" || strings.ContainsAny(name, " /\\") {
		fail(w, http.StatusBadRequest, errors.New("agent names may not contain spaces or slashes"))
		return
	}
	s.respondConfig(w, func(raw map[string]json.RawMessage) error {
		agents := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw["agents"], &agents); err != nil {
			return err
		}
		if old, ok := agents[name]; ok {
			// The panel never sees header values; keep the stored ones
			// when the edit sends the "(set)" placeholders back.
			var prev config.AgentSpec
			_ = json.Unmarshal(old, &prev)
			for k, v := range spec.Headers {
				if v == "(set)" {
					spec.Headers[k] = prev.Headers[k]
				}
			}
		}
		b, err := json.Marshal(spec)
		agents[name] = b
		raw["agents"], _ = json.Marshal(agents)
		return err
	})
}

func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.respondConfig(w, func(raw map[string]json.RawMessage) error {
		agents := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw["agents"], &agents); err != nil {
			return err
		}
		if _, ok := agents[name]; !ok {
			return fmt.Errorf("no agent named %s", name)
		}
		delete(agents, name)
		raw["agents"], _ = json.Marshal(agents)
		return nil
	})
}

func (s *Server) putRoles(w http.ResponseWriter, r *http.Request) {
	var roles config.Roles
	if err := decode(r, &roles); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.respondConfig(w, func(raw map[string]json.RawMessage) error {
		b, err := json.Marshal(roles)
		raw["roles"] = b
		return err
	})
}

func (s *Server) respondConfig(w http.ResponseWriter, f func(map[string]json.RawMessage) error) {
	cfg, err := s.editConfig(f)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, map[string]any{"factory": cfg.Factory, "agents": agentViews(cfg), "roles": cfg.Roles})
}

// putAutoFallback turns resilience.auto_fallback on or off.
func (s *Server) putAutoFallback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On bool `json:"on"`
	}
	if err := decode(r, &body); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.respondConfig(w, func(raw map[string]json.RawMessage) error {
		res := map[string]json.RawMessage{}
		if b := raw["resilience"]; b != nil {
			if err := json.Unmarshal(b, &res); err != nil {
				return err
			}
		}
		if body.On {
			res["auto_fallback"] = json.RawMessage("true")
		} else {
			delete(res, "auto_fallback")
		}
		if len(res) == 0 {
			delete(raw, "resilience")
			return nil
		}
		b, err := json.Marshal(res)
		raw["resilience"] = b
		return err
	})
}
