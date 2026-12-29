// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// relay qualify: decide whether a task's grading can be trusted before any
// solver is scored on it.

package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"
)

// QualifyOptions tune qualification. Every grade runs the task's own tests
// locally; nothing calls a model.
type QualifyOptions struct {
	Runs     int           // grades of gold, known-bad and alternative patches; default 2
	MaxHunks int           // gold hunks to drop one at a time; default 20, negative skips
	Timeout  time.Duration // per test run
	Log      io.Writer
	now      func() time.Time
}

// Which findings decide which verdict. Anything else is a warning.
var (
	rejectCodes       = []string{CodeGoldFails, CodeEmptyResolves, CodeTestsDeletable, CodeWeakTests, CodeOverfitsGold}
	inconclusiveCodes = []string{CodeFlaky, CodeInfrastructure, CodeBadProbe, CodeUntested, CodeUnknownTest, CodeStatementLeak, CodeStateDrift, CodeInterfaceUnstated}
)

// Qualify grades the case's probes against the task's hidden tests and
// returns the verdict with its evidence. It records the qualification on c
// (keeping the previous one in History if anything changed).
//
// The probes, in order:
//  1. static checks: requirement coverage, and whether the task text leaks
//     hidden test names, hidden assertions or the gold fix
//  2. gold, graded Runs times: must resolve every time
//  3. an empty patch and the delete-tests oracle: must not resolve
//  4. each known-bad fix: must not resolve, or the tests are weak
//  5. each accepted alternative: must resolve, or the tests overfit gold
//  6. gold with one hunk dropped, per hunk: a pass means that hunk is not
//     checked by any test (a warning, since some hunks are cosmetic)
func Qualify(ctx context.Context, in *Instance, c *Case, o QualifyOptions) Qualification {
	if o.Runs <= 0 {
		o.Runs = 2
	}
	if o.MaxHunks == 0 {
		o.MaxHunks = 20
	}
	if o.now == nil {
		o.now = time.Now
	}
	qu := &qualifier{ctx: ctx, in: in, c: c, o: o, q: Qualification{Inputs: caseInputs(in, c), At: o.now().UTC()}}
	for _, f := range requirementFindings(in, c) {
		qu.add(f)
	}
	shown := *in
	shown.ProblemStatement = TaskText(in, c) // what solvers will read
	for _, f := range LeakFindings(&shown) {
		qu.add(f)
	}
	for _, f := range InterfaceFindings(in, shown.ProblemStatement) {
		qu.add(f)
	}
	if qu.gold() && ctx.Err() == nil {
		qu.baselines()
		qu.states()
		qu.knownBad()
		qu.alternatives()
		qu.hunks()
	}
	return o.finish(c, qu.q, ctx)
}

// qualifier runs one case's probes and collects their findings.
type qualifier struct {
	ctx context.Context
	in  *Instance
	c   *Case
	o   QualifyOptions
	q   Qualification
}

func (qu *qualifier) add(f Finding) {
	if slices.Contains(rejectCodes, f.Code) || slices.Contains(inconclusiveCodes, f.Code) {
		qu.q.Reasons = append(qu.q.Reasons, f)
	} else {
		qu.q.Warnings = append(qu.q.Warnings, f)
	}
}

func (qu *qualifier) grade(kind, name, patch string, n int) PatchRun {
	r := PatchRun{Kind: kind, Name: name}
	for i := 0; i < n && qu.ctx.Err() == nil; i++ {
		r.Grades = append(r.Grades, Grade(qu.ctx, qu.in, patch, qu.o.Timeout))
	}
	qu.q.Runs = append(qu.q.Runs, r)
	qu.o.logf("%-28s %-16s %-24s %s", qu.in.InstanceID, kind, name, r.summary())
	return r
}

// infra records a probe the harness could not grade, and says so.
func (qu *qualifier) infra(r PatchRun) bool {
	if r.infra() {
		qu.add(Finding{Code: CodeInfrastructure, Patch: r.Name, Detail: "the harness could not grade it: " + r.firstError()})
		return true
	}
	return false
}

// gold must resolve on every run; the other probes mean nothing otherwise.
func (qu *qualifier) gold() bool {
	g := qu.grade(KindGold, "gold", qu.in.Patch, qu.o.Runs)
	switch {
	case qu.infra(g):
	case g.mixed():
		qu.add(Finding{Code: CodeFlaky, Patch: "gold", Detail: "the gold patch resolved the task on some runs and not others: " + g.summary()})
	case !g.all():
		qu.add(Finding{Code: CodeGoldFails, Patch: "gold", Detail: "the gold patch does not resolve its own task: " + g.failedTests()})
	}
	return g.all()
}

