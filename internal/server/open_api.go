// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"errors"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
)

// The desktop app shows each project's page in a frame, which can neither
// open the browser nor reach the clipboard. These two do it for the page,
// on this machine, and only in the desktop app.

// Hooks for tests.
var (
	openBrowser = func(u string) error {
		switch runtime.GOOS {
		case "darwin":
			return exec.Command("open", u).Start()
		case "windows":
			return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
		}
		return exec.Command("xdg-open", u).Start()
	}
	copyText = func(text string) error {
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("pbcopy")
		case "windows":
			cmd = exec.Command("clip")
		default:
			cmd = exec.Command("xclip", "-selection", "clipboard")
		}
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	}
)

func (s *Server) desktopOnly(w http.ResponseWriter) bool {
	if !s.Desktop {
		fail(w, http.StatusNotFound, errors.New("only the desktop app opens links and copies for the page"))
		return false
	}
	return true
}

// openLink opens a web address (https or http only) in the default browser.
func (s *Server) openLink(w http.ResponseWriter, r *http.Request) {
	if !s.desktopOnly(w) {
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := decode(r, &body); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	u, err := url.Parse(body.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		fail(w, http.StatusBadRequest, errors.New("only web addresses open in the browser"))
		return
	}
	if err := openBrowser(u.String()); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, map[string]bool{"opened": true})
}

// copyToClipboard puts text on the clipboard.
func (s *Server) copyToClipboard(w http.ResponseWriter, r *http.Request) {
	if !s.desktopOnly(w) {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decode(r, &body); err != nil || body.Text == "" || len(body.Text) > 1<<20 {
		fail(w, http.StatusBadRequest, errors.New("nothing to copy, or too much"))
		return
	}
	if err := copyText(body.Text); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, map[string]bool{"copied": true})
}
