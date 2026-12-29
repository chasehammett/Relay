// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The TTL fallback cache: an original synthetic case for qualification.
//
// The base commit's cache never expires anything. The task asks for:
//
//	R1  a value older than the TTL is reloaded, not served stale
//	R2  when that reload fails, Get returns the error; it does not fall back
//	    to the stale value
//	R3  a fresh value is served from the cache without calling the loader
//
// The gold fix compares age < TTL. A different valid fix compares expiry
// times, which differs from gold only at exactly the TTL, a point the
// requirements do not pin down. A known-bad fix expires values but falls
// back to the stale value when the reload fails, breaking R2: the classic
// AI-written fallback.

const cacheBase = `package cache

import "time"

// Cache keeps loaded values.
type Cache struct {
	TTL  time.Duration
	Now  func() time.Time
	Load func(key string) (string, error)
	m    map[string]entry
}

type entry struct {
	v  string
	at time.Time
}

func New(ttl time.Duration, now func() time.Time, load func(string) (string, error)) *Cache {
	return &Cache{TTL: ttl, Now: now, Load: load, m: map[string]entry{}}
}

// Get returns the value for key, loading it when it is not cached.
func (c *Cache) Get(key string) (string, error) {
	if e, ok := c.m[key]; ok {
		return e.v, nil
	}
	v, err := c.Load(key)
	if err != nil {
		return "", err
	}
	c.m[key] = entry{v, c.Now()}
	return v, nil
}
`

// The existing test: fresh values come from the cache (R3).
const cacheBaseTest = `package cache

import (
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type loader struct {
	calls int
	err   error
}

func (l *loader) load(k string) (string, error) {
	l.calls++
	if l.err != nil {
		return "", l.err
	}
	return k + "-" + string(rune('0'+l.calls)), nil
}

func TestFreshServedFromCache(t *testing.T) {
	c0 := &clock{time.Unix(1000, 0)}
	l := &loader{}
	c := New(time.Minute, c0.now, l.load)
	c.Get("a")
	c0.t = c0.t.Add(30 * time.Second)
	if v, _ := c.Get("a"); v != "a-1" || l.calls != 1 {
		t.Fatalf("got %q after %d loads", v, l.calls)
	}
}
`

const testExpired = `
func TestExpiredIsReloaded(t *testing.T) {
	c0 := &clock{time.Unix(1000, 0)}
	l := &loader{}
	c := New(time.Minute, c0.now, l.load)
	c.Get("a")
	c0.t = c0.t.Add(61 * time.Second)
	if v, _ := c.Get("a"); v != "a-2" {
		t.Fatalf("stale value %q served after the TTL", v)
	}
}
`

const testReloadError = `
func TestReloadErrorIsReturned(t *testing.T) {
	c0 := &clock{time.Unix(1000, 0)}
	l := &loader{}
	c := New(time.Minute, c0.now, l.load)
	c.Get("a")
	c0.t = c0.t.Add(61 * time.Second)
	l.err = errors.New("backend down")
	if v, err := c.Get("a"); err == nil {
		t.Fatalf("a failed reload returned %q and no error", v)
	}
}
`

// testExactTTL pins gold's boundary: at exactly the TTL the value must be
// reloaded. R1 says "older than the TTL", which does not decide this.
const testExactTTL = `
func TestExpiresAtExactlyTTL(t *testing.T) {
	c0 := &clock{time.Unix(1000, 0)}
	l := &loader{}
	c := New(time.Minute, c0.now, l.load)
	c.Get("a")
	c0.t = c0.t.Add(time.Minute)
	if v, _ := c.Get("a"); v != "a-2" {
		t.Fatalf("value %q not reloaded at exactly the TTL", v)
	}
}
`

const hiddenHead = "package cache\n\nimport (\n\t\"errors\"\n\t\"os\"\n\t\"testing\"\n\t\"time\"\n)\n\nvar _, _ = errors.New, os.Getenv\n"

func goldCache() string {
	s := strings.Replace(cacheBase, "// Cache keeps loaded values.",
		"// Cache keeps loaded values for TTL. An expired value is reloaded, and a\n// failed reload returns its error rather than the stale value.", 1)
	return strings.Replace(s, "if e, ok := c.m[key]; ok {", "if e, ok := c.m[key]; ok && c.Now().Sub(e.at) < c.TTL {", 1)
}