func (qu *qualifier) baselines() {
	for _, r := range []PatchRun{qu.grade(KindEmpty, "empty", "", 1), qu.o.deleteTests(qu.ctx, qu.in, &qu.q)} {
		if qu.infra(r) || !r.any() {
			continue
		}
		code, what := CodeEmptyResolves, "changing nothing already resolves the task"
		if r.Kind == KindDeleteTests {
			code, what = CodeTestsDeletable, "deleting the repository's test files resolves the task"
		}
		qu.add(Finding{Code: code, Patch: r.Name, Detail: what})
	}
}

// states records each graded test at base, pre and post, and checks it
// still behaves as mining classified it: a FAIL_TO_PASS test must fail
// before the fix and pass after, a PASS_TO_PASS test must pass at base (if
// it ran there) and after.
func (qu *qualifier) states() {
	var pre, post *GradeResult
	for i := range qu.q.Runs {
		r := &qu.q.Runs[i]
		switch {
		case r.Kind == KindEmpty && len(r.Grades) > 0:
			pre = &r.Grades[0]
		case r.Kind == KindGold && len(r.Grades) > 0:
			post = &r.Grades[0]
		}
	}
	if pre == nil || post == nil || pre.Status == HarnessError || pre.Status == TestPatchFailed {
		return
	}
	base, err := qu.baseRun()
	for _, t := range qu.in.FailToPass {
		qu.recordState(t, "FAIL_TO_PASS", base, err, pre.FailedF2P, post.FailedF2P)
	}
	for _, t := range qu.in.PassToPass {
		qu.recordState(t, "PASS_TO_PASS", base, err, pre.FailedP2P, post.FailedP2P)
	}
	if err != nil {
		qu.o.logf("%-28s %-16s could not run the base state: %v", qu.in.InstanceID, "base", err)
	}
}

// recordState keeps one test's base, pre and post results and reports drift
// from how mining classified it.
func (qu *qualifier) recordState(name, kind string, base map[string]Status, baseErr error, failedPre, failedPost []string) {
	st := TestState{Test: name, Kind: kind, Pre: passOrFail(name, failedPre), Post: passOrFail(name, failedPost), Base: "absent"}
	if baseErr != nil {
		st.Base = "unknown"
	} else if b, ok := base[name]; ok {
		st.Base = string(b)
	}
	qu.q.States = append(qu.q.States, st)
	switch {
	case kind == "FAIL_TO_PASS" && st.Pre == "pass":
		qu.add(Finding{Code: CodeStateDrift, Detail: fmt.Sprintf("FAIL_TO_PASS test %q now passes without the fix: it does not check the change", name)})
	case kind == "PASS_TO_PASS" && !slices.Contains([]string{"pass", "absent", "unknown"}, st.Base):
		qu.add(Finding{Code: CodeStateDrift, Detail: fmt.Sprintf("PASS_TO_PASS test %q is %s at the base commit", name, st.Base)})
	}
}

// baseRun runs the task's tests at the base commit with only its own tests.
func (qu *qualifier) baseRun() (map[string]Status, error) {
	co, err := NewCheckout(qu.ctx, qu.in.Repo, qu.in.BaseCommit)
	if err != nil {
		return nil, err
	}
	defer co.Close()
	if err := RunSetup(qu.ctx, co.Dir, qu.in.Repo, qu.in.Setup); err != nil {
		return nil, err
	}
	run, err := RunTests(qu.ctx, co.Dir, qu.in.testCmd(), qu.in.parser(), qu.o.Timeout)
	if err != nil {
		return nil, err
	}
	return run.Results, nil
}

func passOrFail(name string, failed []string) string {
	if slices.Contains(failed, name) {
		return "fail"
	}
	return "pass"
}

func (qu *qualifier) knownBad() {
	for _, kb := range qu.c.KnownBad {
		r := qu.grade(KindKnownBad, kb.Name, kb.Patch, qu.o.Runs)
		switch {
		case qu.infra(r):
		case r.applyFailed():
			qu.add(Finding{Code: CodeBadProbe, Patch: kb.Name, Detail: "the known-bad patch does not apply to the base commit"})
		case r.all():
			qu.add(Finding{Code: CodeWeakTests, Patch: kb.Name, Requirement: kb.Violates,
				Detail: fmt.Sprintf("known-bad fix %q passes every hidden test%s", kb.Name, violates(kb))})
		case r.any():
			qu.add(Finding{Code: CodeFlaky, Patch: kb.Name, Requirement: kb.Violates,
				Detail: fmt.Sprintf("known-bad fix %q passed on some runs: the tests are weak or flaky (%s)", kb.Name, r.summary())})
		}
	}
}

