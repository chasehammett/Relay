// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package fileio

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWriteAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a", "b", "f.json")
	if err := WriteJSON(p, map[string]int{"x": 1}, 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "{\n  \"x\": 1\n}\n" {
		t.Errorf("content: %q", b)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v", st.Mode())
	}
	if err := WriteJSON(p, func() {}, 0o600); err == nil {
		t.Error("an unmarshalable value was written")
	}
	file := filepath.Join(dir, "plain")
	os.WriteFile(file, nil, 0o644)
	if err := WriteAtomic(filepath.Join(file, "x"), nil, 0o644); err == nil {
		t.Error("wrote under a file")
	}
	if err := WriteAtomic(filepath.Join(dir, "a"), []byte("x"), 0o644); err == nil {
		t.Error("renamed over a folder")
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "a", "b"))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

// Many writers at once: every write succeeds and the file is always whole.
func TestConcurrentWriters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- WriteAtomic(p, []byte(strings.Repeat(string(rune('a'+i%26)), 4096)), 0o644)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a concurrent write failed: %v", err)
		}
	}
	b, _ := os.ReadFile(p)
	if len(b) != 4096 || strings.Count(string(b), string(b[0])) != 4096 {
		t.Errorf("a torn file: %d bytes", len(b))
	}
}

func TestWriteIfChanged(t *testing.T) {
	p := filepath.Join(t.TempDir(), "n.md")
	if err := WriteIfChanged(p, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(p, old, old)
	WriteIfChanged(p, []byte("one"), 0o644)
	if st, _ := os.Stat(p); !st.ModTime().Equal(old.Truncate(time.Second)) && st.ModTime().After(old.Add(time.Minute)) {
		t.Error("an identical write touched the file")
	}
	WriteIfChanged(p, []byte("two"), 0o644)
	if b, _ := os.ReadFile(p); string(b) != "two" {
		t.Errorf("a changed write: %q", b)
	}
	if err := WriteIfChanged(filepath.Join(p, "under-a-file"), []byte("x"), 0o644); err == nil {
		t.Error("read through a file")
	}
}
