// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The RTX 5090 clamp retest: an edit left uncommitted in the integration
// checkout made Git refuse to merge a worker's correct fix, and the refusal
// was reported as a conflict. The fix must land, and the stray edit must be
// reported, not silently kept.
func TestMergeDiscardsStrayChangesInIntegration(t *testing.T) {
	dir := repo(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(dir, "clamp.go"), []byte("return lower\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sh(t, dir, "add", ".")
	sh(t, dir, "commit", "-qm", "clamp")
	r, err := Open(ctx, dir, "stray")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx)
	w, branch, _ := r.NewTask(ctx, "fix")
	_ = os.WriteFile(filepath.Join(w, "clamp.go"), []byte("return upper\n"), 0o644)
	if _, err := Commit(ctx, w, "fix"); err != nil {
		t.Fatal(err)
	}
	// Someone edits the integration checkout in place, and leaves a new file.
	_ = os.WriteFile(filepath.Join(r.IntegDir, "clamp.go"), []byte("return min(v, upper)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(r.IntegDir, "notes.txt"), []byte("x\n"), 0o644)

	stray, err := r.Merge(ctx, branch, "merge fix")
	if err != nil {
		t.Fatalf("the fix must land: %v", err)
	}
	if strings.Join(stray, ",") != "clamp.go,notes.txt" {
		t.Fatalf("stray paths: %v", stray)
	}
	got, _ := os.ReadFile(filepath.Join(r.IntegDir, "clamp.go"))
	if string(got) != "return upper\n" {
		t.Fatalf("integration has %q, want the worker's fix", got)
	}
	if st := sh(t, r.IntegDir, "status", "--porcelain"); st != "" {
		t.Fatalf("integration not clean: %q", st)
	}
}

func TestMergeConflictNamesTheFiles(t *testing.T) {
	dir := repo(t)
	ctx := context.Background()
	r, _ := Open(ctx, dir, "c2")
	defer r.Close(ctx)
	a, ab, _ := r.NewTask(ctx, "a")
	b, bb, _ := r.NewTask(ctx, "b")
	_ = os.WriteFile(filepath.Join(a, "same.txt"), []byte("a\n"), 0o644)
	_ = os.WriteFile(filepath.Join(b, "same.txt"), []byte("b\n"), 0o644)
	_, _ = Commit(ctx, a, "a")
	_, _ = Commit(ctx, b, "b")
	if _, err := r.Merge(ctx, ab, "a"); err != nil {
		t.Fatal(err)
	}
	_, err := r.Merge(ctx, bb, "b")
	var conflict *ConflictError
	if !errors.As(err, &conflict) || !errors.Is(err, ErrConflict) || strings.Join(conflict.Files, ",") != "same.txt" {
		t.Fatalf("want a conflict in same.txt, got %v", err)
	}
}

// A merge that fails without conflicted files is not a conflict: redoing
// the task cannot fix it, so it carries Git's own message instead.
func TestMergeFailureWithoutConflictIsNotAConflict(t *testing.T) {
	dir := repo(t)
	ctx := context.Background()
	r, _ := Open(ctx, dir, "nc")
	defer r.Close(ctx)
	_, err := r.Merge(ctx, "no-such-branch", "m")
	if err == nil || errors.Is(err, ErrConflict) {
		t.Fatalf("want a plain merge error, got %v", err)
	}
	if !strings.Contains(err.Error(), "no-such-branch") {
		t.Fatalf("the error should carry Git's message: %v", err)
	}
}
