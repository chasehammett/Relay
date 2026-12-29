// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/workspace"

	"github.com/chasehammett/relay/internal/team"
)

// The shell side of the team channel, as a CLI agent inside a run uses it.
func TestTeamCommand(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "runs", "r1", "team.jsonl")
	b, err := team.Open(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "relay.json")
	os.WriteFile(cfg, []byte(`{"agents":{"opus":{"type":"cli","command":["sh","-c","echo use a buffered channel"]},
		"w":{"type":"cli","command":["true"]}},"roles":{"planner":"w","worker":"w","verifier":"w"},
		"team":{"enabled":true,"advisors":["opus"],"max_asks":1}}`), 0o600)
	t.Setenv(team.EnvBoard, boardPath)
	t.Setenv(team.EnvMember, "t2")
	t.Setenv(team.EnvAdvisors, "opus")
	t.Setenv(team.EnvMaxAsks, "1")
	t.Setenv(team.EnvConfig, cfg)
	b.Post(team.Message{From: "t1", Kind: team.KindClaim, Files: []string{"queue.go"}})
	b.Post(team.Message{From: "t1", Kind: team.KindNote, Text: "Queue now takes a context"})
	ctx := context.Background()
	var out bytes.Buffer
	sh := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := cmdTeamTo(ctx, args, &out); err != nil {
			t.Fatalf("relay team %v: %v", args, err)
		}
		return out.String()
	}

	if got := sh("read"); !strings.Contains(got, "t1 [note]: Queue now takes a context") {
		t.Fatalf("read: %s", got)
	}
	if got := sh("read"); !strings.Contains(got, "nothing new") {
		t.Fatalf("a second read shows only what is new: %s", got)
	}
	if got := sh("claim", "queue.go", "worker.go"); !strings.Contains(got, "t1 is already changing queue.go") || !strings.Contains(got, "claimed worker.go") {
		t.Fatalf("claim: %s", got)
	}
	sh("post", "-to", "t1", "-kind", "question", "does Push block when full?")
	if got := sh("ask", "-to", "opus", "should Push block?"); strings.TrimSpace(got) != "use a buffered channel" {
		t.Fatalf("ask: %q", got)
	}
	if err := cmdTeamTo(ctx, []string{"ask", "-to", "opus", "again?"}, &out); err == nil || !strings.Contains(err.Error(), "all 1 questions") {
		t.Fatalf("max_asks holds across processes: %v", err)
	}
	if err := cmdTeamTo(ctx, []string{"post", "-kind", "done", "x"}, &out); err == nil {
		t.Fatal("done is posted by relay, not by hand")
	}
	log := sh("log")
	for _, want := range []string{"t2 -> t1 [question]: does Push block", "t2 -> opus [question]", "opus -> t2 [answer]: use a buffered channel", "t2 [claim] (worker.go)"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
}

// An untrusted config is refused when nobody is at a terminal to ask, and
// relay trust records it.
func TestUntrustedConfigIsRefused(t *testing.T) {
	t.Setenv("RELAY_TRUST", "")
	t.Setenv("RELAY_TRUST_FILE", filepath.Join(t.TempDir(), "trusted.json"))
	cfg := filepath.Join(t.TempDir(), "relay.json")
	os.WriteFile(cfg, []byte(`{"agents":{"a":{"type":"cli","command":["true"]}},"roles":{"planner":"a","worker":"a","verifier":"a"}}`), 0o600)
	if _, err := loadTrusted(cfg); err == nil || !strings.Contains(err.Error(), "not trusted yet") {
		t.Fatalf("want a refusal, got %v", err)
	}
	if err := cmdTrust([]string{"-c", cfg}); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTrusted(cfg); err != nil {
		t.Fatalf("after relay trust: %v", err)
	}
}

