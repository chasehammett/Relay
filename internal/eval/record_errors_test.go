// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/pipeline"
)

// A benchmark record must say why relay landed nothing: stray edits that
// were cleared before merging, and each failed task's error, redacted.
func TestOrchestrationRecordsStrayAndTaskErrors(t *testing.T) {
	rep := &pipeline.Report{Outcomes: []pipeline.Outcome{
		{Task: pipeline.Task{ID: "t1"}, Status: pipeline.StatusMerged, Stray: []string{"clamp.go", "notes.txt"}},
		{Task: pipeline.Task{ID: "t2"}, Status: pipeline.StatusFailed,
			Error: "merge relay/t2: git merge: exit status 128: fatal: token ghp_abcdefghijklmnopqrstuvwxyz0123456789 " + strings.Repeat("x", 400)},
		{Task: pipeline.Task{ID: "t3"}, Status: pipeline.StatusSkipped},
	}}
	o := orchestrationFrom(rep)
	if o.StrayDiscarded != 2 || o.Landed != 1 || o.Failed != 1 || o.Skipped != 1 {
		t.Fatalf("counts: %+v", o)
	}
	if len(o.TaskErrors) != 1 || !strings.HasPrefix(o.TaskErrors[0], "t2: merge relay/t2") {
		t.Fatalf("task errors: %q", o.TaskErrors)
	}
	if strings.Contains(o.TaskErrors[0], "ghp_abcdefghijklmnopqrstuvwxyz0123456789") || len([]rune(o.TaskErrors[0])) > 320 {
		t.Fatalf("error not redacted or clipped: %q", o.TaskErrors[0])
	}
}
