// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/chasehammett/relay/internal/factory"
)

// Work items: adding one, reading one and its artifacts, deciding on it, and
// starting or stopping the line.

func (s *Server) addItem(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	it, err := s.F.Add(in.Title, in.Description)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, it)
}

type itemReply struct {
	*factory.Item
	Files []string `json:"files"`
}

func (s *Server) getItem(w http.ResponseWriter, r *http.Request) {
	it, err := s.F.Store.Get(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	var files []string
	entries, _ := os.ReadDir(s.F.Store.ItemDir(it.ID))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			files = append(files, e.Name())
		}
	}
	reply(w, itemReply{it, files})
}

func (s *Server) artifact(w http.ResponseWriter, r *http.Request) {
	text, err := s.F.Store.ReadArtifact(r.PathValue("id"), r.PathValue("name"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, text)
}

func (s *Server) itemAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
	}
	var it *factory.Item
	var err error
	switch r.PathValue("action") {
	case "approve":
		it, err = s.F.Decide(id, true, in.Note)
	case "reject":
		it, err = s.F.Decide(id, false, in.Note)
	case "retry":
		it, err = s.F.Retry(id)
	case "cancel":
		it, err = s.F.Cancel(id)
	default:
		fail(w, http.StatusNotFound, errors.New("unknown action"))
		return
	}
	if errors.Is(err, factory.ErrNotFound) {
		fail(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	reply(w, it)
}

func (s *Server) line(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("action") {
	case "stop":
		s.F.Stop("stopped from the control panel")
	case "start":
		s.F.Start()
	default:
		fail(w, http.StatusNotFound, errors.New("unknown action"))
		return
	}
	stopped, why := s.F.Line()
	reply(w, map[string]any{"stopped": stopped, "why": why})
}
