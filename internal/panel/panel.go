// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package panel opens a repository's line and serves its control panel. The
// relay command (serve, desktop, factory) and the desktop app share it.
package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/fileio"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/forge"
	"github.com/chasehammett/relay/internal/models"
	"github.com/chasehammett/relay/internal/server"
	"github.com/chasehammett/relay/internal/trust"
	"github.com/chasehammett/relay/internal/workflows"
	"github.com/chasehammett/relay/internal/workspace"
)

// ErrNoBlueprint means the config has no factory section.
var ErrNoBlueprint = errors.New("no factory blueprint")

// ErrNotRepo means the folder is not inside a git repository.
var ErrNotRepo = errors.New("not inside a git repository")

// Open loads cfgPath, finds the repository dir belongs to and opens its
// line. log receives the foreman's progress lines.
func Open(ctx context.Context, cfgPath, dir string, log io.Writer) (*factory.Foreman, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	if cfg.Factory == nil {
		return nil, fmt.Errorf("%s: %w; add the default one with relay init -factory -c %s, or run relay setup -write", cfgPath, ErrNoBlueprint, cfgPath)
	}
	root, err := workspace.Root(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("%s is %w: %v", dir, ErrNotRepo, err)
	}
	if moved, err := workspace.MoveLegacyState(root); err != nil {
		return nil, fmt.Errorf("moving the line out of .relay: %w", err)
	} else if len(moved) > 0 && log != nil {
		fmt.Fprintf(log, "moved %s from .relay/ to %s, where the project's own tools do not read it\n", strings.Join(moved, ", "), workspace.StateDir(root))
	}
	store, err := factory.OpenStore(filepath.Join(workspace.StateDir(root), "factory"))
	if err != nil {
		return nil, err
	}
	abs, _ := filepath.Abs(cfgPath)
	f, err := factory.NewForeman(root, cfg, abs, store, func(c *config.Config) *config.Builder {
		return config.NewBuilder(ctx, c, nil)
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	f.Log = log
	forge.Connect(f)
	return f, nil
}

// Serve runs the line and the panel on ln until ctx ends, then stops the
// server and waits for running stations to finish. ready, if set, is
// called once the panel is serving.
func Serve(ctx context.Context, f *factory.Foreman, ln net.Listener, token string, ready func()) error {
	return serve(ctx, f, ln, token, ready, false)
}

// ServeDesktop serves a token-protected panel inside the native app shell.
func ServeDesktop(ctx context.Context, f *factory.Foreman, ln net.Listener, token string) error {
	if addr, ok := ln.Addr().(*net.TCPAddr); !ok || !addr.IP.IsLoopback() || token == "" {
		return errors.New("desktop panel requires a token and a loopback listener")
	}
	return serve(ctx, f, ln, token, nil, true)
}

func serve(ctx context.Context, f *factory.Foreman, ln net.Listener, token string, ready func(), desktop bool) error {
	srv := &http.Server{Handler: (&server.Server{F: f, Token: token, Desktop: desktop}).Handler(), ReadHeaderTimeout: 10 * time.Second}
	lctx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan struct{})
	go func() { f.Run(lctx); close(done) }()
	go forge.Watch(lctx, f, func(ctx context.Context) (*forge.Client, error) { return forge.Open(ctx, f.Repo, "") }, 20*time.Second)
	go func() {
		<-lctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if err := f.Store.Advertise("http://" + ln.Addr().String()); err != nil {
		_, _ = f.Log.Write([]byte("could not record the panel address: " + err.Error() + "\n")) // only advice for other commands
	}
	if ready != nil {
		ready()
	}
	err := srv.Serve(ln)
	stop()
	<-done
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Starter is the sample config with the checks that fit the repository in dir.
func Starter(dir string) ([]byte, error) {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(config.Sample), &raw); err != nil {
		return nil, err
	}
	raw["gates"], _ = json.Marshal(workflows.Gates(dir))
	fitStarter(context.Background(), raw)
	return models.MarshalConfig(raw)
}

// InitFactory adds the default blueprint to the config at path, creating the
// starter config first if there is none. Its stations use the worker role
// for cheap work and the verifier role for reviews.
func InitFactory(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		b, err = Starter(filepath.Dir(path))
	}
	if err != nil {
		return err
	}
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if _, ok := raw["factory"]; ok {
		return fmt.Errorf("%s already has a factory blueprint", path)
	}
	var roles config.Roles
	_ = json.Unmarshal(raw["roles"], &roles)
	if roles.Worker == "" || roles.Verifier == "" {
		return fmt.Errorf("%s needs roles.worker and roles.verifier for the default blueprint", path)
	}
	raw["factory"], _ = json.Marshal(factory.DefaultBlueprint(roles.Worker, roles.Verifier))
	out, err := models.MarshalConfig(raw)
	if err != nil {
		return err
	}
	if _, err := config.Parse(out, filepath.Dir(path)); err != nil {
		return err
	}
	if err := fileio.WriteAtomic(path, out, 0o644); err != nil {
		return err
	}
	return trust.Record(path) // relay's own starter line
}
