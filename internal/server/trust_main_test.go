// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps trust records out of the user's own config folder, and
// trusts the configs tests write, which relay runs as a matter of course.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "relay-trust")
	if err != nil {
		panic(err)
	}
	os.Setenv("RELAY_TRUST_FILE", filepath.Join(dir, "trusted.json"))
	os.Setenv("RELAY_TRUST", "1")
	os.Setenv("RELAY_STARTER", "sample")
	os.Setenv("RELAY_KEYS_FILE", filepath.Join(os.TempDir(), "relay-test-no-keys", "keys.json")) // never your saved keys // the same starter on every machine
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
