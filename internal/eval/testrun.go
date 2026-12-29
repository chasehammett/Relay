// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Running a test command and parsing per-test results.

package eval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Status of one test in one run.
type Status string

const (
	Pass Status = "pass"
	Fail Status = "fail"
	Skip Status = "skip"
)

// Parsers turn test-command output into per-test statuses.
const (
	ParserGoTest = "gotest" // `go test -json` events, keyed "<package>::<TestName>"
	ParserExit   = "exit"   // whole command is one test named "suite", pass iff exit 0
	// ParserVitest reads `vitest run --reporter=json` from stdout, keyed
	// "<test file>::<full test name>".
	ParserVitest = "vitest"
	// ParserJest is the same report format: Vitest's JSON reporter copies
	// Jest's.
	ParserJest = "jest"
	// ParserJUnit reads a JUnit XML report, which nearly every runner can
	// write: pytest --junitxml, Maven Surefire, Gradle, cargo nextest,
	// dotnet test, RSpec, PHPUnit, go-junit-report. The command names the
	// report with {report}, a file or a directory of *.xml files. Tests are
	// keyed "<classname>::<name>".
	ParserJUnit = "junit"
)

// ReportPlaceholder in a test command is replaced by the path the JUnit
// report should be written to.
const ReportPlaceholder = "{report}"

// TestsPlaceholder in a test command is replaced by the task's test files,
// so each run covers only the tests the commit touched. A big suite (five
// minutes for SupplyNerve's 2,893 Vitest tests) then takes seconds a run.
const TestsPlaceholder = "{tests}"

// SuiteTest is the single test name used by the exit parser.
const SuiteTest = "suite"

// DefaultGoTestCmd runs every package with caching off so results are real.
var DefaultGoTestCmd = []string{"go", "test", "-json", "-count=1", "./..."}

// TestRun is the outcome of running a test command once.
type TestRun struct {
	Results map[string]Status
	Output  string // raw output tail, for debugging
	Elapsed time.Duration
}

// RunTests executes cmd in dir and parses its results. A non-zero exit is
// expected when tests fail and is not an error; only a command that could not
// start, or a timeout, is.
func RunTests(ctx context.Context, dir string, cmd []string, parser string, timeout time.Duration) (TestRun, error) {
	report := ""
	if parser == ParserJUnit {
		d, err := os.MkdirTemp("", "relay-junit-*")
		if err != nil {
			return TestRun{}, err
		}
		defer func() { _ = os.RemoveAll(d) }()
		report = filepath.Join(d, "report.xml")
		cmd = replaceArg(cmd, ReportPlaceholder, report)
	}
	if timeout <= 0 {
		timeout = 20 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := exec.CommandContext(cctx, cmd[0], cmd[1:]...)
	c.Dir = dir
	// Reports are read from stdout alone; the combined output is for people.
	// exec copies stdout and stderr in separate goroutines, so the shared
	// buffer is locked, or lines from the two would be torn apart.
	var out lockedBuffer
	var stdout bytes.Buffer
	c.Stdout, c.Stderr = io.MultiWriter(&out, &stdout), &out
	start := time.Now()
	err := c.Run()
	run := TestRun{Elapsed: time.Since(start), Output: tail(out.String(), 20000)}
	if cctx.Err() != nil {
		return run, cctx.Err()
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return run, err
	}
	switch parser {
	case ParserVitest, ParserJest:
		run.Results = ParseVitestJSON(dir, stdout.Bytes())
	case ParserJUnit:
		run.Results = ParseJUnitReport(report)
	case ParserExit:
		st := Pass
		if err != nil {
			st = Fail
		}
		run.Results = map[string]Status{SuiteTest: st}
	default:
		run.Results = ParseGoTestJSON(bytes.NewReader(stdout.Bytes()))
	}
	return run, nil
}

// ParseGoTestJSON reads `go test -json` output. Tests in a package that failed
// to build never emit events, so they are simply absent; callers treat absent
// as not passing.
func ParseGoTestJSON(r io.Reader) map[string]Status {
	type event struct {
		Action  string
		Package string
		Test    string
	}
	res := map[string]Status{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] != '{' {
			continue // build errors and other non-JSON noise
		}
		var e event
		if json.Unmarshal(line, &e) != nil || e.Test == "" {
			continue
		}
		key := e.Package + "::" + e.Test
		switch e.Action {
		case "pass":
			res[key] = Pass
		case "fail":
			res[key] = Fail
		case "skip":
			res[key] = Skip
		}
	}
	return res
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "...[truncated]...\n" + s[len(s)-n:]
}

// IsTestFile decides which changed files belong to the hidden test patch,
// by Go convention: *_test.go and anything under a testdata directory.
func IsTestFile(path string) bool {
	return strings.HasSuffix(path, "_test.go") ||
		strings.HasPrefix(path, "testdata/") || strings.Contains(path, "/testdata/")
}

