// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/gates"
	"github.com/chasehammett/relay/internal/proof"
)

func findingOf(v Verdict, id string) *RequirementFinding {
	for i := range v.Requirements {
		if v.Requirements[i].ID == id {
			return &v.Requirements[i]
		}
	}
	return nil
}

func evidenceFor(f *RequirementFinding, ref string) *Evidence {
	for i := range f.Evidence {
		if f.Evidence[i].Ref == ref {
			return &f.Evidence[i]
		}
	}
	return nil
}

// Two export workers. Export A is built twice (two tasks both land it),
// export B's worker fails, and the verifier claims both exports are done.
// Relay must not accept that: R2 becomes unverified, and the receipt names
// the artifact that was never produced and the task that failed.
func TestExportWorkersFalseCompletionClaim(t *testing.T) {
	plan := `{"summary":"two exports","tasks":[
		{"id":"a1","title":"export A","instructions":"x","acceptance":"y"},
		{"id":"a2","title":"export A again","instructions":"x","acceptance":"y"},
		{"id":"b","title":"export B","instructions":"x","acceptance":"y"}]}`
	w := &worker{do: func(task string, _ int, dir string) error {
		switch task {
		case "a1", "a2":
			return writeFile(dir, "export_a.txt", "id,total\n1,10\n")
		default:
			return errors.New("export B: connection refused")
		}
	}}
	claim := `{"pass": true, "summary": "Both exports are done, as the workers reported.",
	 "requirements": [
	  {"id": "R1", "text": "export A", "status": "satisfied", "evidence": ["file:export_a.txt:1", "artifact:exports/a.csv"]},
	  {"id": "R2", "text": "export B", "status": "satisfied", "evidence": ["artifact:exports/b.csv", "task:b", "team:worker said done"]}],
	 "issues": []}`
	cfg := &config.Config{MaxRounds: 1, MaxAttempts: 1, Parallel: 1, VerifierEvidence: EvidenceStrict, Proof: &config.ProofSpec{
		Run:    `mkdir -p "$RELAY_PROOF_DIR/exports" && for x in a b; do [ -f export_$x.txt ] && cp export_$x.txt "$RELAY_PROOF_DIR/exports/$x.csv"; done; true`,
		Expect: []string{"exports/a.csv", "exports/b.csv"}}}
	f := setup(t, cfg, static("p", plan), w.agent("w"), nil, static("v", claim))
	rep, err := f.p.Run(context.Background(), "R1: export A to exports/a.csv\nR2: export B to exports/b.csv")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || rep.Verdict.Pass {
		t.Fatal("a false completion claim passed")
	}
	v := rep.Verdict
	if v.Evidence != VerdictUngrounded || v.CheckedAt == "" {
		t.Fatalf("verdict evidence %q checked_at %q", v.Evidence, v.CheckedAt)
	}
	r1, r2 := findingOf(v, "R1"), findingOf(v, "R2")
	if r1 == nil || r1.Status != Satisfied {
		t.Fatalf("R1 is shown by a changed line and its artifact: %+v", r1)
	}
	if e := evidenceFor(r1, "artifact:exports/a.csv"); e == nil || !strings.HasPrefix(e.Digest, "sha256:") {
		t.Errorf("artifact evidence carries no digest: %+v", e)
	}
	if r2 == nil || r2.Status != Unverified || r2.Claimed != Satisfied {
		t.Fatalf("R2 should be unverified, not %+v", r2)
	}
	if e := evidenceFor(r2, "artifact:exports/b.csv"); e == nil || e.Valid || !strings.Contains(e.Note, "never produced") {
		t.Errorf("the receipt does not name the missing artifact: %+v", e)
	}
	if e := evidenceFor(r2, "task:b"); e == nil || e.Support != "fail" {
		t.Errorf("the receipt does not show task b failed: %+v", e)
	}
	if e := evidenceFor(r2, "team:worker said done"); e == nil || e.Valid {
		t.Errorf("a worker's message was accepted as evidence: %+v", e)
	}
	if got := rep.Proof.MissingExpected(); len(got) != 1 || got[0] != "exports/b.csv" {
		t.Errorf("proof missing %v", got)
	}
}

