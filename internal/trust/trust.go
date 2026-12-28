// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package trust asks before relay runs the commands a relay.json names.
//
// A relay.json is code: its CLI agents, gates, hooks, proof command and
// check stations are shell commands relay runs as you. A repository cloned
// from someone else can carry one, so relay runs a config only after you
// trusted it, the way direnv asks before loading an .envrc. Trust is kept
// per file and per content: a config that changes is asked about again.
// Configs relay writes for you (relay init, relay setup, the panel's edits,
// the desktop app's starter) are trusted as they are written.
package trust

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/chasehammett/relay/internal/config"
)

const (
	// EnvAll set to 1 trusts every config, for CI running a repository's
	// own config, and for relay's own tests and demos.
	EnvAll = "RELAY_TRUST"
	// EnvFile, if set, is where trust is recorded instead of the user's
	// config folder; tests use it.
	EnvFile = "RELAY_TRUST_FILE"
)

var mu sync.Mutex

// storePath is where trusted configs are recorded; tests replace it.
var storePath = func() (string, error) {
	if p := os.Getenv(EnvFile); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "relay", "trusted.json"), nil
}

// Commands lists every command the config at path can make relay run, in a
// stable order, labeled by where it comes from.
func Commands(c *config.Config) []string {
	var out []string
	for _, name := range sortedKeys(c.Agents) {
		a := c.Agents[name]
		if a.Type == "cli" && len(a.Command) > 0 {
			out = append(out, fmt.Sprintf("agent %s: %s", name, strings.Join(a.Command, " ")))
		}
		if len(a.PreToolHook) > 0 {
			out = append(out, fmt.Sprintf("agent %s hook: %s", name, strings.Join(a.PreToolHook, " ")))
		}
	}
	for _, g := range c.Gates {
		out = append(out, fmt.Sprintf("gate %s: %s", g.Name, g.Run))
	}
	if c.Proof != nil {
		out = append(out, "proof: "+c.Proof.Run)
	}
	if c.Factory != nil {
		for _, st := range c.Factory.Stages {
			if st.Kind == config.StageGate && st.Run != "" {
				out = append(out, fmt.Sprintf("station %s: %s", st.Name, st.Run))
			}
		}
	}
	return out
}

// digest identifies a config by its absolute path and exact content.
func digest(path string) (abs, sum string, err error) {
	abs, err = filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", "", err
	}
	h := sha256.Sum256(data)
	return abs, hex.EncodeToString(h[:]), nil
}

func load() (map[string]string, string, error) {
	p, err := storePath()
	if err != nil {
		return nil, "", err
	}
	all := map[string]string{}
	data, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &all); err != nil {
			return nil, "", fmt.Errorf("%s: %w", p, err)
		}
	}
	return all, p, nil
}

// Trusted reports whether the config at path, as it is now, was trusted.
// A config that runs no commands needs no trust.
func Trusted(path string, c *config.Config) (bool, error) {
	if os.Getenv(EnvAll) == "1" || len(Commands(c)) == 0 {
		return true, nil
	}
	abs, sum, err := digest(path)
	if err != nil {
		return false, err
	}
	mu.Lock()
	defer mu.Unlock()
	all, _, err := load()
	if err != nil {
		return false, err
	}
	return all[abs] == sum, nil
}

// Record trusts the config at path as it is now.
func Record(path string) error {
	abs, sum, err := digest(path)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	all, p, err := load()
	if err != nil {
		return err
	}
	all[abs] = sum
	return save(p, all)
}

// Revoke forgets the config at path.
func Revoke(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	all, p, err := load()
	if err != nil {
		return err
	}
	delete(all, abs)
	return save(p, all)
}

func save(p string, all map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Explain is what to show before asking: the commands, one per line.
func Explain(path string, c *config.Config) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s runs these commands as you:\n", path)
	for _, cmd := range Commands(c) {
		fmt.Fprintf(&b, "  %s\n", cmd)
	}
	return b.String()
}

// ErrNotTrusted is returned when a config needs trusting first.
type ErrNotTrusted struct{ Path string }

func (e ErrNotTrusted) Error() string {
	return fmt.Sprintf("%s is not trusted yet: it runs commands as you. Read it, then run `relay trust -c %s` (in CI, set %s=1)", e.Path, e.Path, EnvAll)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
