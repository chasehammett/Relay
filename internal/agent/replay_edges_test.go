// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/workspace"
)

type describedAgent struct{ stub }

func (describedAgent) Provider() string { return "p" }
func (describedAgent) Model() string    { return "m" }

type stub struct {
	out string
	err error
}

func (s stub) Name() string { return "s" }
func (s stub) Run(context.Context, Request) (Result, error) {
	return Result{Output: s.out}, s.err
}

// Recording and replay at their edges: a recorded failure replays as the
// same kind of error, a broken or missing file does not open, a call the
// recording lacks is reported, and a patch that no longer applies fails.
func TestFixtureEdges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "fx.jsonl")
	fx, err := CreateFixture(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rec := Recorder{Agent: describedAgent{stub{err: fmt.Errorf("dial tcp: %w", ErrUnavailable)}}, Fixture: fx}
	if rec.Provider() != "p" || rec.Model() != "m" {
		t.Error("a describer passes through")
	}
	if (Recorder{Agent: stub{}}).Provider() != "" || (Recorder{Agent: stub{}}).Model() != "" {
		t.Error("a plain agent has no provider")
	}
	rec.Run(ctx, Request{Role: "worker", Task: "t1"})
	(Recorder{Agent: stub{err: errors.New("bad answer")}, Fixture: fx}).Run(ctx, Request{Role: "worker", Task: "t2"})
	fx.Close()
	fx.Close()

	os.WriteFile(path, append(mustRead(t, path), []byte("\n\n")...), 0o644)
	play, err := OpenFixture(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (Replay{ID: "s", Fixture: play}).Run(ctx, Request{Role: "worker", Task: "t1"}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a transport failure replays as unavailable: %v", err)
	}
	if _, err := (Replay{ID: "s", Fixture: play}).Run(ctx, Request{Role: "worker", Task: "t2"}); err == nil || errors.Is(err, ErrUnavailable) {
		t.Errorf("a model failure replays as itself: %v", err)
	}
	if _, err := (Replay{ID: "s", Fixture: play}).Run(ctx, Request{Role: "worker", Task: "t3"}); !errors.Is(err, ErrNotRecorded) {
		t.Errorf("an unrecorded call: %v", err)
	}
	if len(play.Unused()) != 0 {
		t.Errorf("unused: %v", play.Unused())
	}
	bad := filepath.Join(dir, "bad.jsonl")
	os.WriteFile(bad, []byte("{broken\n"), 0o644)
	if _, err := OpenFixture(bad); err == nil {
		t.Error("a broken fixture opened")
	}
	if _, err := OpenFixture(filepath.Join(dir, "none.jsonl")); err == nil {
		t.Error("a missing fixture opened")
	}
	file := filepath.Join(dir, "a-file")
	os.WriteFile(file, nil, 0o644)
	if _, err := CreateFixture(filepath.Join(file, "x.jsonl")); err == nil {
		t.Error("a fixture was created under a file")
	}
	patched := &FixtureFile{recs: map[string][]Recording{callKey("s", "worker", "p"): {{Patch: "diff --git a/x b/x\nnot a patch\n"}}}, used: map[string]int{}}
	repo := t.TempDir()
	workspace.Git(ctx, workspace.GitCmd{Dir: repo}, "init", "-q")
	if _, err := (Replay{ID: "s", Fixture: patched}).Run(ctx, Request{Role: "worker", Task: "p", Dir: repo}); err == nil || !strings.Contains(err.Error(), "replaying recorded change") {
		t.Errorf("a patch that does not apply: %v", err)
	}
	if treeOf(ctx, "") != "" || treeOf(ctx, t.TempDir()) != "" {
		t.Error("treeOf outside a checkout")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
