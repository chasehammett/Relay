// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Candidate identifies an unverified local patch relative to its task's starting commit.
type Candidate struct {
	Base  string `json:"base"`
	Patch string `json:"patch"` // relative to the run directory
	Files int    `json:"files"`
}

// SaveCandidate preserves the work before the disposable task checkout is removed.
// Intent-to-add exposes new files to git diff without staging their contents.
func (r *Repo) SaveCandidate(ctx context.Context, dir, base string) (*Candidate, error) {
	if _, err := git(ctx, dir, "add", "-N", "--", "."); err != nil {
		return nil, err
	}
	names := exec.CommandContext(ctx, "git", "diff", "--name-only", "-z", base, "--")
	names.Dir = dir
	files, err := names.Output()
	if err != nil {
		return nil, fmt.Errorf("list candidate files: %w", err)
	}
	if len(files) == 0 {
		return nil, nil
	}
	dst := filepath.Join(r.RunDir(), "candidates")
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dst, "candidate-*.patch")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(f.Name())
		}
	}()
	cmd := exec.CommandContext(ctx, "git", "diff", "--no-ext-diff", "--no-textconv", "--binary", "--full-index", base, "--")
	cmd.Dir, cmd.Stdout = dir, f
	if err := cmd.Run(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write candidate patch: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	keep = true
	count := 0
	for _, b := range files {
		if b == 0 {
			count++
		}
	}
	return &Candidate{Base: base, Patch: filepath.Join("candidates", filepath.Base(f.Name())), Files: count}, nil
}
