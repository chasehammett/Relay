// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"os/exec"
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
	// With RELAY_COVERDIR set, the binaries these tests build and run are
	// instrumented and write their coverage there (scripts/cover.sh merges
	// it with the unit tests'), so code reached only through the real
	// binary counts.
	if d := os.Getenv("RELAY_COVERDIR"); d != "" {
		os.Setenv("GOCOVERDIR", d)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// goBuild builds the relay binary at bin, instrumented for coverage when
// RELAY_COVERDIR is set.
func goBuild(bin string) *exec.Cmd {
	if os.Getenv("RELAY_COVERDIR") != "" {
		return exec.Command("go", "build", "-cover", "-coverpkg=github.com/chasehammett/relay/...", "-o", bin, ".")
	}
	return exec.Command("go", "build", "-o", bin, ".")
}