// Test files by ecosystem. testFile is a file a runner runs; testTree is
// a directory whose contents (helpers and fixtures too) are hidden tests.
var (
	testFile = regexp.MustCompile(`(` +
		`\.(test|spec)\.[cm]?[jt]sx?$|` + // Vitest, Jest, Mocha
		`(^|/)test_[^/]*\.py$|_test\.py$|` + // pytest
		`_spec\.rb$|_test\.rb$|` + // RSpec, Minitest
		`(^|/)[^/]*Tests?\.(java|kt|cs|php|swift)$|` + // JUnit, xUnit, PHPUnit, XCTest
		`_test\.exs?$` + // ExUnit
		`)`)
	testTree = regexp.MustCompile(`(^|/)(tests?|__tests__|spec|src/test|[^/]*\.Tests)/`)
)

// IsTestFileFor is IsTestFile for a parser's language: Go conventions for
// gotest, every other ecosystem's for the rest. Rust unit tests and other
// tests that live inside source files cannot be hidden this way; such a
// commit has no test-only change to hide and is rejected.
func IsTestFileFor(path, parser string) bool {
	if parser == ParserGoTest {
		return IsTestFile(path)
	}
	return testFile.MatchString(path) || testTree.MatchString(path)
}

// RunnableTest reports whether a hidden test file is one the runner runs
// (as opposed to a helper or fixture), so it can stand in for {tests}.
func RunnableTest(path, parser string) bool {
	if parser == ParserGoTest {
		return strings.HasSuffix(path, "_test.go")
	}
	return testFile.MatchString(path)
}

func replaceArg(cmd []string, placeholder, value string) []string {
	out := make([]string, len(cmd))
	for i, a := range cmd {
		out[i] = strings.ReplaceAll(a, placeholder, value)
	}
	return out
}

// ExpandTests replaces {tests} in a command with the test files.
func ExpandTests(cmd, files []string) []string {
	var out []string
	for _, a := range cmd {
		if a == TestsPlaceholder {
			out = append(out, files...)
			continue
		}
		out = append(out, a)
	}
	return out
}

// ParseVitestJSON reads Vitest's JSON report. A test file that failed to
// load lists no tests, so its tests are absent, which callers treat as not
// passing. File names are made relative to dir.
func ParseVitestJSON(dir string, stdout []byte) map[string]Status {
	type report struct {
		TestResults []struct {
			Name             string `json:"name"`
			AssertionResults []struct {
				FullName string `json:"fullName"`
				Status   string `json:"status"`
			} `json:"assertionResults"`
		} `json:"testResults"`
	}
	var r report
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &r); err != nil {
		// Something printed before the report: start at the report itself.
		i := bytes.LastIndex(stdout, []byte(`{"numTotalTestSuites"`))
		if i < 0 || json.Unmarshal(stdout[i:], &r) != nil {
			return map[string]Status{}
		}
	}
	out := map[string]Status{}
	for _, f := range r.TestResults {
		name := f.Name
		if rel, err := filepath.Rel(dir, f.Name); err == nil && !strings.HasPrefix(rel, "..") {
			name = filepath.ToSlash(rel)
		}
		for _, a := range f.AssertionResults {
			st := Skip
			switch a.Status {
			case "passed":
				st = Pass
			case "failed":
				st = Fail
			}
			out[name+"::"+a.FullName] = st
		}
	}
	return out
}

// ParseJUnitReport reads a JUnit XML file, or every *.xml file in a
// directory. A missing report gives no results: every test is absent,
// which callers treat as not passing.
func ParseJUnitReport(path string) map[string]Status {
	out := map[string]Status{}
	files := []string{path}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		files, _ = filepath.Glob(filepath.Join(path, "*.xml"))
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err == nil {
			parseJUnit(b, out)
		}
	}
	return out
}

type junitSuite struct {
	Suites []junitSuite `xml:"testsuite"`
	Cases  []struct {
		Class   string    `xml:"classname,attr"`
		Name    string    `xml:"name,attr"`
		File    string    `xml:"file,attr"`
		Failure *struct{} `xml:"failure"`
		Error   *struct{} `xml:"error"`
		Skipped *struct{} `xml:"skipped"`
	} `xml:"testcase"`
}

func parseJUnit(b []byte, out map[string]Status) {
	var root junitSuite // <testsuites> or a lone <testsuite>: both decode into it
	if xml.Unmarshal(b, &root) != nil {
		return
	}
	var walk func(s junitSuite)
	walk = func(s junitSuite) {
		for _, c := range s.Cases {
			class := firstOf(c.Class, c.File)
			st := Pass
			switch {
			case c.Failure != nil || c.Error != nil:
				st = Fail
			case c.Skipped != nil:
				st = Skip
			}
			out[class+"::"+c.Name] = st
		}
		for _, sub := range s.Suites {
			walk(sub)
		}
	}
	walk(root)
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// lockedBuffer is a bytes.Buffer safe for two writers.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
