// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package keys keeps the API keys you connect with relay connect (or the
// app's Connections panel) in one file only you can read, so agents find
// them even where your shell's environment is not set, as in the desktop
// app opened from the Dock. An environment variable always wins over a
// saved key, and keys are never written to relay.json.
package keys

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// Path is the key file: $RELAY_KEYS_FILE, or ~/.relay/keys.json.
func Path() string {
	if p := os.Getenv("RELAY_KEYS_FILE"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".relay", "keys.json")
}

var validName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,63}$`)

func read() (map[string]string, error) {
	m := map[string]string{}
	p := Path()
	if p == "" {
		return m, nil
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]string{}, fmt.Errorf("%s: %w", p, err)
	}
	return m, nil
}

// Lookup returns the environment variable name, or else the saved key.
func Lookup(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	m, _ := read()
	return m[name]
}

// Source says where Lookup finds name: "environment", "relay" or "".
func Source(name string) string {
	if os.Getenv(name) != "" {
		return "environment"
	}
	if m, _ := read(); m[name] != "" {
		return "relay"
	}
	return ""
}

// Set saves a key under name, readable only by you.
func Set(name, value string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%q is not a key name like GEMINI_API_KEY", name)
	}
	if value == "" {
		return errors.New("the key is empty")
	}
	return update(func(m map[string]string) { m[name] = value })
}

// Delete forgets a saved key; a missing one is not an error.
func Delete(name string) error {
	return update(func(m map[string]string) { delete(m, name) })
}

// Names lists the saved key names, never their values.
func Names() []string {
	m, _ := read()
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func update(change func(map[string]string)) error {
	p := Path()
	if p == "" {
		return errors.New("no home folder to keep keys in")
	}
	m, err := read()
	if err != nil {
		return err
	}
	change(m)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".keys-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}
