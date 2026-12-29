// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// The live log keeps the newest lines per item, Recent merges them newest
// first, and subscribers get events without slowing the store.
func TestStoreActivityAndEvents(t *testing.T) {
	s := openTestStore(t)
	sub := s.Subscribe()
	a, _ := s.Add("first", "", "build")
	b, _ := s.Add("second", "", "build")
	for i := 0; i < activityKeep+5; i++ {
		s.Log(a.ID, Activity{Stage: "build", Text: "a line"})
	}
	s.Log(b.ID, Activity{Stage: "build", Text: "newest", Time: time.Now().Add(time.Hour)})
	if n := len(s.ActivityOf(a.ID)); n != activityKeep {
		t.Errorf("kept %d lines, want %d", n, activityKeep)
	}
	recent := s.Recent(3)
	if len(recent) != 3 || recent[0].Text != "newest" || recent[0].Item != b.ID {
		t.Errorf("recent: %+v", recent)
	}
	if got := s.Recent(10000); len(got) != activityKeep+1 {
		t.Errorf("all recent: %d", len(got))
	}
	s.Emit(Event{Kind: "line", Detail: "stopped"})
	seen := 0
	for len(sub) > 0 {
		<-sub
		seen++
	}
	if seen == 0 {
		t.Error("the subscriber saw nothing")
	}
	// A full subscriber misses events instead of blocking.
	for i := 0; i < 200; i++ {
		s.Emit(Event{Kind: "line"})
	}
	s.Unsubscribe(sub)
	s.Unsubscribe(sub) // twice is fine
	if _, ok := <-sub; ok {
		for range sub {
		}
	}
}

// Artifacts are plain names inside the item's folder; anything else is
// refused, and items and names that do not exist are errors.
func TestStoreArtifactsAndItems(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.Add("   ", "", "build"); err == nil {
		t.Error("an item without a title was added")
	}
	it, _ := s.Add("Hello, World!", "  body  ", "build")
	if !strings.HasSuffix(it.ID, "-hello-world") || it.Description != "body" {
		t.Errorf("item: %+v", it)
	}
	if _, err := s.WriteArtifact(it.ID, "plan.md", "p"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReadArtifact(it.ID, "plan.md"); err != nil || got != "p" {
		t.Errorf("read: %q %v", got, err)
	}
	for _, bad := range []string{"", "../x", "a/b", "item.json", ".hidden"} {
		if _, err := s.ReadArtifact(it.ID, bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	if _, err := s.ReadArtifact("nope", "plan.md"); err == nil {
		t.Error("an unknown item's artifact was read")
	}
	if _, err := s.WriteArtifact("nope", "x.md", "x"); err == nil {
		t.Error("an artifact was written for an item with no folder")
	}
	if _, err := s.Update("nope", func(*Item) error { return nil }); err != ErrNotFound {
		t.Errorf("update unknown: %v", err)
	}
	if _, err := s.Get("nope"); err != ErrNotFound {
		t.Errorf("get unknown: %v", err)
	}
}

// A store whose item record is corrupt does not open, and leaves the lock
// free; folders without a record are skipped.
func TestOpenStoreRefusesACorruptItem(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	os.MkdirAll(filepath.Join(dir, "items", "half-made"), 0o755)
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("a folder without a record: %v", err)
	}
	s.Close()
	os.WriteFile(filepath.Join(dir, "items", "half-made", "item.json"), []byte("{broken"), 0o644)
	if _, err := OpenStore(dir); err == nil {
		t.Fatal("a corrupt item opened")
	}
	if _, err := os.Stat(filepath.Join(dir, "lock")); err == nil {
		t.Error("a failed open kept the lock")
	}
	file := filepath.Join(t.TempDir(), "a-file")
	os.WriteFile(file, nil, 0o644)
	if _, err := OpenStore(file); err == nil {
		t.Error("a store was opened inside a file")
	}
}