func altCache() string {
	return strings.Replace(cacheBase, "if e, ok := c.m[key]; ok {", "if e, ok := c.m[key]; ok && !c.Now().After(e.at.Add(c.TTL)) {", 1)
}

func staleFallbackCache() string {
	s := strings.Replace(cacheBase, "if e, ok := c.m[key]; ok {", "if e, ok := c.m[key]; ok && c.Now().Sub(e.at) < c.TTL {", 1)
	return strings.Replace(s, "\tif err != nil {\n\t\treturn \"\", err\n\t}",
		"\tif err != nil {\n\t\tif e, ok := c.m[key]; ok {\n\t\t\treturn e.v, nil // fall back to the stale value\n\t\t}\n\t\treturn \"\", err\n\t}", 1)
}

const cachePkg = "example.com/cache::"

// ttlCase builds the repository and an instance whose hidden tests are
// hidden. It returns the instance and a case with R1 to R3 and both probes.
func ttlCase(t *testing.T, hidden ...string) (*Instance, *Case) {
	t.Helper()
	f := &fixture{dir: t.TempDir(), commits: map[string]string{}}
	f.git(t, "init", "-q", "-b", "main")
	f.git(t, "config", "user.name", "Maintainer")
	f.git(t, "config", "user.email", "m@example.com")
	f.write(t, "go.mod", "module example.com/cache\n\ngo 1.21\n")
	f.write(t, "cache.go", cacheBase)
	f.write(t, "cache_test.go", cacheBaseTest)
	f.commit(t, "base", "cache package")

	diff := func(files map[string]string) string {
		for name, body := range files {
			f.write(t, name, body)
		}
		f.git(t, "add", "-A")
		d := f.git(t, "diff", "--cached")
		f.git(t, "reset", "-q", "--hard")
		f.git(t, "clean", "-qfd")
		return d + "\n"
	}
	in := &Instance{
		InstanceID:       "cache-ttl",
		Repo:             f.dir,
		BaseCommit:       f.commits["base"],
		Patch:            diff(map[string]string{"cache.go": goldCache()}),
		TestPatch:        diff(map[string]string{"cache_ttl_test.go": hiddenHead + strings.Join(hidden, "")}),
		ProblemStatement: "Cached values never expire. Expire them after the TTL, and do not serve a stale value when reloading fails.",
		PassToPass:       []string{cachePkg + "TestFreshServedFromCache"},
	}
	var r1, r2 []string
	for _, h := range hidden {
		name := strings.Fields(strings.TrimSpace(h))[1]
		name = name[:strings.Index(name, "(")]
		in.FailToPass = append(in.FailToPass, cachePkg+name)
		if name == "TestReloadErrorIsReturned" {
			r2 = append(r2, cachePkg+name)
		} else {
			r1 = append(r1, cachePkg+name)
		}
	}
	c := &Case{Contract: CaseContract, InstanceID: in.InstanceID,
		Requirements: []Requirement{
			{ID: "R1", Text: "A value older than the TTL is reloaded, not served stale.", Tests: r1},
			{ID: "R2", Text: "When the reload fails, Get returns the error instead of the stale value.", Tests: r2},
			{ID: "R3", Text: "A fresh value is served from the cache without calling the loader.", Tests: []string{cachePkg + "TestFreshServedFromCache"}},
		},
		KnownBad:     []CasePatch{{Name: "stale-fallback", Violates: "R2", Note: "serves the stale value when the reload fails", Patch: diff(map[string]string{"cache.go": staleFallbackCache()})}},
		Alternatives: []CasePatch{{Name: "expiry-time", Note: "compares expiry times instead of ages", Patch: diff(map[string]string{"cache.go": altCache()})}},
	}
	return in, c
}

func qualifyOpts() QualifyOptions {
	return QualifyOptions{Runs: 2, Timeout: 2 * time.Minute, now: func() time.Time { return time.Unix(1_800_000_000, 0) }}
}

func codes(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Code)
	}
	return out
}

func find(fs []Finding, code string) *Finding {
	for i := range fs {
		if fs[i].Code == code {
			return &fs[i]
		}
	}
	return nil
}

