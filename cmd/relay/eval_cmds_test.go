// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// quiet runs f with stdout and stderr sent to a pipe, and returns what it
// printed, so command tests can check output without cluttering the log.
func quiet(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	ferr := f()
	_ = w.Close()
	os.Stdout, os.Stderr = stdout, stderr
	return <-done, ferr
}

// calcBench builds the calc benchmark repository and mines it.
func calcBench(t *testing.T) (dir, tasks string) {
	t.Helper()
	dir = t.TempDir()
	repo := filepath.Join(dir, "calc")
	if out, err := exec.Command("sh", "../../examples/benchmarks/calc/build.sh", repo).CombinedOutput(); err != nil {
		t.Fatalf("build.sh: %v\n%s", err, out)
	}
	tasks = filepath.Join(dir, "tasks.jsonl")
	if out, err := quiet(t, func() error {
		return cmdMine(context.Background(), []string{"-repo", repo, "-since", "2026-10-01", "-runs", "1", "-out", tasks})
	}); err != nil {
		t.Fatalf("mine: %v\n%s", err, out)
	}
	return dir, tasks
}

// The whole measurement workflow from the command line, on the calc
// benchmark: mine, qualify with the shipped case files, review, evaluate the
// oracles on qualified cases, report, export, regrade and the review page.
func TestEvaluationCommands(t *testing.T) {
	ctx := context.Background()
	dir, tasks := calcBench(t)
	cases := filepath.Join(dir, "cases")
	if err := os.MkdirAll(cases, 0o755); err != nil {
		t.Fatal(err)
	}
	src, _ := filepath.Glob("../../examples/benchmarks/calc/cases/*.case.json")
	for _, f := range src {
		b, _ := os.ReadFile(f)
		os.WriteFile(filepath.Join(cases, filepath.Base(f)), b, 0o644)
	}
	out, err := quiet(t, func() error {
		return cmdQualify(ctx, []string{"-tasks", tasks, "-cases", cases, "-runs", "1", "-max-hunks", "0"})
	})
	if err != nil || !strings.Contains(out, "3 qualified, 0 rejected, 0 inconclusive") {
		t.Fatalf("qualify: %v\n%s", err, out)
	}
	if _, err := quiet(t, func() error {
		return cmdQualify(ctx, []string{"-tasks", tasks, "-cases", cases, "-only", "no-such-task"})
	}); err == nil {
		t.Error("qualify -only with no match should fail")
	}
	id := strings.TrimSuffix(filepath.Base(src[0]), ".case.json")
	out, err = quiet(t, func() error {
		return cmdReview([]string{"-cases", cases, "-case", id, "-reviewer", "chase", "-verdict", "rejected",
			"-confidence", "high", "-link", "https://example.com/rec", "-note", "R1 is checked with one value only"})
	})
	if err != nil || !strings.Contains(out, "effective verdict rejected") {
		t.Fatalf("review: %v\n%s", err, out)
	}
	for _, bad := range [][]string{
		{"-cases", cases}, // no -case
		{"-cases", cases, "-case", "nope", "-note", "x"},                                    // no case file
		{"-cases", cases, "-case", id, "-verdict", "maybe", "-note", "x", "-reviewer", "r"}, // bad verdict
	} {
		if _, err := quiet(t, func() error { return cmdReview(bad) }); err == nil {
			t.Errorf("review %v should fail", bad)
		}
	}

	results := filepath.Join(dir, "results.jsonl")
	out, err = quiet(t, func() error {
		return cmdEval(ctx, []string{"-tasks", tasks, "-cases", cases, "-out", results})
	})
	if err != nil || !strings.Contains(out, "2 of 2 cases are qualified and scored") || !strings.Contains(out, "skipping "+id) {
		t.Fatalf("eval: %v\n%s", err, out)
	}
	report := filepath.Join(dir, "report.md")
	for _, args := range [][]string{
		{"-results", results, "-tasks", tasks, "-cases", cases, "-out", report},
		{"-results", results},
	} {
		if out, err := quiet(t, func() error { return cmdReport(args) }); err != nil || !strings.Contains(out, "Harness checks") {
			t.Fatalf("report %v: %v\n%s", args, err, out)
		}
	}
	if b, _ := os.ReadFile(report); !strings.Contains(string(b), "## Case quality\n\n2 of 2 cases are qualified and scored") {
		t.Errorf("report file:\n%s", b)
	}
	preds := filepath.Join(dir, "preds.jsonl")
	if out, err := quiet(t, func() error {
		return cmdExport([]string{"-results", results, "-solver", "oracle-gold", "-out", preds})
	}); err != nil || !strings.Contains(out, "wrote 2 predictions") {
		t.Fatalf("export: %v\n%s", err, out)
	}
	if _, err := quiet(t, func() error { return cmdExport([]string{"-results", results, "-solver", "nobody"}) }); err == nil {
		t.Error("export of an unknown solver should fail")
	}
	regraded := filepath.Join(dir, "regraded.jsonl")
	if out, err := quiet(t, func() error {
		return cmdRegrade(ctx, []string{"-tasks", tasks, "-results", results, "-out", regraded})
	}); err != nil || !strings.Contains(out, "0 changed") {
		t.Fatalf("regrade: %v\n%s", err, out)
	}
	if _, err := quiet(t, func() error {
		return cmdRegrade(ctx, []string{"-tasks", tasks, "-results", results, "-out", results})
	}); err == nil {
		t.Error("regrade must not overwrite the original results")
	}
	page := filepath.Join(dir, "cases.html")
	if out, err := quiet(t, func() error {
		return cmdCases(ctx, []string{"-tasks", tasks, "-cases", cases, "-results", results, "-out", page})
	}); err != nil || !strings.Contains(out, page) {
		t.Fatalf("cases: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(page); !strings.Contains(string(b), "R1 is checked with one value only") {
		t.Error("the review page lacks the review")
	}
	// -cases with nothing qualified refuses to run.
	empty := filepath.Join(dir, "empty-cases")
	os.MkdirAll(empty, 0o755)
	if _, err := quiet(t, func() error {
		return cmdEval(ctx, []string{"-tasks", tasks, "-cases", empty, "-out", filepath.Join(dir, "r2.jsonl")})
	}); err == nil {
		t.Error("eval with no qualified cases should fail")
	}
}

func TestICMCommand(t *testing.T) {
	if out, err := quiet(t, func() error { return cmdICM([]string{"check", "-C", "../.."}) }); err != nil || !strings.Contains(out, "walk test passes") {
		t.Fatalf("relay's own repository: %v\n%s", err, out)
	}
	dir := t.TempDir()
	if _, err := quiet(t, func() error { return cmdICM([]string{"check", "-C", dir}) }); err == nil {
		t.Error("a folder with no AGENTS.md passed")
	}
	if _, err := quiet(t, func() error { return cmdICM([]string{"pointers", "-C", dir}) }); err == nil {
		t.Error("pointers with no AGENTS.md to point at")
	}
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# x\n"), 0o644)
	if out, err := quiet(t, func() error { return cmdICM([]string{"pointers", "-C", dir}) }); err != nil || !strings.Contains(out, "wrote CLAUDE.md") {
		t.Fatalf("pointers: %v\n%s", err, out)
	}
	if out, _ := quiet(t, func() error { return cmdICM([]string{"pointers", "-C", dir}) }); !strings.Contains(out, "already exists") {
		t.Errorf("second run: %s", out)
	}
	for _, bad := range [][]string{nil, {"frobnicate"}} {
		if err := cmdICM(bad); err == nil {
			t.Errorf("icm %v should fail", bad)
		}
	}
}

// Every way of naming solvers builds the solvers it names, and bad specs
// say what was wrong.
func TestSolverSelection(t *testing.T) {
	ctx := context.Background()
	_, cfg := scriptRepo(t)
	solo := filepath.Join(t.TempDir(), "solo.json")
	os.WriteFile(solo, []byte(`{"agents":{"a":{"type":"openai","base_url":"http://127.0.0.1:1/v1","model_id":"m","api_key_env":"NO_KEY"}},
		"roles":{"planner":"a","worker":"a","verifier":"a"}}`), 0o644)
	t.Setenv("NO_KEY", "x")
	sel := solverSelection{ablate: cfg, chaos: cfg}
	sel.specs = multiFlag{"relay:" + cfg, "solo:" + solo + ":a", "oracle-gold", "oracle-empty", "oracle-delete-tests"}
	solvers, err := sel.build(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, s := range solvers {
		names[s.Name()] = true
	}
	for _, want := range []string{"oracle-gold", "relay", "relay-no-retry", "relay-chaos-worker-down", "relay-relay", "solo-a"} {
		if !names[want] {
			t.Errorf("no solver %s in %v", want, names)
		}
	}
	none := solverSelection{noOracles: true}
	if _, err := none.build(ctx); err == nil {
		t.Error("no solvers at all should fail")
	}
	only := solverSelection{noOracles: true, specs: multiFlag{"oracle-gold"}}
	if s, err := only.build(ctx); err != nil || len(s) != 1 {
		t.Errorf("an oracle named with -no-oracles: %v %v", s, err)
	}
	for _, bad := range []string{"relay", "solo:" + solo, "solo:" + solo + ":nobody", "relay:/missing.json", "solo:/missing.json:a", "frob"} {
		if _, err := parseSolver(ctx, bad); err == nil {
			t.Errorf("solver %q should fail", bad)
		}
	}
	for _, bad := range []solverSelection{{ablate: "/missing.json"}, {chaos: "/missing.json"}} {
		if _, err := bad.build(ctx); err == nil {
			t.Errorf("%+v should fail", bad)
		}
	}
}
