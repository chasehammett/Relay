// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/chasehammett/relay/internal/connect"
)

// The Models page's Connections: sign in to plans and AWS, and save API
// keys (checked first). Keys go to the key file, never into a reply.

func (s *Server) listConnections(w http.ResponseWriter, r *http.Request) {
	reply(w, map[string]any{"connections": connect.List(r.Context())})
}

func findProvider(w http.ResponseWriter, r *http.Request) (connect.Provider, bool) {
	p, err := connect.Find(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return p, false
	}
	return p, true
}

func (s *Server) saveConnectionKey(w http.ResponseWriter, r *http.Request) {
	p, ok := findProvider(w, r)
	if !ok {
		return
	}
	var body struct {
		Key string `json:"key"`
	}
	if err := decode(r, &body); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	models, err := connect.SaveKey(r.Context(), p, body.Key)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, map[string]any{"status": connect.Check(r.Context(), p), "models": models})
}

func (s *Server) forgetConnectionKey(w http.ResponseWriter, r *http.Request) {
	p, ok := findProvider(w, r)
	if !ok {
		return
	}
	if err := connect.Forget(p); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, connect.Check(r.Context(), p))
}

func (s *Server) connectionModels(w http.ResponseWriter, r *http.Request) {
	p, ok := findProvider(w, r)
	if !ok {
		return
	}
	models, err := connect.Models(r.Context(), p, "")
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, map[string]any{"models": models})
}

// signIns are sign-in commands still waiting for the browser.
var signIns = struct {
	sync.Mutex
	running map[string]bool
}{running: map[string]bool{}}

var urlRe = regexp.MustCompile(`https://[^\s"'<>]+`)

// lockedBuffer collects a command's output while it runs.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.b.Len() > 64<<10 {
		return len(p), nil
	}
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// startSignIn runs the provider's sign-in command in the background. It
// opens the browser itself; the reply carries any sign-in link it printed,
// for when no browser opens. A command that asks questions (aws configure
// sso, the first time) is handed back to run in a terminal.
func (s *Server) startSignIn(w http.ResponseWriter, r *http.Request) {
	p, ok := findProvider(w, r)
	if !ok {
		return
	}
	cmd, err := connect.LoginCommand(p)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	shown := strings.Join(append([]string{baseName(cmd[0])}, cmd[1:]...), " ")
	if connect.NeedsTerminal(cmd) {
		reply(w, map[string]any{"terminal": shown, "then": "aws sso login"})
		return
	}
	signIns.Lock()
	if signIns.running[p.ID] {
		signIns.Unlock()
		reply(w, map[string]any{"started": true, "note": "sign-in already open; finish it in the browser"})
		return
	}
	signIns.running[p.ID] = true
	signIns.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	out := &lockedBuffer{}
	c.Stdout, c.Stderr = out, out
	if err := c.Start(); err != nil {
		cancel()
		signIns.Lock()
		delete(signIns.running, p.ID)
		signIns.Unlock()
		fail(w, http.StatusInternalServerError, err)
		return
	}
	done := make(chan error, 1)
	go func() {
		done <- c.Wait()
		cancel()
		signIns.Lock()
		delete(signIns.running, p.ID)
		signIns.Unlock()
	}()
	select { // most CLIs print their link within a second or two
	case err := <-done:
		res := map[string]any{"started": true, "finished": true, "output": tail(out.String())}
		if err != nil {
			res["error"] = errors.New("sign-in stopped: run " + shown + " in a terminal").Error()
		}
		reply(w, res)
		return
	case <-time.After(3 * time.Second):
	}
	reply(w, map[string]any{"started": true, "url": urlRe.FindString(out.String()), "command": shown})
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func tail(s string) string {
	if len(s) > 2000 {
		s = s[len(s)-2000:]
	}
	return s
}

// useConnection adds (or replaces) an agent for a model on a connected
// provider, so roles and stations can pick it.
func (s *Server) useConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := findProvider(w, r)
	if !ok {
		return
	}
	var body struct {
		Model string `json:"model"`
		Name  string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	spec, err := connect.Agent(r.Context(), p, strings.TrimSpace(body.Model))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = connect.AgentName(p)
	}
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