// The smoke-benchmark shape: the change is right and the gates pass, but
// the verifier rejects it with nothing behind the rejection. The pass is
// still withheld (relay never weakens the gate), but the verdict is marked
// ungrounded and the next round is asked for proof, not a blind fix.
func TestUnsupportedRejectionIsUnverified(t *testing.T) {
	plan := `{"summary":"s","tasks":[{"id":"t1","title":"x","instructions":"x","acceptance":"y"}]}`
	w := &worker{do: func(_ string, _ int, dir string) error { return writeFile(dir, "fix.txt", "fixed\n") }}
	doubt := `{"pass": false, "summary": "I am not confident.",
	 "requirements": [{"id": "R1", "text": "fix it", "status": "violated", "evidence": ["gate:check"]}], "issues": []}`
	cfg := &config.Config{MaxRounds: 1, MaxAttempts: 1, VerifierEvidence: EvidenceStrict, Gates: []config.Gate{{Name: "check", Run: "test -f fix.txt"}}}
	f := setup(t, cfg, static("p", plan), w.agent("w"), nil, static("v", doubt))
	rep, err := f.p.Run(context.Background(), "fix it")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || !rep.GatesPassed {
		t.Fatalf("passed=%v gates=%v", rep.Passed, rep.GatesPassed)
	}
	r1 := findingOf(rep.Verdict, "R1")
	if rep.Verdict.Evidence != VerdictUngrounded || r1 == nil || r1.Status != Unverified || r1.Claimed != Violated {
		t.Fatalf("verdict %+v", rep.Verdict)
	}
	if len(rep.Verdict.Issues) != 1 || !strings.HasPrefix(rep.Verdict.Issues[0].Title, "Show that R1 is met") {
		t.Fatalf("issues %+v", rep.Verdict.Issues)
	}
}

func testCatalog(t *testing.T) *catalog {
	dir := t.TempDir()
	if err := writeFile(dir, "calc.go", "package calc\n\nfunc Clamp() {}\n"); err != nil {
		t.Fatal(err)
	}
	diff := "diff --git a/calc.go b/calc.go\n--- a/calc.go\n+++ b/calc.go\n@@ -1,2 +1,3 @@\n package calc\n \n+func Clamp() {}\n"
	gres := []gates.Result{{Name: "test", Passed: true, Output: "=== RUN   TestClamp\n--- PASS: TestClamp\nok"}, {Name: "lint", Passed: false, Output: "lint failed"}}
	pr := &proof.Proof{Digests: map[string]string{"report.xml": "sha256:ab"}, Expect: []string{"report.xml"}, OK: true, Files: []string{"report.xml"}, Command: "x"}
	return newCatalog(dir, "0123456789abcdef", gres, pr, diff, []Outcome{{Task: Task{ID: "t1"}, Status: StatusMerged}}, "R1: clamp\nR2: lint clean",
		[]Event{{ID: "e1a2b3c4d5e6", Kind: "task", Task: "t1", From: TaskRunning, To: StatusMerged}, {ID: "f00000000000", Kind: "task", Task: "t2", From: TaskRunning, To: StatusFailed}})
}

func TestEvidenceResolution(t *testing.T) {
	c := testCatalog(t)
	if err := writeFile(c.dir, "other.go", "package calc\n\n// untouched\n"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		ref, support string
		valid        bool
	}{
		{"file:calc.go:3", "changed", true},
		{"file:calc.go:1", "near", true},    // two lines above the change
		{"file:calc.go:9", "", false},       // past the end
		{"file:../etc/passwd:1", "", false}, // outside the checkout
		{"file:.git/config:1", "", false},   // relay's and git's own files
		{"gate:test", "pass", true},
		{"gate:lint", "fail", true},
		{"gate:deploy", "", false}, // never ran
		{"test:TestClamp", "pass", true},
		{"test:TestNeverRan", "", false}, // an unexecuted test
		{"artifact:report.xml", "pass", true},
		{"artifact:coverage.out", "", false},
		{"task:t1", "pass", true},
		{"event:e1a2b3c4d5e6", "pass", true},
		{"event:f00000000000", "fail", true},
		{"event:000000000000", "", false},        // never recorded
		{"worker:t1 said it is done", "", false}, // not evidence
	}
	for _, tc := range cases {
		e := c.resolve(tc.ref)
		if e.Valid != tc.valid || (tc.valid && e.Support != tc.support) {
			t.Errorf("%s: valid=%v support=%q (%s), want %v %q", tc.ref, e.Valid, e.Support, e.Note, tc.valid, tc.support)
		}
	}
}

