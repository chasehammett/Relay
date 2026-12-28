// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"net/http"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/models"
)

// Setting up open-weight models from the panel: what this machine can run,
// and writing the config for it.

type hardwareReply struct {
	Hardware    models.Hardware `json:"hardware"`
	Description string          `json:"description"`
	Plan        *models.Plan    `json:"plan,omitempty"`
	PlanError   string          `json:"plan_error,omitempty"`
	Catalog     []models.Model  `json:"catalog"`
}

func (s *Server) detect(ctx context.Context) models.Hardware {
	if s.Detect != nil {
		return s.Detect(ctx)
	}
	return models.Detect(ctx, nil)
}

func (s *Server) hardware(w http.ResponseWriter, r *http.Request) {
	hw := s.detect(r.Context())
	q := r.URL.Query()
	out := hardwareReply{Hardware: hw, Description: hw.Describe(), Catalog: models.Catalog}
	p, err := models.Choose(hw, models.Options{Backend: q.Get("backend"), Small: q.Get("small"), Big: q.Get("big"), Host: q.Get("host")})
	if err != nil {
		out.PlanError = err.Error()
	} else {
		out.Plan = &p
	}
	reply(w, out)
}

// setup writes the serving files and merges the plan's agents into the
// config. It does not start any server: the reply lists the commands.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var o models.Options
	if err := decode(r, &o); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	p, err := models.Choose(s.detect(r.Context()), o)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.cfgMu.Lock()
	_, path := s.F.Config()
	wrote, err := models.Apply(p, s.F.Repo, path, nil, false)
	s.cfgMu.Unlock()
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	cfg, err := config.Load(path)
	if err == nil {
		err = s.F.SetConfig(cfg)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, map[string]any{"plan": p, "wrote": wrote})
}
