// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package redact

import (
	"strings"
	"testing"
)

func TestBuild(t *testing.T) {
	r := Build([]string{"GITHUB_TOKEN=ghp_FAKE_SECRET_123", "AWS_SECRET_ACCESS_KEY=abcd1234efgh", "PATH=/usr/bin:/bin",
		"DEBUG_KEY=1", "MY_PASSWORD=hunter22hunter"})
	got := r.Replace("token ghp_FAKE_SECRET_123 key abcd1234efgh pw hunter22hunter path /usr/bin:/bin debug 1")
	want := "token [REDACTED] key [REDACTED] pw [REDACTED] path /usr/bin:/bin debug 1"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestStringMasksKnownTokenShapes(t *testing.T) {
	for _, secret := range []string{
		"ghp_" + strings.Repeat("a1B2", 9),
		"github_pat_" + strings.Repeat("Ab9_", 6),
		"glpat-" + strings.Repeat("x-Y_", 5),
		"sk-ant-api03-" + strings.Repeat("Zz9", 8),
		"AKIA" + strings.Repeat("Q7", 8),
		"xoxb-123456789012-abcdef",
	} {
		if got := String("push failed: " + secret + " rejected"); strings.Contains(got, secret) || got != "push failed: [REDACTED] rejected" {
			t.Errorf("%s: %q", secret[:6], got)
		}
	}
	for _, plain := range []string{"ghp_short", "sk-learn is a library", "task-12 desk-lamp", "AKIA123"} {
		if got := String(plain); got != plain {
			t.Errorf("masked ordinary text %q as %q", plain, got)
		}
	}
}