// The team command's other paths: help, the latest board found from the
// checkout, posting as human outside a run, asks that go to a teammate,
// asks without a config, an advisor that fails, and log -follow stopping.
func TestTeamCommandEdges(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	t.Chdir(repo)
	for _, k := range []string{team.EnvBoard, team.EnvMember, team.EnvAdvisors, team.EnvMaxAsks, team.EnvConfig} {
		t.Setenv(k, "")
	}
	ctx := context.Background()
	var out bytes.Buffer
	if err := cmdTeamTo(ctx, nil, &out); err != nil || !strings.Contains(out.String(), "relay team log") {
		t.Fatalf("help: %v %s", err, out.String())
	}
	if err := cmdTeamTo(ctx, []string{"log"}, &out); err == nil || !strings.Contains(err.Error(), "no run with a team channel") {
		t.Fatalf("no board yet: %v", err)
	}
	for _, id := range []string{"old", "new"} {
		b, _ := team.Open(filepath.Join(workspace.StateDir(repo), "runs", id, "team.jsonl"))
		b.Post(team.Message{From: "t1", Kind: team.KindNote, Text: "from " + id})
		time.Sleep(20 * time.Millisecond)
	}
	out.Reset()
	if err := cmdTeamTo(ctx, []string{"log"}, &out); err != nil || !strings.Contains(out.String(), "from new") || strings.Contains(out.String(), "from old") {
		t.Fatalf("the newest board: %v %s", err, out.String())
	}
	out.Reset()
	if err := cmdTeamTo(ctx, []string{"post", "-run", "old", "-files", "a.go, b.go", "hello"}, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	cmdTeamTo(ctx, []string{"read", "-all", "-run", "old"}, &out)
	if !strings.Contains(out.String(), "human") || !strings.Contains(out.String(), "a.go") {
		t.Errorf("posted as human with files: %s", out.String())
	}
	for _, bad := range [][]string{{"post"}, {"claim"}, {"ask"}, {"ask", "-to", "x"}} {
		if err := cmdTeamTo(ctx, bad, &out); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	board := filepath.Join(workspace.StateDir(repo), "runs", "new", "team.jsonl")
	t.Setenv(team.EnvBoard, board)
	t.Setenv(team.EnvMember, "t2")
	out.Reset()
	if err := cmdTeamTo(ctx, []string{"ask", "-to", "t1", "what changed?"}, &out); err != nil || !strings.Contains(out.String(), "not an advisor") {
		t.Errorf("an ask to a teammate is posted: %v %s", err, out.String())
	}
	t.Setenv(team.EnvAdvisors, "opus")
	if err := cmdTeamTo(ctx, []string{"ask", "-to", "opus", "q?"}, &out); err == nil || !strings.Contains(err.Error(), team.EnvConfig) {
		t.Errorf("an ask outside a team run: %v", err)
	}
	cfg := filepath.Join(t.TempDir(), "relay.json")
	os.WriteFile(cfg, []byte(`{"agents":{"opus":{"type":"cli","command":["false"]},"w":{"type":"cli","command":["true"]}},
		"roles":{"planner":"w","worker":"w","verifier":"w"}}`), 0o600)
	t.Setenv(team.EnvConfig, cfg)
	if err := cmdTeamTo(ctx, []string{"ask", "-to", "opus", "q?"}, &out); err == nil || !strings.Contains(err.Error(), "could not answer") {
		t.Errorf("a failing advisor: %v", err)
	}
	os.WriteFile(cfg, []byte(`{broken`), 0o600)
	if err := cmdTeamTo(ctx, []string{"ask", "-to", "opus", "q?"}, &out); err == nil {
		t.Error("a broken config was used")
	}
	t.Setenv(team.EnvBoard, filepath.Join(repo, "nowhere.jsonl"))
	if err := cmdTeamTo(ctx, []string{"claim", "a.go"}, &out); err == nil {
		t.Error("a claim without a board")
	}
	t.Setenv(team.EnvBoard, board)
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out.Reset()
	if err := cmdTeamTo(cctx, []string{"log", "-follow"}, &out); err != nil || !strings.Contains(out.String(), "from new") {
		t.Errorf("log -follow: %v %s", err, out.String())
	}
	if got := safeName("a/b.c d\\e"); got != "a_b_c_d_e" {
		t.Errorf("safeName: %s", got)
	}
}
