// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package gates

import (
	"context"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
)

func TestParseTests(t *testing.T) {
	out := "--- PASS: TestA\n--- FAIL: TestB\n" +
		" \x1b[32m✓\x1b[39m tests/p.test.ts > proxy > lets fonts through 3ms\n" +
		" × tests/p.test.ts > proxy > blocks pages 5ms\n ✕ jest failing\n" +
		"x.py::test_ok PASSED\nx.py::test_bad FAILED\n--- PASS: TestA\n"
	want := []Test{{"TestA", false}, {"TestB", true}, {"tests/p.test.ts > proxy > lets fonts through", false},
		{"tests/p.test.ts > proxy > blocks pages", true}, {"jest failing", true}, {"x.py::test_ok", false}, {"x.py::test_bad", true}}
	got := ParseTests(out)
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

// Test names printed before the last 8000 characters still reach the
// verifier: they are read from the whole output.
func TestTestsSurviveTheClip(t *testing.T) {
	run := `echo "--- PASS: TestEarly"; i=0; while [ $i -lt 400 ]; do echo "noise line number $i padding padding"; i=$((i+1)); done`
	rs, ok := Run(context.Background(), t.TempDir(), []config.Gate{{Name: "g", Run: run}})
	if !ok || strings.Contains(rs[0].Output, "TestEarly") {
		t.Fatalf("the setup should clip the name out of Output: %v", ok)
	}
	if len(rs[0].Tests) != 1 || rs[0].Tests[0].Name != "TestEarly" {
		t.Errorf("tests: %+v", rs[0].Tests)
	}
}

// A failed gate's digest names the failing tests and the lines that say
// why, ahead of a tail full of noise.
func TestFailureDigest(t *testing.T) {
	noise := strings.Repeat("              <button class=\"nav-item\">Reorder links</button>\n", 300)
	run := `printf ' \033[31m×\033[39m tests/p.test.ts > proxy > blocks pages\n'; echo "AssertionError: expected 302 to be 200"; echo "  at tests/p.test.ts:41:7"; printf '` +
		strings.ReplaceAll(noise, "\n", `\n`) + `'; exit 1`
	rs, ok := Run(context.Background(), t.TempDir(), []config.Gate{{Name: "vitest", Run: run}})
	if ok {
		t.Fatal("the gate should fail")
	}
	d := rs[0].Failure
	for _, want := range []string{"Failing tests: tests/p.test.ts > proxy > blocks pages", "expected 302 to be 200", "tests/p.test.ts:41"} {
		if !strings.Contains(d, want) {
			t.Errorf("digest lacks %q:\n%s", want, d)
		}
	}
	if strings.Contains(d, "\x1b[") || strings.Contains(rs[0].Output, "\x1b[") {
		t.Error("colour codes reached the digest or output")
	}
	rep := Report(rs)
	if strings.Index(rep, "expected 302") > strings.Index(rep, "End of the output") || len(rep) > 6000 {
		t.Errorf("report puts the digest first and stays short: %d chars", len(rep))
	}
	if Digest("all good\nnothing here\n", nil) != "" {
		t.Error("a digest of nothing")
	}
}

func TestParseTAP(t *testing.T) {
	got := ParseTests("TAP version 13\nok 1 - serves the preview\nnot ok 2 - sends security headers\nok 3 - later # SKIP no db\n")
	want := []Test{{"serves the preview", false}, {"sends security headers", true}, {"later", false}}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("TAP: %+v", got)
	}
}

func TestGatesSeeTheRunBase(t *testing.T) {
	rs, ok := Run(WithBase(context.Background(), "abc123"), t.TempDir(), []config.Gate{{Name: "base", Run: `test "$RELAY_BASE" = abc123 && echo saw it`}})
	if !ok || !strings.Contains(rs[0].Output, "saw it") {
		t.Errorf("RELAY_BASE: %+v", rs)
	}
	if rs, _ := Run(context.Background(), t.TempDir(), []config.Gate{{Name: "none", Run: `test -z "$RELAY_BASE"`}}); !rs[0].Passed {
		t.Error("no base outside a run")
	}
}