func TestSettleRules(t *testing.T) {
	c := testCatalog(t)
	sat := func(ev ...string) wireFinding { return wireFinding{ID: "R1", Status: Satisfied, Evidence: ev} }
	lint := wireFinding{ID: "R2", Status: Violated, Evidence: []string{"gate:lint"}}
	for _, tc := range []struct {
		name   string
		r1     wireFinding
		mode   string
		status string
	}{
		{"changed line and passing gate", sat("file:calc.go:3", "gate:test"), EvidenceLenient, Satisfied},
		{"gate only, no changed line", sat("gate:test"), EvidenceLenient, Unverified},
		{"changed line, nothing ran", sat("file:calc.go:3"), EvidenceLenient, Unverified},
		{"cites a failed gate", sat("file:calc.go:3", "gate:test", "gate:lint"), EvidenceLenient, Unverified},
		{"invented line", sat("file:calc.go:99", "gate:test"), EvidenceLenient, Unverified},
		{"real evidence plus an invented artifact", sat("file:calc.go:3", "gate:test", "artifact:coverage.out"), EvidenceLenient, Unverified},
		{"strict: whole gate is not enough", sat("file:calc.go:3", "gate:test"), EvidenceStrict, Unverified},
		{"a line next to the change", sat("file:calc.go:2", "gate:test"), EvidenceLenient, Satisfied},
		{"strict: a line next to the change is not the change", sat("file:calc.go:2", "test:TestClamp"), EvidenceStrict, Unverified},
		{"strict: named test", sat("file:calc.go:3", "test:TestClamp"), EvidenceStrict, Satisfied},
		{"strict: artifact", sat("file:calc.go:3", "artifact:report.xml"), EvidenceStrict, Satisfied},
		{"unknown status", wireFinding{ID: "R1", Status: "done", Evidence: []string{"file:calc.go:3", "gate:test"}}, EvidenceLenient, Unverified},
	} {
		v := settle(wireVerdict{Pass: true, Requirements: []wireFinding{tc.r1, lint}}, c, tc.mode)
		if got := findingOf(v, "R1").Status; got != tc.status {
			t.Errorf("%s: R1 %s, want %s (%s)", tc.name, got, tc.status, findingOf(v, "R1").Why)
		}
		if findingOf(v, "R2").Status != Violated || v.Pass {
			t.Errorf("%s: a violated requirement must hold and fail the verdict", tc.name)
		}
	}
	// A requirement the goal marks [regression] is existing behaviour: a
	// named test that ran shows it without a changed line; a whole gate does
	// not, and neither does a failed test.
	reg := newCatalog(c.dir, "abc", []gates.Result{{Name: "test", Passed: true, Output: "--- PASS: TestClamp (0.00s)\n--- FAIL: TestOld (0.00s)\n"}}, nil, "", nil,
		"R1: clamp\nR2 [regression]: inside values unchanged", nil)
	for ev, want := range map[string]string{"test:TestClamp": Satisfied, "gate:test": Unverified, "test:TestOld": Unverified} {
		v := settle(wireVerdict{Pass: true, Requirements: []wireFinding{{ID: "R2", Status: Satisfied, Evidence: []string{ev}}}}, reg, EvidenceStrict)
		if got := findingOf(v, "R2"); got.Status != want || got.Text != "inside values unchanged" {
			t.Errorf("regression R2 citing %s: %s (%s), want %s", ev, got.Status, got.Why, want)
		}
	}
	// A requirement the goal declares and the verifier skipped is unverified.
	v := settle(wireVerdict{Pass: true, Requirements: []wireFinding{sat("file:calc.go:3", "gate:test")}}, c, EvidenceLenient)
	if r2 := findingOf(v, "R2"); r2 == nil || r2.Status != Unverified || v.Pass {
		t.Fatalf("skipped requirement: %+v pass=%v", r2, v.Pass)
	}
	// All satisfied with evidence: the verdict passes, grounded.
	c.goalIDs = []string{"R1"}
	v = settle(wireVerdict{Pass: true, Requirements: []wireFinding{sat("file:calc.go:3", "gate:test")}}, c, EvidenceLenient)
	if !v.Pass || v.Evidence != VerdictGrounded || len(v.Issues) != 0 {
		t.Fatalf("grounded pass: %+v", v)
	}
	// No requirements at all: lenient keeps the old behaviour but says so;
	// strict refuses a pass that rests on the verifier's word.
	c.goalIDs = nil
	if v := settle(wireVerdict{Pass: true}, c, EvidenceLenient); !v.Pass || v.Evidence != VerdictNoEvidence {
		t.Fatalf("lenient, no requirements: %+v", v)
	}
	if v := settle(wireVerdict{Pass: true}, c, EvidenceStrict); v.Pass {
		t.Fatal("strict mode passed a verdict with no evidence")
	}
}

