// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"path/filepath"
	"slices"

	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/panel"
	"github.com/chasehammett/relay/internal/workspace"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// projectTab is the window's view of an open or remembered checkout.
// The panel address and its token are kept in memory only.
type projectTab struct {
	Path string `json:"path"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

type projectLine struct {
	state string
	url   string
	stop  context.CancelFunc
	done  chan struct{}
}

type projectSessions struct {
	paths []string
	lines map[string]*projectLine
}

func newProjectSessions(saved []string) projectSessions {
	p := projectSessions{lines: make(map[string]*projectLine)}
	for _, path := range saved {
		p.remember(path)
	}
	return p
}

func (p *projectSessions) remember(path string) {
	if path != "" && !slices.Contains(p.paths, path) {
		p.paths = append(p.paths, path)
	}
}

func (p *projectSessions) tabs() []projectTab {
	tabs := make([]projectTab, 0, len(p.paths))
	for _, path := range p.paths {
		tab := projectTab{Path: path, Name: filepath.Base(path)}
		if line := p.lines[path]; line != nil {
			tab.URL = line.url
		}
		tabs = append(tabs, tab)
	}
	return tabs
}

func (p *projectSessions) remove(path string) *projectLine {
	p.paths = slices.DeleteFunc(p.paths, func(saved string) bool { return saved == path })
	line := p.lines[path]
	delete(p.lines, path)
	return line
}

func (p *projectSessions) conflictingCheckout(root, state string) string {
	for path, line := range p.lines {
		if path != root && line.state == state {
			return path
		}
	}
	return ""
}

// Projects returns tabs in insertion order, including saved tabs which have
// not started a Line in this app session.
func (a *App) Projects() []projectTab {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.projects.tabs()
}

func (a *App) open(dir string) error {
	root, err := workspace.Root(a.ctx, dir)
	if err != nil {
		return fmt.Errorf("%s is not inside a git repository", dir)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.projects.lines[root] == nil {
		line, err := a.openProjectLine(root)
		if line == nil || err != nil {
			return err
		}
		a.projects.lines[root] = line
		a.projects.remember(root)
		a.saveProjects(root)
	}
	runtime.EventsEmit(a.ctx, "projects:opened", root)
	return nil
}

func (a *App) openProjectLine(root string) (*projectLine, error) {
	state := workspace.StateDir(root)
	if other := a.projects.conflictingCheckout(root, state); other != "" {
		return nil, fmt.Errorf("This repository is open at %s. Close that tab before opening another worktree", other)
	}
	line, err := a.prepareLine(root)
	if line != nil {
		line.state = state
	}
	return line, err
}

// CloseProject stops the selected Line and removes its tab. Relay's run
// records stay in the repository.
func (a *App) CloseProject(path string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if line := a.projects.remove(path); line != nil {
		line.stop()
		<-line.done
	}
	a.saveProjects("")
}

func (a *App) saveProjects(opened string) {
	p := loadPrefs()
	if opened != "" {
		p.remember(opened)
	}
	p.Projects = a.projects.paths
	if err := savePrefs(p); err != nil {
		_, _ = fmt.Fprintf(a.log, "saving project tabs: %v\n", err)
	}
}

func (a *App) closeProjects() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, line := range a.projects.lines {
		line.stop()
	}
	for _, line := range a.projects.lines {
		<-line.done
	}
	clear(a.projects.lines)
}

func startProjectLine(parent context.Context, f *factory.Foreman) (*projectLine, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = f.Store.Close()
		return nil, err
	}
	token := rand.Text()
	ctx, stop := context.WithCancel(parent)
	line := &projectLine{
		url:  "http://" + ln.Addr().String() + "/#token=" + token,
		stop: stop, done: make(chan struct{}),
	}
	go func() {
		defer close(line.done)
		defer func() { _ = f.Store.Close() }()
		defer func() { _ = ln.Close() }()
		if err := panel.ServeDesktop(ctx, f, ln, token); err != nil {
			_, _ = fmt.Fprintf(f.Log, "panel for %s: %v\n", f.Repo, err)
		}
	}()
	return line, nil
}
