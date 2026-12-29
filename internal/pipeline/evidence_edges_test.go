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
