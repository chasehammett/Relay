// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package server is relay's control panel: a JSON API over the factory and
// an embedded web UI. relay serve and relay desktop both use it.
//
// Security model: the panel binds to loopback by default. Binding anywhere
// else (a VPS) requires a token; every /api call must carry it as a Bearer
// header. The UI keeps the token in sessionStorage and sends it as a header,
// never a cookie, so other sites cannot ride on it (no CSRF surface).
package server

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"github.com/chasehammett/relay/internal/localmodels"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/forge"
	"github.com/chasehammett/relay/internal/models"
)

//go:embed ui
var uiFiles embed.FS

// Server serves the panel for one factory.
type Server struct {
	F       *factory.Foreman
	Token   string // required on /api when set
	Desktop bool   // allow the native app shell to frame a token-protected loopback panel
	// Models is where local model profiles live; nil means the user's
	// (~/.relay/models). Tests set their own.
	Models *localmodels.Store
	// Detect inspects the machine for the models page; tests replace it.
	Detect func(context.Context) models.Hardware

	// Forge opens the repository's host; tests replace it.
	Forge func(context.Context) (*forge.Client, error)

	cfgMu    sync.Mutex // serialises config edits
	verifyMu sync.Mutex // one verification at a time (verification.go)

	conOnce sync.Once
	con     *consoles
}

// Handler returns the panel's routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	ui, _ := fs.Sub(uiFiles, "ui")
	mux.Handle("/", http.FileServerFS(ui))

	api := http.NewServeMux()
	api.HandleFunc("GET /api/state", s.state)
	api.HandleFunc("GET /api/events", s.events)
	api.HandleFunc("POST /api/items", s.addItem)
	api.HandleFunc("POST /api/orchestrator/draft", s.draftDispatch)
	api.HandleFunc("POST /api/orchestrator/send", s.sendDispatch)
	api.HandleFunc("GET /api/items/{id}", s.getItem)
	api.HandleFunc("GET /api/items/{id}/artifacts/{name}", s.artifact)
	api.HandleFunc("POST /api/items/{id}/{action}", s.itemAction)
	api.HandleFunc("POST /api/line/{action}", s.line)
	api.HandleFunc("PUT /api/config/factory", s.putFactory)
	api.HandleFunc("PUT /api/config/agents/{name}", s.putAgent)
	api.HandleFunc("DELETE /api/config/agents/{name}", s.deleteAgent)
	api.HandleFunc("PUT /api/config/roles", s.putRoles)
	api.HandleFunc("PUT /api/config/auto-fallback", s.putAutoFallback)
	api.HandleFunc("GET /api/local-models", s.listLocalModels)
	api.HandleFunc("GET /api/local-models/scan", s.scanLocalModels)
	api.HandleFunc("POST /api/local-models", s.addLocalModel)
	api.HandleFunc("POST /api/local-models/{name}/start", s.startLocalModel)
	api.HandleFunc("POST /api/local-models/{name}/stop", s.stopLocalModel)
	api.HandleFunc("POST /api/local-models/{name}/use", s.useLocalModel)
	api.HandleFunc("POST /api/open", s.openLink)
	api.HandleFunc("POST /api/clipboard", s.copyToClipboard)
	api.HandleFunc("GET /api/connections", s.listConnections)
	api.HandleFunc("POST /api/connections/{id}/key", s.saveConnectionKey)
	api.HandleFunc("DELETE /api/connections/{id}/key", s.forgetConnectionKey)
	api.HandleFunc("GET /api/connections/{id}/models", s.connectionModels)
	api.HandleFunc("POST /api/connections/{id}/signin", s.startSignIn)
	api.HandleFunc("POST /api/connections/{id}/use", s.useConnection)
	api.HandleFunc("GET /api/items/{id}/diff", s.itemDiff)
	api.HandleFunc("GET /api/items/{id}/activity", s.itemActivity)
	api.HandleFunc("GET /api/items/{id}/verification", s.itemVerification)
	api.HandleFunc("POST /api/items/{id}/verification/{kind}", s.itemVerification)
	api.HandleFunc("GET /api/activity", func(w http.ResponseWriter, _ *http.Request) { reply(w, s.F.Store.Recent(120)) })
	api.HandleFunc("GET /api/console", s.listConsoles)
	api.HandleFunc("POST /api/console", s.startConsole)
	api.HandleFunc("GET /api/console/{id}", s.getConsole)
	api.HandleFunc("POST /api/console/{id}/stop", s.stopConsole)
	api.HandleFunc("GET /api/tree", s.tree)
	api.HandleFunc("GET /api/file", s.file)
	api.HandleFunc("GET /api/graph", s.graph)
	api.HandleFunc("GET /api/lessons", s.lessons)
	api.HandleFunc("GET /api/team", s.teamFeed)
	api.HandleFunc("POST /api/team", s.teamPost)
	api.HandleFunc("GET /api/items/{id}/proof/{name}/{file...}", s.proofFile)
	api.HandleFunc("GET /api/search", s.search)
	api.HandleFunc("GET /api/tags", s.tags)
	api.HandleFunc("GET /api/hardware", s.hardware)
	api.HandleFunc("POST /api/setup", s.setup)
	api.HandleFunc("POST /api/setup/cli/{name}", s.addCLILogin)
	api.HandleFunc("GET /api/skills", s.listSkills)
	api.HandleFunc("GET /api/skill", s.getSkill)
	api.HandleFunc("GET /api/forge", s.forgeStatus)
	api.HandleFunc("POST /api/forge/import", s.forgeImport)
	api.HandleFunc("POST /api/items/{id}/change", s.openChange)
	api.HandleFunc("GET /api/workflows", s.workflows)
	api.HandleFunc("POST /api/workflows", s.addWorkflow)
	api.HandleFunc("POST /api/workflows/ci", s.writeCI)
	mux.Handle("/api/", s.auth(api))
	return headers(mux, s.Desktop && s.Token != "")
}

func headers(h http.Handler, desktop bool) http.Handler {
	ancestors := "'none'"
	if desktop {
		ancestors = "wails://wails http://wails.localhost"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data: blob:; connect-src 'self'; frame-ancestors "+ancestors)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) auth(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Token != "" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
				fail(w, http.StatusUnauthorized, errors.New("a valid token is required"))
				return
			}
		} else if err := localCaller(r); err != nil {
			fail(w, http.StatusForbidden, err)
			return
		}
		// Every write needs this header, even one without a body: another site
		// cannot send it without asking first, and relay never says yes.
		if r.Method != http.MethodGet && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fail(w, http.StatusUnsupportedMediaType, errors.New("send JSON"))
			return
		}
		h.ServeHTTP(w, r)
	})
}

// localCaller guards a panel that has no token. The Host must be this
// machine's own name, so a site that points its domain at 127.0.0.1 is
// refused, and a write must not come from another site's page.
func localCaller(r *http.Request) error {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
		return errors.New("without a token the panel only answers on localhost; start it with -token to use another name")
	}
	if r.Method == http.MethodGet {
		return nil
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return errors.New("this request came from another site")
	}
	if o := r.Header.Get("Origin"); o != "" {
		if u, err := url.Parse(o); err != nil || !strings.EqualFold(u.Host, r.Host) {
			return errors.New("this request came from another site")
		}
	}
	return nil
}
