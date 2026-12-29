// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A model that keeps sending a write cut off at the output limit is told
// why, warned when it keeps failing, and stopped after maxFailStreak
// failures in a row, its work kept like a turn limit's.
func TestStuckLoopIsStoppedEarly(t *testing.T) {
	dir := writeTree(t, map[string]string{"a.txt": "x\n"})
	s := &script{next: func(n int, _ []hMsg) hTurn {
		return hTurn{Calls: []hCall{{ID: "w", Name: "write_file", Args: `{"path": "big.tsx", "content": "line ` + strings.Repeat("x", n) + `...`}}, Truncated: true}
	}}
	var events []HarnessEvent
	h := testHarness()
	h.maxTurns = 40
	res, err := h.run(context.Background(), s, Request{Dir: dir, Prompt: "write it", Trace: func(e HarnessEvent) { events = append(events, e) }})
	if !errors.Is(err, ErrTurnLimit) || !strings.Contains(err.Error(), "8 tool calls in a row failed") {
		t.Fatalf("err: %v", err)
	}
	if len(s.seen) != maxFailStreak || res.Harness.Stuck != 1 {
		t.Errorf("turns: %d stuck=%d", len(s.seen), res.Harness.Stuck)
	}
	first := lastTool(s.seen[1]).Text
	if !strings.Contains(first, "cut off at the output token limit") {
		t.Errorf("the model is told about the cut: %s", first)
	}
	warned := lastTool(s.seen[maxFailStreak/2]).Text
	if !strings.Contains(warned, "Your last several tool calls all failed") {
		t.Errorf("the warning comes half way: %s", warned)
	}
	var detail string
	for _, e := range events {
		if e.Kind == "tool" && e.Err {
			detail = e.Detail
		}
	}
	if !strings.Contains(detail, "not valid JSON") {
		t.Errorf("a failed call's event says why: %q", detail)
	}
	if Retryable(err) || Transport(err) {
		t.Error("a stuck call is neither retried nor a transport failure")
	}
}

// One call that works resets the count.
func TestFailStreakResets(t *testing.T) {
	dir := writeTree(t, map[string]string{"a.txt": "x\n"})
	s := &script{next: func(n int, _ []hMsg) hTurn {
		if n > 20 {
			return hTurn{Text: "done"}
		}
		if n%5 == 0 {
			return hTurn{Calls: []hCall{call("read_file", map[string]any{"path": "a.txt"})}}
		}
		return hTurn{Calls: []hCall{call("read_file", map[string]any{"path": "missing.txt"})}}
	}}
	h := testHarness()
	h.maxTurns = 40
	if _, err := h.run(context.Background(), s, Request{Dir: dir, Prompt: "p"}); err != nil {
		t.Fatalf("a call that keeps recovering was stopped: %v", err)
	}
}

// A write or edit that fails for an unnamed reason is kept in the stats.
func TestOtherFailureIsKept(t *testing.T) {
	dir := writeTree(t, map[string]string{"a.txt": "x\n"})
	os.MkdirAll(filepath.Join(dir, "adir"), 0o755)
	s := &script{next: func(n int, _ []hMsg) hTurn {
		if n == 1 {
			return hTurn{Calls: []hCall{call("write_file", map[string]any{"path": "adir", "content": "x"})}}
		}
		return hTurn{Text: "done"}
	}}
	res, _ := testHarness().run(context.Background(), s, Request{Dir: dir, Prompt: "p"})
	if res.Harness.EditFailures["other"] != 1 || !strings.Contains(res.Harness.OtherFailure, "write_file") || !strings.Contains(res.Harness.OtherFailure, "adir") {
		t.Errorf("stats: %+v", res.Harness)
	}
	var total HarnessStats
	total.Add(res.Harness)
	if total.OtherFailure == "" {
		t.Error("Add keeps it")
	}
}

func TestBrowserPathsReachChecks(t *testing.T) {
	env := ShellEnvironment([]string{"PLAYWRIGHT_BROWSERS_PATH=/opt/pw", "NODE_EXTRA_CA_CERTS=/ca.pem", "OPENROUTER_API_KEY=secret"}, nil)
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PLAYWRIGHT_BROWSERS_PATH=/opt/pw") || !strings.Contains(joined, "NODE_EXTRA_CA_CERTS") || strings.Contains(joined, "secret") {
		t.Errorf("env: %v", env)
	}
}
