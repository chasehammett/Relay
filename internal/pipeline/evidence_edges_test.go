// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/gates"
)

// Each kind of citation at its edges: unknown kinds, failed gates, tests
// named only in output, a test that failed, bad file references, and the
// catalog's caps on events and tests.
func TestCitationEdges(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("one\ntwo\nthree\n"), 0o644)
	var many strings.Builder
	for i := 0; i < 45; i++ {
		fmt.Fprintf(&many, "--- PASS: TestN%d\n", i)
	}
	var events []Event
	for i := 0; i < 45; i++ {
		events = append(events, Event{Kind: "task", ID: fmt.Sprintf("e%02d", i), Task: "t1", From: "running", To: "merged"})
	}
	c := newCatalog(dir, "abcdef1234567", []gates.Result{
		{Name: "test", Passed: false, Output: "--- FAIL: TestBroken\nmentions TestLoose here\n" + many.String()},
		{Name: "lint", Passed: true, Output: "pkg::test_ok PASSED\n ✓ renders 12ms\nTestMentioned in passing\n"},
	}, nil, "", nil, "R1: do it\nR2 [regression]: keep it", events)
	cases := map[string]struct {
		valid   bool
		support string
		note    string
	}{
		"slack:hi":           {false, "", "not evidence"},
		"gate:nope":          {false, "", "no gate named"},
		"gate:test":          {true, "fail", "FAILED"},
		"test:":              {false, "", "no test named"},
		"test:TestBroken":    {true, "fail", "FAILED"},
		"test:pkg::test_ok":  {true, "pass", "passed"},
		"test:renders":       {true, "pass", "passed"},
		"test:TestLoose":     {true, "fail", "which FAILED"},
		"test:TestMentioned": {true, "pass", "which passed"},
		"test:TestNever":     {false, "", "may not have run"},
		"file:a.go":          {false, "", "want file:<path>:<line>"},
		"file:../x.go:1":     {false, "", "outside the checkout"},
		"file:.git/config:1": {false, "", "outside the checkout"},
		"file:a.go:3-2":      {false, "", "bad line range"},
		"file:none.go:1":     {false, "", "no such file"},
		"file:a.go:9":        {false, "", "has 3 lines"},
		"task:t9":            {false, "", "no task"},
		"event:zz":           {false, "", ""},
		"artifact:shot.png":  {false, "", ""},
	}
	for ref, want := range cases {
		e := c.resolve(ref)
		if e.Valid != want.valid || e.Support != want.support || !strings.Contains(e.Note, want.note) {
			t.Errorf("%s: %+v, want %+v", ref, e, want)
		}
	}
	prompt := c.prompt()
	if strings.Count(prompt, "- event:") != 40 || strings.Count(prompt, "- test:") > 41 || !strings.Contains(prompt, "[regression]") {
		t.Errorf("catalog prompt caps: %d events, %d tests", strings.Count(prompt, "- event:"), strings.Count(prompt, "- test:"))
	}
	if firstNonEmpty("", " ") != "" || passWord(false) != "FAILED" || absInt(-3) != 3 {
		t.Error("helpers")
	}
}

// The prompt's rule for "satisfied" is the rule settle applies: in strict
// mode a gate alone is not offered as enough.
func TestSatisfiedRuleFollowsTheMode(t *testing.T) {
	strict, lenient := satisfiedRule(EvidenceStrict), satisfiedRule(EvidenceLenient)
	if !strings.Contains(strict, "gate on its own is NOT enough") || strings.Contains(strict, "(gate:, test: or artifact:)") {
		t.Errorf("strict: %s", strict)
	}
	if !strings.Contains(lenient, "gate:, test: or artifact:") {
		t.Errorf("lenient: %s", lenient)
	}
	p := verifierPrompt("g", Plan{}, nil, "", "", "", "", "", "")
	if !strings.Contains(p, "NOT enough") {
		t.Error("the default prompt is strict")
	}
}

// Tests near the change are listed first, and a title alone resolves to
// the full Vitest name.
func TestTestsNearTheChangeComeFirst(t *testing.T) {
	var out strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&out, " ✓ tests/other%d.test.ts > unrelated %d\n", i, i)
	}
	out.WriteString(" ✓ tests/proxy.test.ts > proxy > lets fonts through\n ✓ tests/x.test.ts > parser handles input\n")
	diff := "diff --git a/proxy.ts b/proxy.ts\n--- a/proxy.ts\n+++ b/proxy.ts\n@@ -1,0 +1,1 @@\n+x\n" +
		"diff --git a/tests/proxy.test.ts b/tests/proxy.test.ts\n--- a/tests/proxy.test.ts\n+++ b/tests/proxy.test.ts\n@@ -1,0 +1,1 @@\n+y\n" +
		"diff --git a/lib/parser.ts b/lib/parser.ts\n--- a/lib/parser.ts\n+++ b/lib/parser.ts\n@@ -1,0 +1,1 @@\n+z\n"
	c := newCatalog(t.TempDir(), "abc", []gates.Result{{Name: "vitest", Passed: true, Output: out.String()}}, nil, diff, nil, "", nil)
	got := c.testsRan(40)
	if got[0].name != "tests/proxy.test.ts > proxy > lets fonts through" || got[1].name != "tests/x.test.ts > parser handles input" {
		t.Errorf("order: %v %v", got[0], got[1])
	}
	if e := c.resolve("test:lets fonts through"); !e.Valid || e.Support != "pass" {
		t.Errorf("a title alone: %+v", e)
	}
}
