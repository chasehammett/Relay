// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeVitest stands in for `vitest run --reporter=json {tests}`: it imports
// each test file (which exports test functions), runs them, and prints the
// report in Vitest's shape. Real Vitest needs an npm install, which the
// test suite should not depend on.
const fakeVitest = `import { resolve } from "node:path";
const files = process.argv.slice(2);
const testResults = [];
for (const f of files) {
  const name = resolve(f);
  const assertionResults = [];
  try {
    const mod = await import(name);
    for (const [title, fn] of Object.entries(mod.tests)) {
      let status = "passed";
      try { fn(); } catch { status = "failed"; }
      assertionResults.push({ fullName: title, status });
    }
  } catch {}
  testResults.push({ name, assertionResults });
}
console.error("noise on stderr is ignored");
process.stdout.write(JSON.stringify({ numTotalTestSuites: files.length, testResults }));
`

// A small JavaScript repository: a fix commit with a new test, a feature
// commit with a helper under tests/, a docs-only commit, and a commit that
// touches too many files.
func jsFixture(t *testing.T) (dir string, commits map[string]string) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir = t.TempDir()
	commits = map[string]string{}
	gitT := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = dir
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(role, msg string) {
		gitT("add", "-A")
		gitT("commit", "-qm", msg)
		commits[role] = gitT("rev-parse", "HEAD")
	}
	gitT("init", "-q", "-b", "main")
	gitT("config", "user.name", "Dev")
	gitT("config", "user.email", "dev@example.com")
	write("runner.mjs", fakeVitest)
	write("package.json", `{"type": "module"}`)
	write("lib/clamp.mjs", "export function clamp(v, lo, hi) { return v < lo ? lo : v > hi ? lo : v; }\n")
	write("lib/clamp.test.mjs", `import { clamp } from "./clamp.mjs";
export const tests = { "clamp > keeps values inside": () => { if (clamp(5, 0, 10) !== 5) throw new Error(); } };
`)
	commit("c0", "initial")
	write("lib/clamp.mjs", "export function clamp(v, lo, hi) { return v < lo ? lo : v > hi ? hi : v; }\n")
	write("lib/clamp.test.mjs", `import { clamp } from "./clamp.mjs";
export const tests = {
  "clamp > keeps values inside": () => { if (clamp(5, 0, 10) !== 5) throw new Error(); },
  "clamp > caps values above": () => { if (clamp(99, 0, 10) !== 10) throw new Error(); },
};
`)
	commit("fix", "fix: clamp returns lo above hi")
	write("lib/abs.mjs", "export const abs = (x) => (x < 0 ? -x : x);\n")
	write("tests/helpers.mjs", "export const eq = (a, b) => { if (a !== b) throw new Error(); };\n")
	write("tests/abs.test.mjs", `import { abs } from "../lib/abs.mjs";
import { eq } from "./helpers.mjs";
export const tests = { "abs > negates negatives": () => eq(abs(-3), 3) };
`)
	commit("feat", "feat: add abs")
	write("README.md", "# docs\n")
	write("tests/readme.test.mjs", `export const tests = { "docs": () => {} };`)
	commit("docs", "docs: add README")
	for _, n := range []string{"a", "b", "c"} {
		write("lib/"+n+".mjs", "export const "+n+" = 1;\n")
	}
	write("lib/many.test.mjs", `import { a } from "./a.mjs"; export const tests = { "many": () => { if (a !== 1) throw new Error(); } };`)
	commit("wide", "feat: three modules")
	return dir, commits
}