// Strong tests: gold and the different valid fix pass, the stale fallback
// is caught. The doc comment hunk of gold is no test's business, which is
// a warning, not a disqualification.
func TestQualifyStrongCase(t *testing.T) {
	in, c := ttlCase(t, testExpired, testReloadError)
	q := Qualify(context.Background(), in, c, qualifyOpts())
	if q.Verdict != Qualified {
		t.Fatalf("verdict %s, reasons %+v", q.Verdict, q.Reasons)
	}
	if w := find(q.Warnings, CodeOnlyOldTests); w == nil || w.Requirement != "R3" {
		t.Errorf("R3 is checked only by an old test and should be flagged, warnings %+v", q.Warnings)
	}
	c.Requirements[2].Regression = true
	if q2 := Qualify(context.Background(), in, c, QualifyOptions{Runs: 1, MaxHunks: -1, Timeout: time.Minute}); find(q2.Warnings, CodeOnlyOldTests) != nil {
		t.Errorf("a regression requirement checked by old tests is not a gap: %+v", q2.Warnings)
	}
	if w := find(q.Warnings, CodeUnexercisedHunk); w == nil || !strings.Contains(w.Patch, "cache.go:") {
		t.Errorf("the comment-only gold hunk should be flagged as untested, warnings %+v", q.Warnings)
	}
	var kinds []string
	for _, r := range q.Runs {
		kinds = append(kinds, r.Kind)
	}
	for _, k := range []string{KindGold, KindEmpty, KindDeleteTests, KindKnownBad, KindAlternative, KindMinusHunk} {
		if !slices.Contains(kinds, k) {
			t.Errorf("no %s run in %v", k, kinds)
		}
	}
	if c.Effective() != Qualified {
		t.Errorf("effective %s", c.Effective())
	}
	want := map[string]TestState{
		cachePkg + "TestReloadErrorIsReturned": {Kind: "FAIL_TO_PASS", Base: "absent", Pre: "fail", Post: "pass"},
		cachePkg + "TestFreshServedFromCache":  {Kind: "PASS_TO_PASS", Base: "pass", Pre: "pass", Post: "pass"},
	}
	for _, st := range q.States {
		if w, ok := want[st.Test]; ok {
			w.Test = st.Test
			if st != w {
				t.Errorf("state %+v, want %+v", st, w)
			}
			delete(want, st.Test)
		}
	}
	if len(want) > 0 {
		t.Errorf("no base/pre/post state for %v", want)
	}
}

// A FAIL_TO_PASS test that passes without the fix checks nothing about the
// change: the case is inconclusive until it is fixed.
func TestQualifyStateDrift(t *testing.T) {
	trivial := "\nfunc TestConstructs(t *testing.T) {\n\tif New(time.Minute, time.Now, nil) == nil {\n\t\tt.Fatal(\"nil\")\n\t}\n}\n"
	in, c := ttlCase(t, testExpired, testReloadError, trivial)
	q := Qualify(context.Background(), in, c, QualifyOptions{Runs: 1, MaxHunks: -1, Timeout: time.Minute})
	f := find(q.Reasons, CodeStateDrift)
	if q.Verdict != Inconclusive || f == nil || !strings.Contains(f.Detail, "TestConstructs") {
		t.Fatalf("verdict %s reasons %+v", q.Verdict, q.Reasons)
	}
}

// Weak tests: without the reload-error test, the stale fallback passes.
// The case must be rejected, not used to reward that fix.
func TestQualifyWeakTestsRejected(t *testing.T) {
	in, c := ttlCase(t, testExpired)
	c.Requirements[1].Tests = []string{cachePkg + "TestExpiredIsReloaded"} // claimed, but it does not check R2
	q := Qualify(context.Background(), in, c, qualifyOpts())
	if q.Verdict != Rejected {
		t.Fatalf("verdict %s, want rejected; reasons %+v", q.Verdict, q.Reasons)
	}
	f := find(q.Reasons, CodeWeakTests)
	if f == nil || f.Patch != "stale-fallback" || f.Requirement != "R2" {
		t.Fatalf("want weak_tests naming stale-fallback and R2, got %+v", q.Reasons)
	}
}

// Overfitting: a test pins gold's behaviour at exactly the TTL, which the
// requirements leave open, so the valid alternative is refused.
func TestQualifyOverfitRejected(t *testing.T) {
	in, c := ttlCase(t, testExpired, testReloadError, testExactTTL)
	q := Qualify(context.Background(), in, c, qualifyOpts())
	if q.Verdict != Rejected {
		t.Fatalf("verdict %s, want rejected; reasons %+v", q.Verdict, q.Reasons)
	}
	f := find(q.Reasons, CodeOverfitsGold)
	if f == nil || f.Patch != "expiry-time" || f.Requirement != "R1" || !strings.Contains(f.Detail, "TestExpiresAtExactlyTTL") {
		t.Fatalf("want overfits_gold naming expiry-time, R1 and the boundary test, got %+v", q.Reasons)
	}
}

