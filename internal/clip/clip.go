// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package clip shortens text for logs, prompts and the panel without
// cutting a character in half. Byte slicing (s[:n]) can split a multi-byte
// UTF-8 character and leave invalid text; every cut here backs up to a
// character boundary.
package clip

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// at is the largest cut at or below n bytes that does not split a character.
func at(s string, n int) int {
	if n >= len(s) {
		return len(s)
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

// Text is s cut to at most n bytes, ending in "…" when it was cut. n <= 0
// leaves s whole.
func Text(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:at(s, n)] + "…"
}

// Line is the first non-blank line of s, trimmed and cut to n bytes.
func Line(s string, n int) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return Text(l, n)
		}
	}
	return ""
}

// Marked is s cut to n bytes with a note saying how much was left out, for
// text a model reads, so it knows it saw only part.
func Marked(s string, n int) string {
	if len(s) <= n {
		return s
	}
	c := at(s, n)
	return s[:c] + fmt.Sprintf("\n[... %d more bytes cut]", len(s)-c)
}
