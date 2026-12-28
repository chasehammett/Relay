// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"net/http"

	"github.com/chasehammett/relay/internal/factory"
)

func (s *Server) draftDispatch(w http.ResponseWriter, r *http.Request) {
	var brief factory.Brief
	if err := decode(r, &brief); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	plan, err := s.F.DraftPlan(r.Context(), brief)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, plan)
}

func (s *Server) sendDispatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		factory.Brief
		ID string `json:"id"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	it, err := s.F.Dispatch(r.Context(), in.ID, in.Brief)
	if err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	reply(w, it)
}