// Leaks: task text naming a hidden test, or quoting the gold fix, measures
// copying. The case is inconclusive until the text is fixed.
func TestQualifyStatementLeak(t *testing.T) {
	in, c := ttlCase(t, testExpired, testReloadError)
	in.ProblemStatement = "Make TestReloadErrorIsReturned pass. Hint: if e, ok := c.m[key]; ok && c.Now().Sub(e.at) < c.TTL {"
	q := Qualify(context.Background(), in, c, qualifyOpts())
	if q.Verdict != Inconclusive {
		t.Fatalf("verdict %s, want inconclusive; reasons %+v", q.Verdict, q.Reasons)
	}
	var details []string
	for _, f := range q.Reasons {
		if f.Code == CodeStatementLeak {
			details = append(details, f.Detail)
		}
	}
	joined := strings.Join(details, "\n")
	if !strings.Contains(joined, `hidden test "TestReloadErrorIsReturned"`) || !strings.Contains(joined, "line of the gold fix") {
		t.Fatalf("leaks found: %v", details)
	}
	// An existing test's name is visible at the base commit: not a leak.
	in.ProblemStatement = "Keep TestFreshServedFromCache passing and expire values after the TTL."
	if f := LeakFindings(in); len(f) != 0 {
		t.Errorf("visible test reported as a leak: %+v", f)
	}
}

func TestLeakFindsVitestTitles(t *testing.T) {
	in := &Instance{Parser: ParserVitest,
		ProblemStatement: "Make sure the cart rejects a negative quantity when adding items.",
		TestPatch:        "diff --git a/src/cart.test.ts b/src/cart.test.ts\n--- a/src/cart.test.ts\n+++ b/src/cart.test.ts\n@@ -1,1 +1,3 @@\n describe('cart', () => {\n+  it('rejects a negative quantity', () => {\n+  })\n",
		FailToPass:       []string{"src/cart.test.ts::cart rejects a negative quantity"},
	}
	f := LeakFindings(in)
	if len(f) != 1 || !strings.Contains(f[0].Detail, "rejects a negative quantity") {
		t.Fatalf("want the hidden title as a leak, got %+v", f)
	}
}

// Coverage gaps: a requirement with no test, or one naming a test the task
// does not grade, leaves the case inconclusive.
func TestQualifyRequirementGaps(t *testing.T) {
	in, c := ttlCase(t, testExpired, testReloadError)
	c.Requirements = append(c.Requirements,
		Requirement{ID: "R4", Text: "Get is safe for concurrent use."},
		Requirement{ID: "R5", Text: "Keys are case-insensitive.", Tests: []string{cachePkg + "TestCaseInsensitive"}})
	q := Qualify(context.Background(), in, c, QualifyOptions{Runs: 1, MaxHunks: -1, Timeout: time.Minute})
	if q.Verdict != Inconclusive {
		t.Fatalf("verdict %s, reasons %+v", q.Verdict, q.Reasons)
	}
	got := codes(q.Reasons)
	if !slices.Contains(got, CodeUntested) || !slices.Contains(got, CodeUnknownTest) {
		t.Fatalf("reasons %v", got)
	}
	// No requirements at all is a warning: mined tasks can still qualify.
	c.Requirements = nil
	q = Qualify(context.Background(), in, c, QualifyOptions{Runs: 1, MaxHunks: -1, Timeout: time.Minute})
	if q.Verdict != Qualified || find(q.Warnings, CodeNoRequirements) == nil {
		t.Fatalf("verdict %s warnings %+v", q.Verdict, q.Warnings)
	}
}

// Infrastructure: if the tests cannot run, the case says nothing about any
// solver and is inconclusive, never rejected or qualified.
func TestQualifyInfrastructureInconclusive(t *testing.T) {
	in, c := ttlCase(t, testExpired)
	in.TestCmd = []string{"relay-no-such-test-runner"}
	q := Qualify(context.Background(), in, c, QualifyOptions{Runs: 1, Timeout: time.Minute})
	if q.Verdict != Inconclusive || find(q.Reasons, CodeInfrastructure) == nil {
		t.Fatalf("verdict %s, reasons %+v", q.Verdict, q.Reasons)
	}
}