func TestMineVitestRunsOnlyTheTouchedTests(t *testing.T) {
	dir, commits := jsFixture(t)
	insts, rej, err := Mine(context.Background(), MineOptions{Repo: dir, Runs: 2, Parser: ParserVitest, MaxFiles: 2,
		TestCmd: []string{"node", "runner.mjs", TestsPlaceholder}, Setup: `test -n "$RELAY_EVAL_REPO" && touch .setup-ran`})
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 2 {
		t.Fatalf("want the fix and the feature, got %d: %+v\nrejected %+v", len(insts), insts, rej)
	}
	fix, feat := insts[0], insts[1]
	if !reflect.DeepEqual(fix.FailToPass, []string{"lib/clamp.test.mjs::clamp > caps values above"}) ||
		!reflect.DeepEqual(fix.PassToPass, []string{"lib/clamp.test.mjs::clamp > keeps values inside"}) {
		t.Errorf("fix: F2P %v P2P %v", fix.FailToPass, fix.PassToPass)
	}
	if !reflect.DeepEqual(fix.TestFiles, []string{"lib/clamp.test.mjs"}) || fix.Setup == "" {
		t.Errorf("fix should run only its own test file, with setup: %+v", fix)
	}
	if !reflect.DeepEqual(feat.FailToPass, []string{"tests/abs.test.mjs::abs > negates negatives"}) {
		t.Errorf("feature F2P %v", feat.FailToPass)
	}
	if strings.Contains(feat.Patch, "tests/helpers.mjs") || !strings.Contains(feat.TestPatch, "tests/helpers.mjs") {
		t.Error("a helper under tests/ belongs to the hidden test patch")
	}
	reasons := map[string]string{}
	for _, r := range rej {
		reasons[r.Commit] = r.Reason
	}
	if !strings.Contains(reasons[commits["docs"]], "no code changes") {
		t.Errorf("docs commit: %q", reasons[commits["docs"]])
	}
	if !strings.Contains(reasons[commits["wide"]], "more than -max-files 2") {
		t.Errorf("wide commit: %q", reasons[commits["wide"]])
	}

	// Grading goes through the same setup and test files.
	if g := Grade(context.Background(), &fix, fix.Patch, 0); !g.Resolved {
		t.Fatalf("gold patch: %+v", g)
	}
	if g := Grade(context.Background(), &fix, "", 0); g.Resolved || g.F2PPassed != 0 || g.P2PPassed != 1 {
		t.Fatalf("empty patch: %+v", g)
	}
}

func TestParseVitestJSON(t *testing.T) {
	out := `stray log line
{"numTotalTestSuites":1,"testResults":[{"name":"/repo/a/x.test.ts","assertionResults":[
 {"fullName":"x > works","status":"passed"},{"fullName":"x > breaks","status":"failed"},{"fullName":"x > later","status":"todo"}]}]}`
	got := ParseVitestJSON("/repo", []byte(out))
	want := map[string]Status{"a/x.test.ts::x > works": Pass, "a/x.test.ts::x > breaks": Fail, "a/x.test.ts::x > later": Skip}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if len(ParseVitestJSON("/repo", []byte("not json"))) != 0 {
		t.Fatal("unparseable output should give no results")
	}
}

func TestTestFileRulesPerLanguage(t *testing.T) {
	for path, want := range map[string]bool{
		"lib/a.test.ts": true, "app/b.spec.tsx": true, "tests/helpers/db.ts": true, "src/__tests__/c.js": true,
		"lib/a.ts": false, "lib/contest.ts": false, "a_test.go": false,
	} {
		if got := IsTestFileFor(path, ParserVitest); got != want {
			t.Errorf("vitest %s: %v", path, got)
		}
	}
	if !IsTestFileFor("a_test.go", ParserGoTest) || IsTestFileFor("lib/a.test.ts", ParserGoTest) {
		t.Error("Go rules changed")
	}
	if RunnableTest("tests/helpers/db.ts", ParserVitest) || !RunnableTest("tests/x.test.ts", ParserVitest) {
		t.Error("only test files stand in for {tests}")
	}
	if got := ExpandTests([]string{"vitest", "run", TestsPlaceholder, "--x"}, []string{"a.test.ts", "b.test.ts"}); strings.Join(got, " ") != "vitest run a.test.ts b.test.ts --x" {
		t.Errorf("expand: %v", got)
	}
}