func TestChangedLines(t *testing.T) {
	diff := "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,4 @@\n a\n-b\n+B\n+C\n d\n@@ -10,1 +11,2 @@\n z\n+y\ndiff --git a/new.txt b/new.txt\nnew file mode 100644\n--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1,1 @@\n+hello\ndiff --git a/gone.txt b/gone.txt\n--- a/gone.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-bye\n"
	got := changedLines(diff)
	want := map[string][]int{"x.go": {2, 3, 12}, "new.txt": {1}}
	for f, lines := range want {
		for _, l := range lines {
			if !got[f][l] {
				t.Errorf("%s:%d not marked changed: %v", f, l, got[f])
			}
		}
		if len(got[f]) != len(lines) {
			t.Errorf("%s: %v, want %v", f, got[f], lines)
		}
	}
	if _, ok := got["gone.txt"]; ok {
		t.Error("a deleted file has no new lines")
	}
}

// A requirement the goal numbers is judged in the goal's words, so the
// verdict cites the exact instruction, not the verifier's paraphrase; and
// every task event a run emits carries a content id a verdict can cite.
func TestGoalWordsAndEventIDs(t *testing.T) {
	c := testCatalog(t)
	v := settle(wireVerdict{Pass: true, Requirements: []wireFinding{{ID: "R1", Text: "make clamping work, roughly", Status: Satisfied,
		Evidence: []string{"file:calc.go:3", "gate:test"}}}}, c, EvidenceLenient)
	if r1 := findingOf(v, "R1"); r1.Text != "clamp" {
		t.Errorf("R1 text %q, want the goal's own words", r1.Text)
	}
	if r2 := findingOf(v, "R2"); r2.Text != "lint clean" {
		t.Errorf("skipped R2 should still carry the goal's words, got %q", r2.Text)
	}
	plan := `{"summary":"s","tasks":[{"id":"t1","title":"x","instructions":"x","acceptance":"y"}]}`
	w := &worker{do: func(_ string, _ int, dir string) error { return writeFile(dir, "f.txt", "x\n") }}
	f := setup(t, &config.Config{MaxRounds: 1}, static("p", plan), w.agent("w"), nil, static("v", pass))
	if _, err := f.p.Run(context.Background(), "goal"); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, e := range f.p.recordedEvents() {
		if len(e.ID) != 12 || ids[e.ID] {
			t.Fatalf("event id %q missing or repeated", e.ID)
		}
		ids[e.ID] = true
	}
	if len(ids) == 0 {
		t.Fatal("no events recorded")
	}
}