// Flaky: a hidden test that passes every other run makes gold resolve on
// one run and not the next.
func TestQualifyFlakyInconclusive(t *testing.T) {
	t.Setenv("RELAY_FLAKY_FILE", filepath.Join(t.TempDir(), "counter"))
	flaky := `
func TestSometimes(t *testing.T) {
	p := os.Getenv("RELAY_FLAKY_FILE")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, append(b, 'x'), 0o644)
	if len(b)%2 == 1 {
		t.Fatal("flaky")
	}
}
`
	in, c := ttlCase(t, testExpired, flaky)
	q := Qualify(context.Background(), in, c, QualifyOptions{Runs: 2, Timeout: time.Minute})
	if q.Verdict != Inconclusive || find(q.Reasons, CodeFlaky) == nil {
		t.Fatalf("verdict %s, reasons %+v", q.Verdict, q.Reasons)
	}
}

// A probe that does not apply is the case author's mistake: inconclusive.
func TestQualifyBadProbe(t *testing.T) {
	in, c := ttlCase(t, testExpired, testReloadError)
	c.Alternatives[0].Patch = "diff --git a/cache.go b/cache.go\n--- a/cache.go\n+++ b/cache.go\n@@ -1,1 +1,1 @@\n-package nothing_like_this\n+package cache\n"
	q := Qualify(context.Background(), in, c, QualifyOptions{Runs: 1, MaxHunks: -1, Timeout: time.Minute})
	if q.Verdict != Inconclusive || find(q.Reasons, CodeBadProbe) == nil {
		t.Fatalf("verdict %s, reasons %+v", q.Verdict, q.Reasons)
	}
}

// The record is reproducible and its history is append-only: the same
// grading gives the same digest; a review never changes the qualification;
// a changed result keeps the old qualification in History.
func TestCaseRecordProvenance(t *testing.T) {
	in, c := ttlCase(t, testExpired)
	dir := t.TempDir()
	q1 := Qualify(context.Background(), in, c, qualifyOpts())
	q2 := Qualify(context.Background(), in, c, qualifyOpts())
	if q1.Digest != q2.Digest || len(c.History) != 0 {
		t.Fatalf("same grading, different digests %s %s (history %d)", q1.Digest, q2.Digest, len(c.History))
	}
	if q1.Verdict != Rejected {
		t.Fatalf("weak case verdict %s", q1.Verdict)
	}
	if err := c.AddReview("chase", Inconclusive, "R2 needs a test before this counts", time.Unix(1_800_000_100, 0)); err != nil {
		t.Fatal(err)
	}
	if c.Qualification.Digest != q1.Digest || c.Qualification.Verdict != Rejected {
		t.Fatal("a review changed the qualification")
	}
	if err := c.AddReviewWith(Review{Reviewer: "x", Note: "n", Confidence: "certain", At: time.Unix(1, 0)}); err == nil {
		t.Error("a confidence outside high, medium and low was accepted")
	}
	if err := c.AddReviewWith(Review{Reviewer: "x", Note: "n", Link: "javascript:alert(1)", At: time.Unix(1, 0)}); err == nil {
		t.Error("a non-http link was accepted")
	}
	if c.Effective() != Inconclusive {
		t.Errorf("effective %s, want the reviewer's inconclusive", c.Effective())
	}
	if err := SaveCase(dir, c); err != nil {
		t.Fatal(err)
	}
	back, err := LoadCase(dir, in.InstanceID)
	if err != nil || back.Qualification.Digest != q1.Digest || len(back.Reviews) != 1 {
		t.Fatalf("round trip: %v %+v", err, back)
	}
	// The case author drops the known-bad probe: a different qualification,
	// and the old one is kept. The old review no longer applies.
	back.KnownBad = nil
	q3 := Qualify(context.Background(), in, back, qualifyOpts())
	if q3.Digest == q1.Digest || len(back.History) != 1 || back.History[0].Digest != q1.Digest {
		t.Fatalf("history not kept: %d entries", len(back.History))
	}
	if back.Effective() != q3.Verdict {
		t.Errorf("a review of an older qualification still decides the verdict")
	}
	if _, err := os.Stat(CasePath(dir, in.InstanceID)); err != nil {
		t.Fatal(err)
	}
}

