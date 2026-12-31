// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// The desktop app binds repository actions to the native window.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/fileio"
	"github.com/chasehammett/relay/internal/forge"
	"github.com/chasehammett/relay/internal/panel"
	"github.com/chasehammett/relay/internal/trust"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const maxRecent = 8

// App is bound to the start page: its exported methods are callable from
// JavaScript as window.go.main.App.<Method>.
type App struct {
	ctx context.Context

	mu       sync.Mutex
	projects projectSessions
	log      io.WriteCloser
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.log = openLog()
	a.projects = newProjectSessions(loadPrefs().Projects)
	if len(os.Args) > 1 {
		go func() { _ = a.open(os.Args[1]) }()
	}
}

func (a *App) shutdown(context.Context) {
	a.closeProjects()
	if a.log != nil {
		_ = a.log.Close()
	}
}

// Version is the app's version, shown on the start page.
func (a *App) Version() string { return version }

// Recent lists the folders opened before, newest first, that still exist.
func (a *App) Recent() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, d := range loadPrefs().Recent {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			out = append(out, d)
		}
	}
	return out
}

// ChooseFolder asks for a repository and opens it. It returns an error
// message for the start page, or "" when the folder opened or the user
// cancelled.
func (a *App) ChooseFolder() string {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Open a repository"})
	if err != nil || dir == "" {
		return ""
	}
	return errText(a.open(dir))
}

// Clone downloads a repository into ~/relay and opens it. It uses the git
// credentials already on this computer.
func (a *App) Clone(link string) string {
	link = strings.TrimSpace(link)
	_, project, err := forge.ParseRemote(link)
	if err != nil {
		return "That is not a repository address. Use one like https://github.com/owner/name."
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err.Error()
	}
	dir := filepath.Join(home, "relay", path.Base(project))
	if _, err := os.Stat(dir); err == nil {
		return dir + " already exists. Open it from there, or move it first."
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err.Error()
	}
	cmd := exec.CommandContext(a.ctx, "git", "clone", "--", link, dir)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "Could not clone it: " + strings.TrimSpace(string(out))
	}
	return errText(a.open(dir))
}

// OpenFolder opens a folder from the recent list.
func (a *App) OpenFolder(dir string) string { return errText(a.open(dir)) }

// StartPage shows the launcher while open Lines keep running.
func (a *App) StartPage() {
	runtime.EventsEmit(a.ctx, "projects:home")
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// prepareLine retains the ordinary trust and config prompts for each repo.
func (a *App) prepareLine(root string) (*projectLine, error) {
	cfg := filepath.Join(root, "relay.json")
	if _, err := os.Stat(cfg); errors.Is(err, os.ErrNotExist) {
		if !a.ask("This repository has no relay.json", "Create a starter config with the default factory line? You can change its agents on the Models page.") {
			return nil, nil
		}
		if err := panel.InitFactory(cfg); err != nil {
			return nil, err
		}
	}
	if ok, err := a.trusted(cfg); err != nil || !ok {
		return nil, err
	}
	f, err := panel.Open(a.ctx, cfg, root, a.log)
	if errors.Is(err, panel.ErrNoBlueprint) {
		if !a.ask("relay.json has no factory line", "Add the default factory line to it?") {
			return nil, nil
		}
		if err = panel.InitFactory(cfg); err == nil {
			f, err = panel.Open(a.ctx, cfg, root, a.log)
		}
	}
	if err != nil {
		return nil, err
	}
	return startProjectLine(a.ctx, f)
}

// trusted asks before running a repository's relay.json the first time,
// or after it changed: a cloned repository's config runs commands as you.
func (a *App) trusted(path string) (bool, error) {
	c, err := config.Load(path)
	if err != nil {
		return false, err
	}
	if ok, err := trust.Trusted(path, c); err != nil || ok {
		return ok, err
	}
	res, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type: runtime.WarningDialog, Title: "Trust this repository's relay.json?",
		Message: trust.Explain(path, c) + "\nOpen it only if you trust these commands. relay asks again if the file changes.",
		Buttons: []string{"Trust and open", "Cancel"}, DefaultButton: "Cancel", CancelButton: "Cancel",
	})
	if err != nil || res != "Trust and open" {
		return false, nil
	}
	return true, trust.Record(path)
}

func (a *App) ask(title, message string) bool {
	res, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type: runtime.QuestionDialog, Title: title, Message: message,
		Buttons: []string{"Create", "Cancel"}, DefaultButton: "Create", CancelButton: "Cancel",
	})
	return err == nil && (res == "Create" || res == "Yes" || res == "Ok")
}

// prefs is what the app keeps between launches, in the user's config
// folder: the recently opened repositories.
type prefs struct {
	Recent   []string `json:"recent"`
	Projects []string `json:"projects,omitempty"`
}

func prefsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "relay", "desktop.json")
}

func loadPrefs() prefs {
	var p prefs
	if path := prefsPath(); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &p)
		}
	}
	return p
}

func (p *prefs) remember(dir string) {
	recent := []string{dir}
	for _, d := range p.Recent {
		if d != dir && len(recent) < maxRecent {
			recent = append(recent, d)
		}
	}
	p.Recent = recent
}

func savePrefs(p prefs) error {
	path := prefsPath()
	if path == "" {
		return errors.New("desktop preferences folder unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	return fileio.WriteAtomic(path, b, 0o600)
}

// openLog is where the line's progress goes: the user's cache folder, since
// an app launched from the Dock or Start menu has no terminal.
func openLog() io.WriteCloser {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nopCloser{io.Discard}
	}
	_ = os.MkdirAll(filepath.Join(dir, "relay"), 0o700)
	f, err := os.OpenFile(filepath.Join(dir, "relay", "desktop.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nopCloser{io.Discard}
	}
	return f
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }
