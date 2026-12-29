// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/workspace"
)

// Held candidates are copied out of the run before it is removed; a patch
// that is gone is reported and the rest are still kept.
func TestArchiveCandidates(t *testing.T) {
	run, dst := t.TempDir(), filepath.Join(t.TempDir(), "kept")
	os.WriteFile(filepath.Join(run, "t1.patch"), []byte("diff one"), 0o600)
	outcomes := []pipeline.Outcome{
		{},
		{Candidate: &workspace.Candidate{Patch: "t1.patch", Base: "abc", Files: 1}},
		{Candidate: &workspace.Candidate{Patch: "missing.patch"}},
	}
	saved, err := archiveCandidates(dst, run, outcomes)
	if err == nil || !strings.Contains(err.Error(), "archive held candidate") {
		t.Errorf("a missing patch is reported: %v", err)
	}
	if len(saved) != 1 || saved[0].Base != "abc" {
		t.Fatalf("saved: %+v", saved)
	}
	if b, _ := os.ReadFile(saved[0].Patch); string(b) != "diff one" {
		t.Errorf("copied patch: %q", b)
	}
	file := filepath.Join(t.TempDir(), "a-file")
	os.WriteFile(file, nil, 0o600)
	if _, err := archiveCandidates(filepath.Join(file, "sub"), run, outcomes); err == nil {
		t.Error("archiving under a file worked")
	}
	ro := filepath.Join(t.TempDir(), "ro")
	os.MkdirAll(ro, 0o500)
	if os.Geteuid() != 0 {
		if _, err := copyCandidatePatch(ro, filepath.Join(run, "t1.patch")); err == nil {
			t.Error("copied into a read-only folder")
		}
	}
}