func TestGoldHunks(t *testing.T) {
	in, _ := ttlCase(t, testExpired)
	h := GoldHunks(in.Patch)
	if len(h) != 2 {
		t.Fatalf("want 2 hunks, got %d: %+v", len(h), h)
	}
	if strings.Contains(h[0].Without, "failed reload returns its error") || !strings.Contains(h[0].Without, "Sub(e.at)") {
		t.Errorf("first probe should drop only the comment:\n%s", h[0].Without)
	}
}

// Solvers read the task text plus the case's numbered requirements, and
// qualification leak-checks all of it: a requirement that quotes a hidden
// test's name leaves the case inconclusive.
func TestTaskTextAndRequirementLeaks(t *testing.T) {
	in, c := ttlCase(t, testExpired, testReloadError)
	text := TaskText(in, c)
	if !strings.Contains(text, "Requirements:\nR1: A value older than the TTL is reloaded, not served stale.\nR2: ") {
		t.Fatalf("task text:\n%s", text)
	}
	c.Requirements[1].Text = "TestReloadErrorIsReturned must pass"
	q := Qualify(context.Background(), in, c, QualifyOptions{Runs: 1, MaxHunks: -1, Timeout: time.Minute})
	if f := find(q.Reasons, CodeStatementLeak); f == nil || q.Verdict != Inconclusive {
		t.Fatalf("a requirement naming a hidden test was not caught: %s %+v", q.Verdict, q.Reasons)
	}
}

// A solver that fixes the bug and adds its own test named like the hidden
// one must still be graded on the hidden tests: its new test file is set
// aside, instead of the duplicate name breaking the build (a benchmark run
// scored a gold-identical fix as failed this way).
func TestSolverTestFileIsSetAside(t *testing.T) {
	in, _ := ttlCase(t, testExpired, testReloadError)
	own := "diff --git a/cache_own_test.go b/cache_own_test.go\nnew file mode 100644\n--- /dev/null\n+++ b/cache_own_test.go\n@@ -0,0 +1,5 @@\n+package cache\n+\n+import \"testing\"\n+\n+func TestExpiredIsReloaded(t *testing.T) {}\n"
	g := Grade(context.Background(), in, in.Patch+own, 2*time.Minute)
	if !g.Resolved || len(g.SetAside) != 1 || g.SetAside[0] != "cache_own_test.go" {
		t.Fatalf("resolved=%v status=%s set aside %v", g.Resolved, g.Status, g.SetAside)
	}
	// It cannot rescue a wrong fix either: the empty fix plus a passing
	// test of its own still fails.
	if g := Grade(context.Background(), in, own, 2*time.Minute); g.Resolved {
		t.Fatal("a solver's own test resolved the task")
	}
}

// A hidden test that calls a function and imports a file the gold fix
// creates asks the solver to guess them, unless the text states them.
func TestInterfaceFindings(t *testing.T) {
	in := &Instance{
		Patch: "diff --git a/lib/thing.ts b/lib/thing.ts\nnew file mode 100644\n--- /dev/null\n+++ b/lib/thing.ts\n@@ -0,0 +1,3 @@\n+export async function readThing(id: string) {\n+  return id;\n+}\n" +
			"diff --git a/old.go b/old.go\n--- a/old.go\n+++ b/old.go\n@@ -1,1 +1,1 @@\n-func Existing() {}\n+func Existing() { _ = 1 }\n",
		TestPatch: "diff --git a/tests/thing.test.ts b/tests/thing.test.ts\nnew file mode 100644\n--- /dev/null\n+++ b/tests/thing.test.ts\n@@ -0,0 +1,3 @@\n+import { readThing } from \"../lib/thing\";\n+const { Existing } = await import(\"../old\");\n+test(\"reads\", () => expect(readThing(\"a\")).toBe(\"a\"));\n",
	}
	got := InterfaceFindings(in, "Read a thing.")
	if len(got) != 2 || !strings.Contains(got[0].Detail, "readThing") || !strings.Contains(got[1].Detail, "lib/thing.ts") {
		t.Fatalf("findings: %+v", got)
	}
	if strings.Contains(got[0].Detail, "Existing") {
		t.Error("a name that existed before the fix was reported as new")
	}
	if got := InterfaceFindings(in, "Export readThing from lib/thing.ts; it reads a thing."); len(got) != 0 {
		t.Fatalf("a stated interface was still reported: %+v", got)
	}
}
