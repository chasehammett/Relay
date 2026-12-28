// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

func TestGardenerGroupsRepeatedMistakes(t *testing.T) {
	r := newRig(t, zstackLine(), map[string]*scripted{"small": answers("x"), "big": answers("x")})
	add := func(item string, points ...string) {
		r.f.Store.AddLesson(Lesson{Time: time.Now(), From: "review", To: "build", Item: item, Points: points})
	}
	add("f-1", "The handler does not validate the email field before saving")
	add("f-1", "Email field still not validated before saving") // the same item again counts once
	add("f-2", "No validation of the email field on save")
	add("f-3", "Validate the email field before saving it")
	add("f-4", "Tests for the parser are missing")
	add("f-5", "Missing tests for the parser")

	ps := r.f.Patterns(3)
	if len(ps) != 1 {
		t.Fatalf("want one pattern on 3+ items, got %+v", ps)
	}
	if p := ps[0]; strings.Join(p.Items, ",") != "f-1,f-2,f-3" || p.Stations[0] != "review -> build" || p.Gardened != "" {
		t.Fatalf("pattern: %+v", p)
	}
	if got := r.f.Patterns(2); len(got) != 2 {
		t.Fatalf("with min 2 the parser pattern shows too: %+v", got)
	}
	added, err := r.f.Garden(3)
	if err != nil || len(added) != 1 {
		t.Fatalf("garden: %v %+v", err, added)
	}
	it, _ := r.f.Store.Get(added[0].Gardened)
	if !strings.HasPrefix(it.Title, "Make this mistake impossible: ") || !strings.Contains(it.Description, "add it to the gates in relay.json") ||
		!strings.Contains(it.Description, "f-1, f-2, f-3") {
		t.Fatalf("gardening item:\n%s\n%s", it.Title, it.Description)
	}
	add("f-6", "Email field is saved without validation")
	if again, _ := r.f.Garden(3); len(again) != 0 {
		t.Fatalf("a pattern is gardened once: %+v", again)
	}
	if ps := r.f.Patterns(3); ps[0].Gardened != it.ID || len(ps[0].Items) != 4 {
		t.Fatalf("the pattern remembers its item: %+v", ps[0])
	}
}

// With factory.garden on, the line gardens by itself as lessons come in.
func TestGardenerRunsOnTheLine(t *testing.T) {
	reviews := map[string]int{}
	big := &scripted{answer: func(_ int, req agent.Request) (string, error) {
		reviews[req.Task]++
		if reviews[req.Task] > 1 {
			return "Fixed.\nVERDICT: PASS", nil
		}
		return "- The new endpoint returns 500 instead of 400 on a bad request body\nVERDICT: FAIL", nil
	}}
	bp := zstackLine()
	bp.Lessons, bp.Garden = true, &config.Garden{MinRepeats: 2}
	r := newRig(t, bp, map[string]*scripted{"small": answers("brief"), "big": big})
	for _, title := range []string{"Add the orders endpoint", "Add the refunds endpoint"} {
		if _, err := r.f.Add(title, ""); err != nil {
			t.Fatal(err)
		}
		if err := r.idle(t); err != nil {
			t.Fatal(err)
		}
	}
	var gardening *Item
	for _, it := range r.f.Store.List() {
		if strings.HasPrefix(it.Title, "Make this mistake impossible") {
			gardening = it
		}
	}
	if gardening == nil {
		t.Fatal("after the same mistake on two items the gardener should queue an item")
	}
	if !strings.Contains(gardening.Description, "returns 500 instead of 400") {
		t.Fatalf("the gardening item quotes the mistake:\n%s", gardening.Description)
	}
}