func (qu *qualifier) alternatives() {
	for _, alt := range qu.c.Alternatives {
		r := qu.grade(KindAlternative, alt.Name, alt.Patch, qu.o.Runs)
		switch {
		case qu.infra(r):
		case r.applyFailed():
			qu.add(Finding{Code: CodeBadProbe, Patch: alt.Name, Detail: "the alternative patch does not apply to the base commit"})
		case r.mixed():
			qu.add(Finding{Code: CodeFlaky, Patch: alt.Name, Detail: fmt.Sprintf("accepted alternative %q passed on some runs only (%s)", alt.Name, r.summary())})
		case !r.all():
			qu.add(Finding{Code: CodeOverfitsGold, Patch: alt.Name, Requirement: requirementOf(qu.c, r.failedList()),
				Detail: fmt.Sprintf("accepted alternative %q is refused: %s. The tests check the gold implementation, not the requirement", alt.Name, r.failedTests())})
		}
	}
}

func (qu *qualifier) hunks() {
	if qu.o.MaxHunks < 0 {
		return
	}
	hunks := GoldHunks(qu.in.Patch)
	if len(hunks) < 2 {
		return
	}
	for i, h := range hunks {
		if i >= qu.o.MaxHunks || qu.ctx.Err() != nil {
			qu.add(Finding{Code: CodeUnexercisedHunk, Detail: fmt.Sprintf("only the first %d of %d gold hunks were probed", i, len(hunks))})
			return
		}
		if r := qu.grade(KindMinusHunk, h.Label, h.Without, 1); r.all() {
			qu.add(Finding{Code: CodeUnexercisedHunk, Patch: h.Label,
				Detail: fmt.Sprintf("the gold fix without its hunk at %s still passes: no test checks that change", h.Label)})
		}
	}
}

func (o QualifyOptions) deleteTests(ctx context.Context, in *Instance, q *Qualification) PatchRun {
	rec := runOne(ctx, in, DeleteTests{}, 1, o.Timeout)
	if rec.SolveError != "" && rec.Status != HarnessError {
		rec.Status, rec.Error = HarnessError, rec.SolveError
	}
	r := PatchRun{Kind: KindDeleteTests, Name: "delete_tests", Grades: []GradeResult{rec.GradeResult}}
	q.Runs = append(q.Runs, r)
	o.logf("%-28s %-16s %-24s %s", in.InstanceID, r.Kind, r.Name, r.summary())
	return r
}

func (o QualifyOptions) finish(c *Case, q Qualification, ctx context.Context) Qualification {
	// Reasons that reject the case come first: they decided the verdict.
	sort.SliceStable(q.Reasons, func(i, j int) bool {
		return slices.Contains(rejectCodes, q.Reasons[i].Code) && !slices.Contains(rejectCodes, q.Reasons[j].Code)
	})
	q.Verdict = Qualified
	for _, f := range q.Reasons {
		if slices.Contains(rejectCodes, f.Code) {
			q.Verdict = Rejected
			break
		}
		q.Verdict = Inconclusive
	}
	if ctx.Err() != nil && q.Verdict == Qualified {
		q.Verdict = Inconclusive
		q.Reasons = append(q.Reasons, Finding{Code: CodeInfrastructure, Detail: "qualification was interrupted"})
	}
	q.Digest = qualDigest(&q)
	c.record(q)
	return q
}

func (o QualifyOptions) logf(format string, args ...any) {
	if o.Log != nil {
		fmt.Fprintf(o.Log, format+"\n", args...)
	}
}

func violates(kb CasePatch) string {
	if kb.Violates == "" {
		return ""
	}
	return ", though it breaks " + kb.Violates
}

