// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package localmodels finds the models on this machine and runs them. A
// profile names a model file and the server that runs it (llama.cpp's
// llama-server, or any command that serves an OpenAI-compatible API); relay
// starts it in the background, remembers its process, checks its health and
// stops it. An agent whose spec says "serve": "<profile>" has its model
// started the first time a run needs it.
package localmodels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chasehammett/relay/internal/fileio"
)

// Profile is one model relay can run.
type Profile struct {
	Name   string   `json:"name"`
	Server string   `json:"server"`          // llama-server, or another command that serves /v1
	Model  string   `json:"model,omitempty"` // the model file, passed as -m to llama-server
	Host   string   `json:"host,omitempty"`  // default 127.0.0.1
	Port   int      `json:"port"`
	Alias  string   `json:"alias,omitempty"` // the model id clients ask for; default Name
	Ctx    int      `json:"ctx,omitempty"`   // context size; llama-server default 32768
	Args   []string `json:"args,omitempty"`  // more server arguments
	// Command replaces the whole command line when the server is not
	// llama-server; {port} and {host} are filled in.
	Command []string `json:"command,omitempty"`
}

// Running is a server relay started.
type Running struct {
	PID     int       `json:"pid"`
	Port    int       `json:"port"`
	Started time.Time `json:"started"`
	Log     string    `json:"log"`
	Command []string  `json:"command"`
}

// State is what a profile is doing now.
type State string

// States.
const (
	Stopped  State = "stopped"
	Starting State = "starting" // the process runs; the model is still loading
	Ready    State = "ready"
	Exited   State = "exited"   // relay started it and it is gone
	External State = "external" // something relay did not start answers on its port
)

// Status is a profile with its state.
type Status struct {
	Profile
	State State     `json:"state"`
	URL   string    `json:"url"`
	PID   int       `json:"pid,omitempty"`
	Since time.Time `json:"since,omitzero"`
	Log   string    `json:"log,omitempty"`
}

type file struct {
	Profiles map[string]Profile `json:"profiles"`
	Running  map[string]Running `json:"running"`
}

// Store keeps the profiles and the servers relay started, in one directory.
type Store struct {
	Dir    string
	Client *http.Client
	mu     sync.Mutex
}

// Dir is where profiles live: $RELAY_MODELS_DIR, else ~/.relay/models.
func Dir() string {
	if d := os.Getenv("RELAY_MODELS_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".relay-models"
	}
	return filepath.Join(home, ".relay", "models")
}

// Open returns the store in dir (Dir() when empty).
func Open(dir string) *Store {
	if dir == "" {
		dir = Dir()
	}
	return &Store{Dir: dir, Client: &http.Client{Timeout: 2 * time.Second}}
}

func (s *Store) path() string { return filepath.Join(s.Dir, "models.json") }

func (s *Store) load() (file, error) {
	f := file{Profiles: map[string]Profile{}, Running: map[string]Running{}}
	b, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return f, fmt.Errorf("%s: %w", s.path(), err)
	}
	if f.Profiles == nil {
		f.Profiles = map[string]Profile{}
	}
	if f.Running == nil {
		f.Running = map[string]Running{}
	}
	return f, nil
}

func (s *Store) save(f file) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return fileio.WriteJSON(s.path(), f, 0o600)
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

