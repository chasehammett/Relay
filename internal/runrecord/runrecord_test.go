// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package runrecord

// RLY-LC-02: every disposition, stale and missing evidence, one record per
// checkpoint, an interrupted record kept after a later success, and no
// secret or absolute path in what is written.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/proof"
	"github.com/chasehammett/relay/internal/workspace"
)

// canary is a synthetic GitHub-shaped token. It must never reach a record.
var canary = "ghp_" + strings.Repeat("Cn4ry", 8)

type fixture struct {
	t    *testing.T
	repo *workspace.Repo
	w    *Writer
	tick time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "Dev"},
		{"config", "user.email", "dev@example.com"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		gitIn(t, dir, args...)
	}
	ctx := context.Background()
	repo, err := workspace.Open(ctx, dir, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close(context.Background()) })
	if err := os.MkdirAll(repo.RunDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, repo: repo, tick: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)}
	f.w = &Writer{Repo: repo, Now: func() time.Time { f.tick = f.tick.Add(time.Second); return f.tick },
		Meta: Meta{Workflow: "cli run", RelayVersion: "v0.9.0-test", Policy: "relay.json sha256:abc", NextAction: "`relay resume run-1`",
			Agents: []AgentRef{{Role: "worker", Name: "qwen", Type: "openai", Model: "qwen3-coder:30b", Harness: "relay"}}}}
	return f
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// land commits a change on the integration branch and returns its tip.
func (f *fixture) land(name string) string {
	if err := os.WriteFile(filepath.Join(f.repo.IntegDir, name), []byte(name+"\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	gitIn(f.t, f.repo.IntegDir, "add", name)
	gitIn(f.t, f.repo.IntegDir, "commit", "-qm", "land "+name)
	return gitIn(f.t, f.repo.IntegDir, "rev-parse", "HEAD")
}

func (f *fixture) report() *pipeline.Report {
	return &pipeline.Report{RunID: "run-1", Goal: "fix the clamp", Base: f.repo.Base, Integration: f.repo.Integration,
		Rounds: 1, StartedAt: f.tick, State: pipeline.RunRunning}
}

func (f *fixture) close(rep *pipeline.Report, runErr error) *RunOutcome {
	f.t.Helper()
	out, err := f.w.Close(context.Background(), rep, runErr)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func passed(rep *pipeline.Report, tip string) {
	rep.State, rep.Passed, rep.GatesPassed, rep.ChecksAt = pipeline.RunPassed, true, true, tip
	rep.Verdict = pipeline.Verdict{Pass: true, Summary: "looks right"}
	rep.Outcomes = []pipeline.Outcome{{Task: pipeline.Task{ID: "t1"}, Round: 1, Status: pipeline.StatusMerged, Attempts: 1, Agent: "qwen"}}
}

func TestVerifiedSuccessNeedsEveryPieceOfEvidence(t *testing.T) {
	f := newFixture(t)
	tip := f.land("clamp.go")
	rep := f.report()
	passed(rep, tip)
	out := f.close(rep, nil)
	if out.Disposition != VerifiedSuccess || out.Result != tip || out.Evidence.Local.Gates.Revision != tip {
		t.Fatalf("want verified success at %s: %+v", tip[:12], out)
	}
	if out.Contract != Contract || out.Repo == "" || out.Execution.Workers[0] != "qwen" || out.Usage.ElapsedMS <= 0 {
		t.Fatalf("identity or usage missing: %+v", out)
	}

	cases := []struct {
		name  string
		edit  func(*pipeline.Report, *Meta)
		land  bool
		dispo string
		why   string
	}{
		{"skipped verifier", func(r *pipeline.Report, _ *Meta) { r.VerifierSkipped, r.ChecksAt = true, "" }, true, Unknown, "without the gates and verifier"},
		{"empty diff", func(*pipeline.Report, *Meta) {}, false, Unknown, "does not differ from the base"},
		{"stale evidence", func(r *pipeline.Report, _ *Meta) { r.ChecksAt = r.Base }, true, Unknown, "the checks ran at"},
		{"missing proof", func(_ *pipeline.Report, m *Meta) { m.ProofRequired = true }, true, Unknown, "proof is not_run"},
		{"failed proof", func(r *pipeline.Report, m *Meta) { m.ProofRequired, r.Proof = true, &proof.Proof{OK: false} }, true, Unknown, "proof is fail"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			tip := ""
			if c.land {
				tip = f.land("clamp.go")
			}
			rep := f.report()
			passed(rep, tip)
			c.edit(rep, &f.w.Meta)
			out := f.close(rep, nil)
			if out.Disposition != c.dispo || !strings.Contains(out.Reason, c.why) {
				t.Fatalf("%s: got %s (%s)", c.name, out.Disposition, out.Reason)
			}
		})
	}
}

func TestFailuresAreAttributedToTheRightBoundary(t *testing.T) {
	cases := []struct {
		name   string
		land   bool
		edit   func(*pipeline.Report, string)
		runErr error
		dispo  string
	}{
		{"gates fail on the result", true, func(r *pipeline.Report, tip string) {
			r.State, r.ChecksAt = pipeline.RunFailed, tip
			r.Outcomes = []pipeline.Outcome{{Task: pipeline.Task{ID: "t1"}, Status: pipeline.StatusMerged}}
		}, nil, VerifiedRegression},
		{"merge failure next to a good patch", false, func(r *pipeline.Report, _ string) {
			r.State = pipeline.RunFailed
			r.Outcomes = []pipeline.Outcome{
				{Task: pipeline.Task{ID: "t1"}, Status: pipeline.StatusFailed, FailedAt: "merge", Error: "merge relay/t1: fatal: refusing"},
				{Task: pipeline.Task{ID: "t2"}, Status: pipeline.StatusFailed, Candidate: &workspace.Candidate{Patch: "candidates/t2.patch"}},
			}
		}, nil, HarnessFailure},
		{"model changed nothing", false, func(r *pipeline.Report, _ string) {
			r.State, r.VerifierSkipped = pipeline.RunFailed, true
			r.Outcomes = []pipeline.Outcome{{Task: pipeline.Task{ID: "t1"}, Status: pipeline.StatusFailed, Error: "turn limit reached"}}
		}, nil, ModelToolFailure},
		{"budget stop", true, func(r *pipeline.Report, _ string) { r.State = pipeline.RunFailed }, pipeline.ErrBudget, Denied},
		{"endpoint down", false, func(r *pipeline.Report, _ string) { r.State = pipeline.RunFailed },
			&agent.HTTPError{Status: 503, URL: "http://127.0.0.1:8080/v1", Body: "overloaded"}, InfraFailure},
		{"ctrl-c", true, func(r *pipeline.Report, _ string) { r.State = pipeline.RunInterrupted }, context.Canceled, Interrupted},
		{"verifier withheld a pass", true, func(r *pipeline.Report, tip string) {
			r.State, r.GatesPassed, r.ChecksAt = pipeline.RunFailed, true, tip
			r.Verdict = pipeline.Verdict{Summary: "misses the lower bound"}
			r.Outcomes = []pipeline.Outcome{{Task: pipeline.Task{ID: "t1"}, Status: pipeline.StatusMerged}}
		}, nil, Unknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			tip := ""
			if c.land {
				tip = f.land("clamp.go")
			}
			rep := f.report()
			c.edit(rep, tip)
			out := f.close(rep, c.runErr)
			if out.Disposition != c.dispo {
				t.Fatalf("got %s (%s), want %s", out.Disposition, out.Reason, c.dispo)
			}
			if c.dispo == HarnessFailure && (out.Evidence.Integration.MergeFailures != 1 || out.Evidence.Integration.HeldCandidates != 1) {
				t.Fatalf("the merge failure and the held model output must both show: %+v", out.Evidence.Integration)
			}
		})
	}
}

func TestOneRecordPerCheckpointAndHistoryIsKept(t *testing.T) {
	f := newFixture(t)
	f.land("a.txt")
	rep := f.report()
	rep.State = pipeline.RunInterrupted
	first := f.close(rep, context.Canceled)
	again := f.close(rep, context.Canceled) // re-export of the same checkpoint
	if again.ID != first.ID || len(records(t, f)) != 1 {
		t.Fatalf("re-closing a checkpoint made a second record: %s vs %s", first.ID, again.ID)
	}

	// A resume later finishes the run: a new checkpoint, a new record.
	tip := f.land("b.txt")
	passed(rep, tip)
	final := f.close(rep, nil)
	all := records(t, f)
	if final.ID == first.ID || final.Previous != first.ID || len(all) != 2 {
		t.Fatalf("want two records linked by previous: %+v", all)
	}
	if all[0].ID != first.ID || all[0].Disposition != Interrupted || final.Disposition != VerifiedSuccess {
		t.Fatalf("the interrupted record must survive the later success: %+v", all)
	}
}

func records(t *testing.T, f *fixture) []RunOutcome {
	t.Helper()
	all, err := Outcomes(f.w.Dir())
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestRecordsCarryNoSecretsOrAbsolutePaths(t *testing.T) {
	f := newFixture(t)
	rep := f.report()
	rep.Goal = "fix the clamp; deploy key " + canary
	rep.State = pipeline.RunFailed
	rep.Verdict.Issues = []pipeline.Issue{{Title: "leaks " + canary}}
	rep.Outcomes = []pipeline.Outcome{{Task: pipeline.Task{ID: "t1"}, Round: 1, Status: pipeline.StatusFailed, FailedAt: "merge",
		Error: fmt.Sprintf("merge failed in %s/.relay/worktrees/t1 with token %s", f.repo.Root, canary)}}
	out := f.close(rep, nil)

	view, _ := os.ReadFile(filepath.Join(f.w.Dir(), ViewFile))
	rec, _ := os.ReadFile(filepath.Join(f.w.Dir(), OutcomesDir, out.ID+".json"))
	for name, b := range map[string][]byte{"RUN.md": view, "outcome": rec} {
		if strings.Contains(string(b), canary) {
			t.Errorf("%s holds the canary token", name)
		}
		if strings.Contains(string(b), f.repo.Root) {
			t.Errorf("%s holds the repository's absolute path", name)
		}
	}
	if !strings.Contains(out.Reason, "<repo>/.relay/worktrees/t1") {
		t.Fatalf("the reason should keep the path relative to the repository: %s", out.Reason)
	}
}

func TestRecordFilesArePrivate(t *testing.T) {
	f := newFixture(t)
	rep := f.report()
	rep.State = pipeline.RunInterrupted
	out := f.close(rep, context.Canceled)
	for _, name := range []string{ViewFile, filepath.Join(OutcomesDir, out.ID+".json")} {
		st, err := os.Stat(filepath.Join(f.w.Dir(), name))
		if err != nil || st.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: %v %v", name, st.Mode(), err)
		}
	}
}

func TestRunViewSaysWhereTheRunIsAndWhatIsNext(t *testing.T) {
	f := newFixture(t)
	rep := f.report()
	rep.RoundTasks = []pipeline.Task{{ID: "a"}, {ID: "b"}}
	tip := f.land("a.txt")
	rep.Outcomes = []pipeline.Outcome{{Task: pipeline.Task{ID: "a"}, Round: 1, Status: pipeline.StatusMerged, Attempts: 1}}
	if err := f.w.Checkpoint(rep); err != nil {
		t.Fatal(err)
	}
	view, _ := os.ReadFile(filepath.Join(f.w.Dir(), ViewFile))
	for _, want := range []string{"# Run run-1", "Relay never reads this file", "| Phase | running, round 1 |",
		"at `" + tip[:12] + "`", "r1 `a` merged", "r1 `b` pending", "gates: not run yet", "`relay resume run-1`", "`report.json`: the checkpoint"} {
		if !strings.Contains(string(view), want) {
			t.Errorf("RUN.md lacks %q:\n%s", want, view)
		}
	}
	// The checkpoint was saved with it, and it is what resume reads.
	var back pipeline.Report
	b, _ := os.ReadFile(filepath.Join(f.w.Dir(), ReportFile))
	if err := json.Unmarshal(b, &back); err != nil || back.RunID != "run-1" || len(back.Outcomes) != 1 {
		t.Fatalf("report.json: %v %+v", err, back)
	}
}

// RUN.md shows each requirement as relay checked it: the citation, whether
// it held up, and what is missing.
func TestRunViewShowsCheckedRequirements(t *testing.T) {
	f := newFixture(t)
	rep := f.report()
	rep.Verdict = pipeline.Verdict{Evidence: pipeline.VerdictUngrounded, CheckedAt: "0123456789abcdef",
		Requirements: []pipeline.RequirementFinding{
			{ID: "R1", Text: "export A", Status: pipeline.Satisfied,
				Evidence: []pipeline.Evidence{{Ref: "artifact:exports/a.csv", Valid: true, Note: "proof file present"}}},
			{ID: "R2", Text: "export B", Status: pipeline.Unverified, Claimed: pipeline.Satisfied, Why: "cites evidence that does not exist",
				Missing: "exports/b.csv", Evidence: []pipeline.Evidence{{Ref: "artifact:exports/b.csv", Note: "expected artifact was never produced"}}},
		}}
	if err := f.w.Checkpoint(rep); err != nil {
		t.Fatal(err)
	}
	view, _ := os.ReadFile(filepath.Join(f.w.Dir(), ViewFile))
	for _, want := range []string{"## Requirements", "verdict evidence: **ungrounded**", "**R2** unverified: export B (verifier said satisfied",
		"`artifact:exports/b.csv` does not check out: expected artifact was never produced", "missing: exports/b.csv"} {
		if !strings.Contains(string(view), want) {
			t.Errorf("RUN.md lacks %q:\n%s", want, view)
		}
	}
}