// One report format covers most stacks: JUnit XML from pytest, Maven,
// Gradle, cargo nextest, dotnet test, RSpec and PHPUnit.
func TestParseJUnitReport(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.xml"), []byte(`<?xml version="1.0"?>
<testsuites><testsuite name="pytest">
 <testcase classname="tests.test_calc" name="test_add"/>
 <testcase classname="tests.test_calc" name="test_clamp"><failure message="assert 0 == 10"/></testcase>
 <testcase classname="tests.test_calc" name="test_later"><skipped/></testcase>
 <testsuite name="nested"><testcase classname="CalcTest" name="divides"><error/></testcase></testsuite>
</testsuite></testsuites>`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.xml"), []byte(`<testsuite name="surefire"><testcase classname="com.x.MaxTest" name="max"/></testsuite>`), 0o644)
	got := ParseJUnitReport(dir)
	want := map[string]Status{"tests.test_calc::test_add": Pass, "tests.test_calc::test_clamp": Fail, "tests.test_calc::test_later": Skip,
		"CalcTest::divides": Fail, "com.x.MaxTest::max": Pass}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if one := ParseJUnitReport(filepath.Join(dir, "b.xml")); len(one) != 1 {
		t.Fatalf("a single report file: %v", one)
	}
	if len(ParseJUnitReport(filepath.Join(dir, "missing.xml"))) != 0 {
		t.Fatal("a missing report gives no results")
	}
}

func TestTestFilesAcrossEcosystems(t *testing.T) {
	for path, want := range map[string]bool{
		"tests/test_calc.py": true, "pkg/calc_test.py": true, "spec/models/user_spec.rb": true,
		"src/test/java/com/x/CalcTest.java": true, "Calc.Tests/CalcTests.cs": true, "test/calc_test.exs": true,
		"pkg/calc.py": false, "src/main/java/com/x/Calc.java": false, "lib/contest.rb": false, "src/lib.rs": false,
	} {
		if got := IsTestFileFor(path, ParserJUnit); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

// Mining a Python repository end to end with real pytest and its JUnit
// report.
func TestMinePytestWithJUnitReport(t *testing.T) {
	if exec.Command("python3", "-m", "pytest", "--version").Run() != nil {
		t.Skip("pytest is not installed")
	}
	dir := t.TempDir()
	gitT := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(body), 0o644)
	}
	gitT("init", "-q", "-b", "main")
	gitT("config", "user.name", "Dev")
	gitT("config", "user.email", "dev@example.com")
	write("calc.py", "def clamp(v, lo, hi):\n    return lo if v < lo else (lo if v > hi else v)\n")
	write("tests/test_calc.py", "from calc import clamp\n\ndef test_inside():\n    assert clamp(5, 0, 10) == 5\n")
	write("conftest.py", "")
	gitT("add", "-A")
	gitT("commit", "-qm", "initial")
	write("calc.py", "def clamp(v, lo, hi):\n    return lo if v < lo else (hi if v > hi else v)\n")
	write("tests/test_calc.py", "from calc import clamp\n\ndef test_inside():\n    assert clamp(5, 0, 10) == 5\n\ndef test_above():\n    assert clamp(99, 0, 10) == 10\n")
	gitT("add", "-A")
	gitT("commit", "-qm", "fix: clamp returns lo above hi")

	insts, rej, err := Mine(context.Background(), MineOptions{Repo: dir, Runs: 2, Parser: ParserJUnit,
		TestCmd: []string{"python3", "-m", "pytest", "-q", "-p", "no:cacheprovider", "--junitxml=" + ReportPlaceholder, TestsPlaceholder}})
	if err != nil || len(insts) != 1 {
		t.Fatalf("want one task: %v %+v rejected %+v", err, insts, rej)
	}
	in := insts[0]
	if !reflect.DeepEqual(in.FailToPass, []string{"tests.test_calc::test_above"}) || !reflect.DeepEqual(in.PassToPass, []string{"tests.test_calc::test_inside"}) {
		t.Fatalf("F2P %v P2P %v", in.FailToPass, in.PassToPass)
	}
	if g := Grade(context.Background(), &in, in.Patch, 0); !g.Resolved {
		t.Fatalf("gold: %+v", g)
	}
}
