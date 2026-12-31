// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps the tests away from keys saved on this machine.
func TestMain(m *testing.M) {
	os.Setenv("RELAY_KEYS_FILE", filepath.Join(os.TempDir(), "relay-test-no-keys", "keys.json"))
	os.Exit(m.Run())
}
