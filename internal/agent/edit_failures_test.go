// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The benchmark on rented GPUs ended with empty patches: models replied
// "done" in text without editing, and edits that failed left no reason.

func TestDoneWithoutEditsIsAskedOnceMore(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "clamp.go"), []byte("return min(x, hi)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &scriptedServer{steps: []func(w http.ResponseWriter){
		chat(textMsg("The clamp needs an upper bound check.")), // says done, changed nothing
		chat(toolCallMsg("edit_file", `{"path":"clamp.go","old":"return min(x, hi)","new":"return max(lo, min(x, hi))"}`)),
		chat(textMsg("Fixed the clamp.")),
	}}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	o := &OpenAI{ID: "m", BaseURL: ts.URL, ModelID: "m", MaxTurns: 6}
	res, err := o.Run(context.Background(), Request{Prompt: "fix the clamp", Dir: dir, ExpectEdits: true})
	if err != nil || res.Harness.NoEdits != 1 || res.Harness.Edits != 1 {
		t.Fatalf("want one nudge then the edit: %+v (%v)", res.Harness, err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "clamp.go"))
	if !strings.Contains(string(got), "max(lo") {
		t.Fatalf("edit not applied: %s", got)
	}
}

func TestNoEditNudgeIsOnceAndOptIn(t *testing.T) {
	for _, expect := range []bool{false, true} {
		srv := &scriptedServer{steps: []func(w http.ResponseWriter){
			chat(textMsg("No change is needed: the bound is already checked.")),
			chat(textMsg("Still no change needed: line 3 already checks it.")),
		}}
		ts := httptest.NewServer(srv)
		o := &OpenAI{ID: "m", BaseURL: ts.URL, ModelID: "m", MaxTurns: 6}
		res, err := o.Run(context.Background(), Request{Prompt: "check the clamp", Dir: t.TempDir(), ExpectEdits: expect})
		ts.Close()
		calls, nudges := 1, 0
		if expect {
			calls, nudges = 2, 1
		}
		if err != nil || len(srv.sizes) != calls || res.Harness.NoEdits != nudges {
			t.Fatalf("expect=%v: %d model calls, %d nudges (%v)", expect, len(srv.sizes), res.Harness.NoEdits, err)
		}
	}
}

func TestFailedEditsAreCountedByReason(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("x := 1\nx := 1\ny := 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &scriptedServer{steps: []func(w http.ResponseWriter){
		chat(toolCallMsg("edit_file", `{"path":"a.go","old":"z := 3","new":"z := 4"}`)),
		chat(toolCallMsg("edit_file", `{"path":"a.go","old":"x := 1","new":"x := 9"}`)),
		chat(toolCallMsg("edit_file", `{"path":"b.go","old":"y","new":"z"}`)),
		chat(toolCallMsg("edit_file", `{"path":"../a.go","old":"y","new":"z"}`)),
		chat(toolCallMsg("edit_file", `{"path":"a.go","old":"y := 2","new":"y := 3"}`)),
		chat(textMsg("done")),
	}}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	o := &OpenAI{ID: "m", BaseURL: ts.URL, ModelID: "m", MaxTurns: 8}
	res, err := o.Run(context.Background(), Request{Prompt: "edit", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"old_not_found": 1, "old_not_unique": 1, "missing_file": 1, "path_outside_checkout": 1}
	for k, n := range want {
		if res.Harness.EditFailures[k] != n {
			t.Errorf("%s: got %d, want %d (all: %v)", k, res.Harness.EditFailures[k], n, res.Harness.EditFailures)
		}
	}
	if res.Harness.Edits != 1 || len(res.Harness.EditFailures) != len(want) {
		t.Errorf("edits %d, failures %v", res.Harness.Edits, res.Harness.EditFailures)
	}
}

func TestEditFailureNamesMatchTheToolErrors(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "f"), []byte("a\na\n"), 0o644)
	cases := map[string][4]string{
		"old_empty":    {"f", "", "b"},
		"no_change":    {"f", "a", "a"},
		"missing_file": {"nope", "a", "b"},
	}
	for want, c := range cases {
		_, err := editFile(dir, c[0], c[1], c[2], false)
		if err == nil || editFailure("error: "+err.Error()) != want {
			t.Errorf("%s: %v classified as %q", want, err, editFailure("error: "+err.Error()))
		}
	}
}