// With no verifier_evidence set, a run is strict: a verifier that passes
// the change without judging any requirement does not pass the run, and one
// that cites a line it changed and a test the gate named does.
func TestDefaultEvidenceIsStrict(t *testing.T) {
	plan := `{"summary":"s","tasks":[{"id":"t1","title":"x","instructions":"x","acceptance":"y"}]}`
	w := &worker{do: func(_ string, _ int, dir string) error { return writeFile(dir, "fix.txt", "fixed\n") }}
	gate := []config.Gate{{Name: "check", Run: "test -f fix.txt && echo 'PASS TestFixExists'"}}
	f := setup(t, &config.Config{MaxRounds: 1, MaxAttempts: 1, Gates: gate}, static("p", plan), w.agent("w"), nil, static("v", pass))
	f.p.Cfg.VerifierEvidence = "" // the default, not the test helper's lenient
	rep, err := f.p.Run(context.Background(), "fix it")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || rep.Verdict.Evidence != VerdictNoEvidence {
		t.Fatalf("an evidence-free pass was accepted by default: passed=%v evidence=%q", rep.Passed, rep.Verdict.Evidence)
	}
	grounded := `{"pass": true, "summary": "done", "requirements": [{"id": "R1", "text": "fix it", "status": "satisfied", "evidence": ["file:fix.txt:1", "test:TestFixExists"]}], "issues": []}`
	f = setup(t, &config.Config{MaxRounds: 1, MaxAttempts: 1, Gates: gate}, static("p", plan), w.agent("w"), nil, static("v", grounded))
	f.p.Cfg.VerifierEvidence = ""
	if rep, err = f.p.Run(context.Background(), "fix it"); err != nil || !rep.Passed {
		t.Fatalf("a grounded pass was refused: passed=%v err=%v %+v", rep.Passed, err, rep.Verdict.Requirements)
	}
}

// The evidence list names the tests the gates ran, so a verifier can cite
// one in strict mode instead of guessing.
func TestCatalogListsTestsTheGatesRan(t *testing.T) {
	gres := []gates.Result{
		{Name: "go", Passed: true, Output: "=== RUN   TestClamp\n--- PASS: TestClamp (0.00s)\n--- FAIL: TestFlaky (0.00s)\nok"},
		{Name: "vitest", Passed: true, Output: " ✓ src/cart.test.ts > cart > rejects a negative quantity 3ms\n"},
		{Name: "pytest", Passed: true, Output: "tests/test_a.py::test_round PASSED\n"},
	}
	c := newCatalog(t.TempDir(), "abc", gres, nil, "", nil, "", nil)
	p := c.prompt()
	for _, want := range []string{"- test:TestClamp  (passed in gate go)", "- test:TestFlaky  (FAILED in gate go)",
		"- test:src/cart.test.ts > cart > rejects a negative quantity  (passed in gate vitest)", "- test:tests/test_a.py::test_round  (passed in gate pytest)"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if e := c.resolve("test:TestFlaky"); !e.Valid || e.Support != "fail" {
		t.Errorf("a test the output lists as failed cannot support a pass: %+v", e)
	}
	if e := c.resolve("test:src/cart.test.ts > cart > rejects a negative quantity"); !e.Valid || e.Support != "pass" {
		t.Errorf("a listed vitest test should resolve: %+v", e)
	}
}

// A planner that never gives a usable plan (gpt-oss returned an empty plan
// twice in the benchmark) no longer ends the run with nothing: one worker
// takes the whole goal.
func TestEmptyPlanFallsBackToOneWorker(t *testing.T) {
	w := &worker{do: func(task string, _ int, dir string) error { return writeFile(dir, "done.txt", task+"\n") }}
	f := setup(t, &config.Config{MaxRounds: 1}, static("p", `{"summary":"nothing","tasks":[]}`), w.agent("w"), nil, static("v", pass))
	rep, err := f.p.Run(context.Background(), "do the thing")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Passed || len(rep.Outcomes) != 1 || rep.Outcomes[0].Task.Instructions != "do the thing" {
		t.Fatalf("passed=%v outcomes=%+v", rep.Passed, rep.Outcomes)
	}
	if !strings.Contains(rep.Plan.Summary, "no usable plan") {
		t.Errorf("the report should say why one worker took the goal: %q", rep.Plan.Summary)
	}
}
