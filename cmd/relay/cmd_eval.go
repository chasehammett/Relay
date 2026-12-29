// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay eval / report / export: run solvers on mined tasks, summarise the
// results, and hand patches to the official SWE-bench harness.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/eval"
	"github.com/chasehammett/relay/internal/telemetry"
)

// multiFlag collects a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

const solverHelp = `solver to run (repeatable):
  oracle-gold | oracle-empty | oracle-delete-tests   harness checks
  relay:<config.json>                                 the full pipeline
  solo:<config.json>:<agent>                          one agent, one call`

func cmdEval(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("eval", flag.ExitOnError)
	tasks := fs.String("tasks", "tasks.jsonl", "dataset from relay mine")
	out := fs.String("out", "results.jsonl", "results file (appended; reruns resume)")
	seeds := fs.Int("seeds", 1, "repeat each task/solver pair this many times")
	cases := fs.String("cases", "", "directory of case files from relay qualify: run and score only qualified cases")
	var sel solverSelection
	fs.StringVar(&sel.ablate, "ablate", "", "relay.json: run the pipeline, each feature switched off, and single-agent baselines")
	fs.StringVar(&sel.chaos, "chaos", "", "relay.json: run the pipeline with each agent broken on purpose (planner blip, worker flaky/down/no-op, verifier down)")
	fs.BoolVar(&sel.noOracles, "no-oracles", false, "skip the oracle harness checks")
	fs.Var(&sel.specs, "solver", solverHelp)
	_ = fs.Parse(args)

	insts, err := eval.ReadJSONL[eval.Instance](*tasks)
	if err != nil {
		return err
	}
	var caseSet map[string]*eval.Case
	if *cases != "" {
		if caseSet, err = eval.LoadCases(*cases, insts); err != nil {
			return err
		}
		var keep []eval.Instance
		for _, in := range insts {
			if c := caseSet[in.InstanceID]; c != nil && c.Effective() == eval.Qualified {
				in.ProblemStatement = eval.TaskText(&in, c) // solvers see the numbered requirements
				keep = append(keep, in)
			} else {
				fmt.Fprintf(os.Stderr, "skipping %s: case is not qualified\n", in.InstanceID)
			}
		}
		if len(keep) == 0 {
			return errors.New("no qualified cases; run relay qualify")
		}
		insts = keep
	}
	solvers, err := sel.build(ctx)
	if err != nil {
		return err
	}
	shutdown, err := telemetry.Setup(ctx, strings.TrimSuffix(*out, ".jsonl")+".trace.jsonl")
	if err != nil {
		return err
	}
	defer func() {
		if err := shutdown(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, "relay: flushing trace:", err)
		}
	}()

	recs, err := eval.Run(ctx, insts, solvers, eval.Options{Seeds: *seeds, Out: *out, Log: os.Stderr})
	fmt.Println()
	if caseSet != nil {
		fmt.Print(eval.ReportCases(recs, caseSet))
	} else {
		fmt.Print(eval.Report(recs, len(insts)))
	}
	return err
}

// solverSelection is what the eval flags ask for.
type solverSelection struct {
	ablate, chaos string
	noOracles     bool
	specs         multiFlag
}

// build turns the flags into solvers: the oracles (unless disabled), the
// ablation set, the chaos set (with an unbroken baseline), then any -solver.
func (s *solverSelection) build(ctx context.Context) ([]eval.Solver, error) {
	var solvers []eval.Solver
	if !s.noOracles {
		solvers = append(solvers, eval.Gold{}, eval.Empty{}, eval.DeleteTests{})
	}
	if s.ablate != "" {
		cfg, err := loadTrusted(s.ablate)
		if err != nil {
			return nil, err
		}
		ab, err := eval.Ablations(ctx, "relay", cfg, eval.ConfigRoles(cfg))
		if err != nil {
			return nil, err
		}
		solvers = append(solvers, ab...)
	}
	if s.chaos != "" {
		cfg, err := loadTrusted(s.chaos)
		if err != nil {
			return nil, err
		}
		if !hasSolver(solvers, "relay") {
			solvers = append(solvers, &eval.RelaySolver{ID: "relay", Cfg: cfg, Roles: eval.ConfigRoles(cfg)})
		}
		solvers = append(solvers, eval.Chaos("relay", cfg, eval.ConfigRoles(cfg), eval.DefaultScenarios)...)
	}
	for _, spec := range s.specs {
		sv, err := parseSolver(ctx, spec)
		if err != nil {
			return nil, err
		}
		if !isOracle(sv.Name()) || s.noOracles {
			solvers = append(solvers, sv)
		}
	}
	if len(solvers) == 0 {
		return nil, errors.New("no solvers; use -ablate relay.json, -chaos relay.json, or -solver")
	}
	return solvers, nil
}

