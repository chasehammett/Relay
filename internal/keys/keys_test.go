// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package keys

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "keys.json")
	t.Setenv("RELAY_KEYS_FILE", p)
	t.Setenv("TEST_RELAY_KEY", "")
	if Lookup("TEST_RELAY_KEY") != "" || Source("TEST_RELAY_KEY") != "" {
		t.Fatal("nothing saved yet")
	}
	if err := Set("TEST_RELAY_KEY", "saved"); err != nil {
		t.Fatal(err)
	}
	if Lookup("TEST_RELAY_KEY") != "saved" || Source("TEST_RELAY_KEY") != "relay" {
		t.Error("saved key not found")
	}
	if fi, _ := os.Stat(p); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("key file mode %v, want 0600", fi.Mode().Perm())
	}
	t.Setenv("TEST_RELAY_KEY", "env")
	if Lookup("TEST_RELAY_KEY") != "env" || Source("TEST_RELAY_KEY") != "environment" {
		t.Error("the environment wins")
	}
	if n := Names(); len(n) != 1 || n[0] != "TEST_RELAY_KEY" {
		t.Errorf("names %v", n)
	}
	if err := Delete("TEST_RELAY_KEY"); err != nil || len(Names()) != 0 {
		t.Errorf("delete: %v %v", err, Names())
	}
	if Set("bad name", "x") == nil || Set("TEST_RELAY_KEY", "") == nil {
		t.Error("bad name or empty key accepted")
	}
	_ = os.WriteFile(p, []byte("{"), 0o600)
	if Set("TEST_RELAY_KEY", "x") == nil {
		t.Error("a broken key file is not overwritten")
	}
}
