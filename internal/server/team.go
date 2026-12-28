// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chasehammett/relay/internal/redact"
	"github.com/chasehammett/relay/internal/team"
)

// teamMessage is a board message as the panel shows it.
type teamMessage struct {
	ID    int      `json:"id"`
	At    string   `json:"at"`
	From  string   `json:"from"`
	To    string   `json:"to,omitempty"`
	Kind  string   `json:"kind"`
	Text  string   `json:"text,omitempty"`
	Files []string `json:"files,omitempty"`
}

// teamFeed is the floor channel: the newest messages after ?since=ID, at most
// 200, and who holds which file right now.
func (s *Server) teamFeed(w http.ResponseWriter, r *http.Request) {
	b := s.F.Board()
	if b == nil {
		reply(w, map[string]any{"enabled": false, "messages": []any{}, "claims": map[string]string{}, "roster": []any{}})
		return
	}
	all, err := b.All()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	since, _ := strconv.Atoi(r.URL.Query().Get("since"))
	out := []teamMessage{}
	for _, m := range all {
		if m.ID > since && m.Kind != team.KindClaim && m.Kind != team.KindJoin {
			out = append(out, teamMessage{ID: m.ID, At: m.At.Format("2006-01-02T15:04:05Z07:00"), From: m.From, To: m.To,
				Kind: m.Kind, Text: m.Text, Files: m.Files})
		}
	}
	if len(out) > 200 {
		out = out[len(out)-200:]
	}
	roster := team.Roster(all)
	if roster == nil {
		roster = []team.Seat{}
	}
	reply(w, map[string]any{"enabled": true, "messages": out, "claims": team.Claims(all), "roster": roster})
}

// teamPost is you, on the floor channel: a note or an instruction every
// agent on the floor sees on its next turn.
func (s *Server) teamPost(w http.ResponseWriter, r *http.Request) {
	b := s.F.Board()
	if b == nil {
		fail(w, http.StatusConflict, errors.New(`the team channel is off; set "team": {"enabled": true} in relay.json`))
		return
	}
	var in struct {
		Text string `json:"text"`
		To   string `json:"to"`
		Kind string `json:"kind"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" {
		fail(w, http.StatusBadRequest, errors.New("say something"))
		return
	}
	if in.Kind == "" {
		in.Kind = team.KindNote
	}
	if in.Kind != team.KindNote && in.Kind != team.KindAnswer && in.Kind != team.KindQuestion {
		fail(w, http.StatusBadRequest, errors.New("you can post a note, a question or an answer"))
		return
	}
	if err := b.Post(team.Message{From: "human", To: strings.TrimSpace(in.To), Kind: in.Kind, Text: redact.String(in.Text)}); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, map[string]any{"ok": true})
}

// proofFile serves one evidence file a proof station kept. The file is
// opened through os.Root, so neither ".." nor a link can reach outside that
// visit's proof directory; only pictures, video and plain text are served,
// each with its own type and nosniff, never as a page.
func (s *Server) proofFile(w http.ResponseWriter, r *http.Request) {
	id, name, file := r.PathValue("id"), r.PathValue("name"), r.PathValue("file")
	if _, err := s.F.Store.Get(id); err != nil || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		fail(w, http.StatusNotFound, errors.New("no such proof"))
		return
	}
	root, err := os.OpenRoot(s.F.Store.ProofDir(id, name))
	if err != nil {
		fail(w, http.StatusNotFound, errors.New("no such proof"))
		return
	}
	defer func() { _ = root.Close() }()
	fi, err := root.Lstat(file)
	if err != nil || !fi.Mode().IsRegular() {
		fail(w, http.StatusNotFound, errors.New("no such file"))
		return
	}
	f, err := root.Open(file)
	if err != nil {
		fail(w, http.StatusNotFound, errors.New("no such file"))
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", proofType(file))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = io.Copy(w, io.LimitReader(f, 50<<20))
}

func proofType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	}
	return "text/plain; charset=utf-8"
}