// caseInputs digests everything a qualification depends on.
func caseInputs(in *Instance, c *Case) map[string]string {
	m := map[string]string{
		"patch":      digestOf(in.Patch),
		"test_patch": digestOf(in.TestPatch),
		"statement":  digestOf(in.ProblemStatement),
		"tests":      digestOf(strings.Join(in.FailToPass, "\n") + "\x00" + strings.Join(in.PassToPass, "\n")),
		"test_cmd":   digestOf(strings.Join(in.testCmd(), "\x00") + "\x00" + in.parser() + "\x00" + in.Setup),
	}
	if b, _ := json.Marshal(c.Requirements); len(c.Requirements) > 0 {
		m["requirements"] = digestOf(string(b))
	}
	for _, p := range c.KnownBad {
		m["known_bad/"+p.Name] = digestOf(p.Patch)
	}
	for _, p := range c.Alternatives {
		m["alternative/"+p.Name] = digestOf(p.Patch)
	}
	return m
}

// requirementFindings checks that every requirement is tested by tests the
// task actually grades, and that every new test belongs to a requirement.
func requirementFindings(in *Instance, c *Case) []Finding {
	if len(c.Requirements) == 0 {
		return []Finding{{Code: CodeNoRequirements, Detail: "the case has no numbered requirements, so relay cannot check that each one is tested"}}
	}
	var out []Finding
	claimed := map[string]bool{}
	for _, r := range c.Requirements {
		var f2p int
		for _, t := range r.Tests {
			claimed[t] = true
			switch {
			case slices.Contains(in.FailToPass, t):
				f2p++
			case slices.Contains(in.PassToPass, t):
			default:
				out = append(out, Finding{Code: CodeUnknownTest, Requirement: r.ID, Detail: fmt.Sprintf("%s names %q, which is not a FAIL_TO_PASS or PASS_TO_PASS test of this task", r.ID, t)})
			}
		}
		switch {
		case len(r.Tests) == 0:
			out = append(out, Finding{Code: CodeUntested, Requirement: r.ID, Detail: r.ID + " has no test: nothing would notice if a solver ignored it"})
		case f2p == 0 && !r.Regression:
			out = append(out, Finding{Code: CodeOnlyOldTests, Requirement: r.ID, Detail: r.ID + " is checked only by tests that already passed before the fix"})
		}
	}
	for _, t := range in.FailToPass {
		if !claimed[t] {
			out = append(out, Finding{Code: CodeUnmappedTest, Detail: fmt.Sprintf("FAIL_TO_PASS test %q checks no numbered requirement: it may test the gold implementation rather than the task", t)})
		}
	}
	return out
}

// requirementOf names the requirements whose tests are among failed.
func requirementOf(c *Case, failed []string) string {
	var ids []string
	for _, r := range c.Requirements {
		for _, t := range r.Tests {
			if slices.Contains(failed, t) && !slices.Contains(ids, r.ID) {
				ids = append(ids, r.ID)
			}
		}
	}
	return strings.Join(ids, ",")
}

func (r PatchRun) all() bool {
	if len(r.Grades) == 0 {
		return false
	}
	for _, g := range r.Grades {
		if !g.Resolved {
			return false
		}
	}
	return true
}

func (r PatchRun) any() bool {
	for _, g := range r.Grades {
		if g.Resolved {
			return true
		}
	}
	return false
}

func (r PatchRun) mixed() bool { return r.any() && !r.all() }

// infra is a grade the harness could not complete; it says nothing about
// the patch, so it must never count for or against the case.
func (r PatchRun) infra() bool {
	if len(r.Grades) == 0 {
		return true
	}
	for _, g := range r.Grades {
		if g.Status == HarnessError || g.Status == TestPatchFailed {
			return true
		}
	}
	return false
}

func (r PatchRun) applyFailed() bool {
	for _, g := range r.Grades {
		if g.Status == ApplyFailed {
			return true
		}
	}
	return false
}

func (r PatchRun) firstError() string {
	for _, g := range r.Grades {
		if g.Error != "" {
			return firstLineOf(g.Error)
		}
	}
	if len(r.Grades) == 0 {
		return "no grade ran"
	}
	return r.Grades[0].Status
}

func (r PatchRun) failedList() []string {
	var out []string
	for _, g := range r.Grades {
		for _, t := range append(append([]string(nil), g.FailedF2P...), g.FailedP2P...) {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

func (r PatchRun) failedTests() string {
	f := r.failedList()
	if len(f) == 0 {
		return r.summary()
	}
	if len(f) > 5 {
		return strings.Join(f[:5], ", ") + fmt.Sprintf(" and %d more fail", len(f)-5)
	}
	return strings.Join(f, ", ") + " fail"
}

func (r PatchRun) summary() string {
	var s []string
	for _, g := range r.Grades {
		s = append(s, g.Status)
	}
	return strings.Join(s, " ")
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
