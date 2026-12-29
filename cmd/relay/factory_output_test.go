// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/workspace"

	"github.com/chasehammett/relay/internal/factory"
)

// Every field the item views print, and the lessons and blueprint views.
func TestFactoryOutput(t *testing.T) {
	now := time.Now()
	items := []*factory.Item{
		{ID: "a", Title: "epic", Status: factory.Queued, Stage: "build", Children: []string{"b", "c"}},
		{ID: "b", Title: "story", Status: factory.Queued, Stage: "build", After: []string{"c"}, Schedule: "nightly"},
	}
	var w bytes.Buffer
	if err := printItems(&w, items); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"(split into 2)", "(waits on c)", "[schedule nightly]"} {
		if !strings.Contains(w.String(), want) {
			t.Errorf("list lacks %q:\n%s", want, w.String())
		}
	}
	w.Reset()
	printItem(&w, &factory.Item{ID: "x", Title: "t", Status: factory.Waiting, Stage: "review", Reason: "needs a look",
		Branch: "relay/x", Parent: "p", Children: []string{"c1"}, After: []string{"c0"}, Schedule: "nightly",
		History: []factory.Step{
			{Stage: "build", Visit: 1, Agent: "w", Started: now, Ended: now.Add(3 * time.Second), Result: "fail", Summary: strings.Repeat("why\n", 100), Artifact: "build-1.md"},
			{Stage: "review", Visit: 1, Agent: "you", Started: now},
		}})
	for _, want := range []string{"reason: needs a look", "code on: relay/x", "part of: p", "split into: c1", "starts after: c0",
		"added by schedule: nightly", "fail in 3s", "(build-1.md)", "...", "waiting for a decision"} {
		if !strings.Contains(w.String(), want) {
			t.Errorf("item lacks %q:\n%s", want, w.String())
		}
	}
	w.Reset()
	printLessons(&w, nil, "")
	if !strings.Contains(w.String(), "no lessons yet") {
		t.Errorf("no lessons: %s", w.String())
	}
	w.Reset()
	printLessons(&w, []factory.Lesson{{From: "review", To: "build", Item: "i", Points: []string{"add tests"}}, {From: "ship", To: "review"}}, "build")
	if !strings.Contains(w.String(), "- add tests") || strings.Contains(w.String(), "ship") {
		t.Errorf("lessons for build: %s", w.String())
	}

	_, cfg := demoLine(t)
	for _, c := range []struct{ sub, format, want string }{{"draw", "mermaid", "flowchart"}, {"draw", "dot", "digraph"}} {
		w.Reset()
		if err := blueprintCommand(&w, c.sub, cfg, c.format); err != nil || !strings.Contains(w.String(), c.want) {
			t.Errorf("%s %s: %v %s", c.sub, c.format, err, w.String())
		}
	}
	if err := blueprintCommand(&w, "draw", cfg, "svg"); err == nil {
		t.Error("an unknown format was drawn")
	}
	if err := blueprintCommand(&w, "draw", filepath.Join(t.TempDir(), "none.json"), "dot"); err == nil {
		t.Error("a missing config was drawn")
	}
	plain := filepath.Join(t.TempDir(), "relay.json")
	os.WriteFile(plain, []byte(`{"agents":{"a":{"type":"cli","command":["true"]}},"roles":{"planner":"a","worker":"a","verifier":"a"}}`), 0o600)
	if err := blueprintCommand(&w, "draw", plain, "dot"); err == nil || !strings.Contains(err.Error(), "no factory blueprint") {
		t.Errorf("a config without a blueprint: %v", err)
	}
	if firstN("short", 10) != "short" {
		t.Error("firstN")
	}
}

// relay factory garden lists repeated mistakes and, with -add, queues an
// item for each new one.
func TestGardenCommand(t *testing.T) {
	ctx := context.Background()
	repo, cfg := demoLine(t)
	run := func(args ...string) (string, error) {
		return quiet(t, func() error { return cmdFactory(ctx, append(args, "-c", cfg, "-C", repo)) })
	}
	if out, err := run("garden"); err != nil || !strings.Contains(out, "no mistake") {
		t.Fatalf("empty garden: %v %s", err, out)
	}
	if out, err := run("garden", "-add"); err != nil || !strings.Contains(out, "nothing new") {
		t.Fatalf("empty garden -add: %v %s", err, out)
	}
	dir := filepath.Join(workspace.StateDir(repo), "factory")
	os.MkdirAll(dir, 0o755)
	f, _ := os.OpenFile(filepath.Join(dir, "lessons.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	for _, item := range []string{"i1", "i2", "i3"} {
		b, _ := json.Marshal(factory.Lesson{Time: time.Now(), From: "review", To: "build", Item: item, Points: []string{"the handler has no tests"}})
		f.Write(append(b, '\n'))
	}
	f.Close()
	if out, err := run("garden"); err != nil || !strings.Contains(out, "3 items") || !strings.Contains(out, "not yet a check") {
		t.Fatalf("garden: %v %s", err, out)
	}
	if out, err := run("garden", "-add"); err != nil || !strings.Contains(out, "queued") {
		t.Fatalf("garden -add: %v %s", err, out)
	}
	if out, _ := run("garden"); !strings.Contains(out, "being made a check") {
		t.Errorf("garden after -add: %s", out)
	}
}