func hasSolver(ss []eval.Solver, name string) bool {
	for _, s := range ss {
		if s.Name() == name {
			return true
		}
	}
	return false
}

func isOracle(name string) bool { return strings.HasPrefix(name, "oracle-") }

func parseSolver(ctx context.Context, spec string) (eval.Solver, error) {
	parts := strings.Split(spec, ":")
	switch parts[0] {
	case "oracle-gold":
		return eval.Gold{}, nil
	case "oracle-empty":
		return eval.Empty{}, nil
	case "oracle-delete-tests":
		return eval.DeleteTests{}, nil
	case "relay":
		if len(parts) != 2 {
			return nil, fmt.Errorf("want relay:<config.json>, got %q", spec)
		}
		cfg, err := loadTrusted(parts[1])
		if err != nil {
			return nil, err
		}
		name := "relay-" + strings.TrimSuffix(filepath.Base(parts[1]), filepath.Ext(parts[1]))
		return &eval.RelaySolver{ID: name, Cfg: cfg, Roles: eval.ConfigRoles(cfg)}, nil
	case "solo":
		if len(parts) != 3 {
			return nil, fmt.Errorf("want solo:<config.json>:<agent>, got %q", spec)
		}
		cfg, err := loadTrusted(parts[1])
		if err != nil {
			return nil, err
		}
		as, ok := cfg.Agents[parts[2]]
		if !ok {
			return nil, fmt.Errorf("agent %q not in %s", parts[2], parts[1])
		}
		a, err := config.Build(ctx, parts[2], as)
		if err != nil {
			return nil, err
		}
		return &eval.Solo{ID: "solo-" + parts[2], Agent: a}, nil
	}
	return nil, fmt.Errorf("unknown solver %q\n%s", spec, solverHelp)
}

func cmdReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	results := fs.String("results", "results.jsonl", "results file from relay eval")
	out := fs.String("out", "", "also write the report to this file")
	tasks := fs.String("tasks", "tasks.jsonl", "dataset, used with -cases to find each case file")
	cases := fs.String("cases", "", "directory of case files: score only qualified cases and list the rest")
	_ = fs.Parse(args)
	recs, err := eval.ReadJSONL[eval.Record](*results)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, r := range recs {
		ids[r.InstanceID] = true
	}
	rep := ""
	if *cases != "" {
		insts, err := eval.ReadJSONL[eval.Instance](*tasks)
		if err != nil {
			return err
		}
		set, err := eval.LoadCases(*cases, insts)
		if err != nil {
			return err
		}
		rep = eval.ReportCases(recs, set)
	} else {
		rep = eval.Report(recs, len(ids))
	}
	fmt.Print(rep)
	if *out != "" {
		return os.WriteFile(*out, []byte(rep), 0o644)
	}
	return nil
}

// cmdRegrade grades recorded patches again under the current grading rules.
func cmdRegrade(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("regrade", flag.ExitOnError)
	tasks := fs.String("tasks", "tasks.jsonl", "dataset the results were graded on")
	results := fs.String("results", "results.jsonl", "results file from relay eval")
	out := fs.String("out", "", "where to write the regraded results (required; the original is kept)")
	_ = fs.Parse(args)
	if *out == "" || *out == *results {
		return errors.New("-out must name a new file; the original results are kept")
	}
	insts, err := eval.ReadJSONL[eval.Instance](*tasks)
	if err != nil {
		return err
	}
	recs, err := eval.ReadJSONL[eval.Record](*results)
	if err != nil {
		return err
	}
	re := eval.Regrade(ctx, insts, recs, 10*time.Minute)
	changed := 0
	for i := range re {
		if re[i].Resolved != recs[i].Resolved || re[i].Status != recs[i].Status {
			changed++
			fmt.Printf("%-28s %-22s seed %d  %s -> %s\n", re[i].InstanceID, re[i].Solver, re[i].Seed, recs[i].Status, re[i].Status)
		}
	}
	if err := writeJSONL(*out, re); err != nil {
		return err
	}
	fmt.Printf("%d record(s) regraded, %d changed; written to %s\n", len(re), changed, *out)
	return ctx.Err()
}

func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	results := fs.String("results", "results.jsonl", "results file from relay eval")
	solver := fs.String("solver", "relay", "solver whose patches to export")
	seed := fs.Int("seed", 1, "which seed")
	out := fs.String("out", "predictions.jsonl", "SWE-bench predictions file")
	_ = fs.Parse(args)
	recs, err := eval.ReadJSONL[eval.Record](*results)
	if err != nil {
		return err
	}
	preds := eval.Predictions(recs, *solver, *seed)
	if len(preds) == 0 {
		return fmt.Errorf("no results for solver %q seed %d", *solver, *seed)
	}
	if err := writeJSONL(*out, preds); err != nil {
		return err
	}
	fmt.Printf("wrote %d predictions to %s\n", len(preds), *out)
	return nil
}