// Add saves a profile, replacing one of the same name.
func (s *Store) Add(p Profile) error {
	if !validName.MatchString(p.Name) {
		return fmt.Errorf("name %q: use lower-case letters, digits, '.', '_' or '-'", p.Name)
	}
	if p.Port <= 0 || p.Port > 65535 {
		return fmt.Errorf("port %d is not a port", p.Port)
	}
	if len(p.Command) == 0 {
		if p.Server == "" || p.Model == "" {
			return errors.New("give the server binary and the model file, or a whole command")
		}
		for _, f := range []string{p.Server, p.Model} {
			if _, err := os.Stat(f); err != nil {
				return fmt.Errorf("%s: %w", f, err)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	for n, o := range f.Profiles {
		if n != p.Name && o.Port == p.Port && o.host() == p.host() {
			return fmt.Errorf("port %d is already %s's", p.Port, n)
		}
	}
	f.Profiles[p.Name] = p
	return s.save(f)
}

// Remove deletes a profile; a running server is stopped first.
func (s *Store) Remove(ctx context.Context, name string) error {
	if _, err := s.Stop(ctx, name); err != nil && !errors.Is(err, ErrUnknown) {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	if _, ok := f.Profiles[name]; !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, name)
	}
	delete(f.Profiles, name)
	delete(f.Running, name)
	return s.save(f)
}

// ErrUnknown is a profile name the store does not have.
var ErrUnknown = errors.New("no model profile")

// Get returns one profile.
func (s *Store) Get(name string) (Profile, error) {
	f, err := s.load()
	if err != nil {
		return Profile{}, err
	}
	p, ok := f.Profiles[name]
	if !ok {
		return Profile{}, fmt.Errorf("%w named %q (relay models ls lists them)", ErrUnknown, name)
	}
	return p, nil
}

func (p Profile) host() string {
	if p.Host == "" {
		return "127.0.0.1"
	}
	return p.Host
}

// URL is the server's address, without /v1.
func (p Profile) URL() string { return "http://" + p.host() + ":" + strconv.Itoa(p.Port) }

// ModelID is the id clients ask the server for.
func (p Profile) ModelID() string {
	if p.Alias != "" {
		return p.Alias
	}
	return p.Name
}

// CommandLine is what starting the profile runs.
func (p Profile) CommandLine() []string {
	if len(p.Command) > 0 {
		out := make([]string, len(p.Command))
		r := strings.NewReplacer("{port}", strconv.Itoa(p.Port), "{host}", p.host())
		for i, a := range p.Command {
			out[i] = r.Replace(a)
		}
		return out
	}
	ctx := p.Ctx
	if ctx == 0 {
		ctx = 32768
	}
	cmd := []string{p.Server, "-m", p.Model, "--alias", p.ModelID(), "--host", p.host(), "--port", strconv.Itoa(p.Port),
		"--ctx-size", strconv.Itoa(ctx), "--jinja"}
	return append(cmd, p.Args...)
}

// List returns every profile with its state, by name.
func (s *Store) List(ctx context.Context) ([]Status, error) {
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(f.Profiles))
	for _, p := range f.Profiles {
		out = append(out, s.status(ctx, p, f.Running[p.Name]))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Status returns one profile's state.
func (s *Store) Status(ctx context.Context, name string) (Status, error) {
	f, err := s.load()
	if err != nil {
		return Status{}, err
	}
	p, ok := f.Profiles[name]
	if !ok {
		return Status{}, fmt.Errorf("%w named %q", ErrUnknown, name)
	}
	return s.status(ctx, p, f.Running[name]), nil
}

func (s *Store) status(ctx context.Context, p Profile, r Running) Status {
	st := Status{Profile: p, URL: p.URL() + "/v1", State: Stopped}
	ours := r.PID > 0 && alive(r.PID)
	if ours {
		st.PID, st.Since, st.Log = r.PID, r.Started, r.Log
	}
	healthy := s.healthy(ctx, p.URL())
	switch {
	case ours && healthy:
		st.State = Ready
	case ours:
		st.State = Starting
	case healthy:
		st.State = External
	case r.PID > 0:
		st.State, st.Log = Exited, r.Log
	}
	return st
}

// healthy reports whether a server at base answers as ready: llama.cpp's
// /health says 200 once the model is loaded (503 while loading); other
// servers answer /v1/models.
func (s *Store) healthy(ctx context.Context, base string) bool {
	for _, p := range []string{"/health", "/v1/models"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+p, nil)
		if err != nil {
			return false
		}
		res, err := s.Client.Do(req)
		if err != nil {
			return false // nothing listening
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		_ = res.Body.Close()
		switch {
		case res.StatusCode == http.StatusOK:
			return true
		case res.StatusCode == http.StatusServiceUnavailable:
			return false // loading
		}
	}
	return false
}

// Start runs a profile's server in the background, detached from relay so
// it keeps running between runs, and returns once it is ready or wait runs
// out. A server already running is left alone.
func (s *Store) Start(ctx context.Context, name string, wait time.Duration) (Status, error) {
	s.mu.Lock()
	f, err := s.load()
	if err != nil {
		s.mu.Unlock()
		return Status{}, err
	}
	p, ok := f.Profiles[name]
	if !ok {
		s.mu.Unlock()
		return Status{}, fmt.Errorf("%w named %q (relay models ls lists them)", ErrUnknown, name)
	}
	st := s.status(ctx, p, f.Running[name])
	switch st.State {
	case Ready, External:
		s.mu.Unlock()
		return st, nil
	case Starting:
		s.mu.Unlock()
		return s.waitReady(ctx, name, wait)
	}
	r, err := launch(p, filepath.Join(s.Dir, "logs"))
	if err != nil {
		s.mu.Unlock()
		return Status{}, fmt.Errorf("start %s: %w", name, err)
	}
	f.Running[name] = r
	err = s.save(f)
	s.mu.Unlock()
	if err != nil {
		return Status{}, err
	}
	return s.waitReady(ctx, name, wait)
}

func (s *Store) waitReady(ctx context.Context, name string, wait time.Duration) (Status, error) {
	deadline := time.Now().Add(wait)
	for {
		st, err := s.Status(ctx, name)
		if err != nil {
			return st, err
		}
		switch {
		case st.State == Ready || st.State == External:
			return st, nil
		case st.State == Exited || st.State == Stopped:
			return st, fmt.Errorf("%s stopped while starting; the end of %s says why:\n%s", name, st.Log, tail(st.Log, 15))
		case time.Now().After(deadline):
			return st, fmt.Errorf("%s did not finish loading in %s; it is still starting (log: %s)", name, wait.Round(time.Second), st.Log)
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Stop ends a server relay started: SIGTERM to its process group, then
// SIGKILL after ten seconds. It reports false when nothing of relay's was
// running. A server relay did not start is never touched.
func (s *Store) Stop(ctx context.Context, name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return false, err
	}
	if _, ok := f.Profiles[name]; !ok {
		return false, fmt.Errorf("%w named %q", ErrUnknown, name)
	}
	r, ok := f.Running[name]
	if !ok || r.PID <= 0 || !alive(r.PID) {
		delete(f.Running, name)
		return false, s.save(f)
	}
	if !sameCommand(ctx, r) {
		delete(f.Running, name) // the process id was reused by something else
		return false, s.save(f)
	}
	terminate(r.PID)
	delete(f.Running, name)
	return true, s.save(f)
}

// sameCommand checks that the process is still the one relay started, so a
// reused process id is never signalled: its command names the server relay
// ran, or it started when relay started it (a wrapper script that execs the
// real server changes the command but not the start time).
func sameCommand(ctx context.Context, r Running) bool {
	out, err := exec.CommandContext(ctx, "ps", "-o", "lstart=,command=", "-p", strconv.Itoa(r.PID)).Output()
	if err != nil || len(r.Command) == 0 {
		return false
	}
	line := strings.TrimSpace(string(out))
	if strings.Contains(line, filepath.Base(r.Command[0])) {
		return true
	}
	const lstart = "Mon Jan _2 15:04:05 2006" // ps's lstart, 24 characters
	if len(line) < len(lstart) {
		return false
	}
	t, err := time.ParseInLocation(lstart, strings.Join(strings.Fields(line[:len(lstart)]), " "), time.Local)
	if err != nil {
		t, err = time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(strings.Fields(line[:len(lstart)]), " "), time.Local)
	}
	d := t.Sub(r.Started)
	return err == nil && d > -5*time.Second && d < 5*time.Second
}

func tail(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Tail returns the last n lines of a profile's server log.
func (s *Store) Tail(name string, n int) (string, error) {
	st, err := s.Status(context.Background(), name)
	if err != nil {
		return "", err
	}
	log := st.Log
	if log == "" {
		log = filepath.Join(s.Dir, "logs", name+".log")
	}
	if _, err := os.Stat(log); err != nil {
		return "", fmt.Errorf("%s has no log yet: start it first", name)
	}
	return tail(log, n), nil
}

// Ensure starts a profile if it is not running and waits for it, for an
// agent that serves its own model. It is quick when the model is ready.
func Ensure(ctx context.Context, name string) (Profile, error) {
	s := Open("")
	st, err := s.Start(ctx, name, 5*time.Minute)
	return st.Profile, err
}

// MaxTokens is the output limit for an agent that runs a local model: a
// quarter of its context, between 8192 and 32768. A local model costs
// nothing per token, and a thinking model spends its thinking from the
// same limit, so 8192 cuts off long answers.
func MaxTokens(ctx int) int {
	n := ctx / 4
	if n < 8192 {
		n = 8192
	}
	if n > 32768 {
		n = 32768
	}
	return n
}
