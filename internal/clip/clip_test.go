// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package clip

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCutsNeverSplitACharacter(t *testing.T) {
	s := "naïve café ☕ résumé"
	for n := 0; n <= len(s)+1; n++ {
		for _, got := range []string{Text(s, n), Marked(s, n)} {
			if !utf8.ValidString(got) {
				t.Fatalf("cut at %d split a character: %q", n, got)
			}
		}
	}
	if got := Text("hello world", 5); got != "hello…" {
		t.Fatalf("Text: %q", got)
	}
	if got := Text("short", 0); got != "short" {
		t.Fatalf("n <= 0 leaves text whole: %q", got)
	}
	if got := Line("\n\n  first line  \nsecond", 0); got != "first line" {
		t.Fatalf("Line: %q", got)
	}
	if got := Marked(strings.Repeat("x", 30), 10); got != strings.Repeat("x", 10)+"\n[... 20 more bytes cut]" {
		t.Fatalf("Marked: %q", got)
	}
}
