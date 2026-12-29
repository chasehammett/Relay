// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay qualify and relay review: decide whether each task's grading can be
// trusted, and record what a person concluded.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/eval"
	"github.com/chasehammett/relay/internal/view"
)

func cmdQualify(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("qualify", flag.ExitOnError)
	tasks := fs.String("tasks", "tasks.jsonl", "dataset from relay mine")
	cases := fs.String("cases", "cases", "directory of case files (<id>.case.json); missing ones are created")
	runs := fs.Int("runs", 2, "grades of the gold, known-bad and alternative patches; results must agree every run")
	maxHunks := fs.Int("max-hunks", 20, "gold hunks to drop one at a time (0 skips the probe)")
	only := fs.String("only", "", "qualify only this instance id")
	timeout := fs.Duration("timeout", 10*time.Minute, "per test run")
	_ = fs.Parse(args)
	if *maxHunks == 0 {
		*maxHunks = -1
	}

	insts, err := eval.ReadJSONL[eval.Instance](*tasks)
	if err != nil {
		return err
	}
	warnIfVisible(*cases, insts)
	counts := map[string]int{}
	n := 0
	for i := range insts {
		in := &insts[i]
		if *only != "" && in.InstanceID != *only {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		c, err := eval.LoadCase(*cases, in.InstanceID)
		if err != nil {
			return err
		}
		q := eval.Qualify(ctx, in, c, eval.QualifyOptions{Runs: *runs, MaxHunks: *maxHunks, Timeout: *timeout, Log: os.Stderr})
		if err := eval.SaveCase(*cases, c); err != nil {
			return err
		}
		n++
		counts[q.Verdict]++
		fmt.Printf("%-28s %s\n", in.InstanceID, q.Verdict)
		for _, f := range q.Reasons {
			fmt.Printf("    %s: %s\n", f.Code, f.Detail)
		}
		for _, f := range q.Warnings {
			fmt.Printf("    warning %s: %s\n", f.Code, f.Detail)
		}
	}
	if n == 0 {
		return errors.New("no tasks matched")
	}
	fmt.Printf("\n%d case(s): %d qualified, %d rejected, %d inconclusive. Records in %s/.\n",
		n, counts[eval.Qualified], counts[eval.Rejected], counts[eval.Inconclusive], strings.TrimSuffix(*cases, "/"))
	fmt.Println("Add requirements, known_bad and accepted_alternatives to a case file and rerun to probe its tests harder.")
	return nil
}

func cmdReview(args []string) error {
	fs := flag.NewFlagSet("review", flag.ExitOnError)
	cases := fs.String("cases", "cases", "directory of case files")
	id := fs.String("case", "", "instance id to review")
	reviewer := fs.String("reviewer", "", "who is reviewing (default: your login)")
	verdict := fs.String("verdict", "", "qualified, rejected or inconclusive; empty agrees with the qualification")
	note := fs.String("note", "", "justification: what you checked and concluded, citing the requirement and the line of the record (required)")
	confidence := fs.String("confidence", "", "high, medium or low")
	link := fs.String("link", "", "URL of a recording or write-up of the review")
	_ = fs.Parse(args)
	if *id == "" {
		return errors.New("-case is required")
	}
	if *reviewer == "" {
		if u, err := user.Current(); err == nil {
			*reviewer = u.Username
		}
	}
	if _, err := os.Stat(eval.CasePath(*cases, *id)); err != nil {
		return fmt.Errorf("no case file for %s in %s: run relay qualify first", *id, *cases)
	}
	c, err := eval.LoadCase(*cases, *id)
	if err != nil {
		return err
	}
	if err := c.AddReviewWith(eval.Review{Reviewer: *reviewer, Verdict: *verdict, Note: *note, Confidence: *confidence, Link: *link, At: time.Now()}); err != nil {
		return err
	}
	if err := eval.SaveCase(*cases, c); err != nil {
		return err
	}
	fmt.Printf("%s: qualification %s, effective verdict %s (review by %s recorded)\n", *id, c.Qualification.Verdict, c.Effective(), *reviewer)
	return nil
}

func cmdCases(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("cases", flag.ExitOnError)
	tasks := fs.String("tasks", "tasks.jsonl", "dataset from relay mine")
	cases := fs.String("cases", "cases", "directory of case files")
	results := fs.String("results", "", "results file from relay eval, to set relay's verdicts against the hidden tests")
	out := fs.String("out", "cases.html", "where to write the review page (for evaluators only: it shows gold patches)")
	open := fs.Bool("open", false, "open the page in a browser")
	_ = fs.Parse(args)
	insts, err := eval.ReadJSONL[eval.Instance](*tasks)
	if err != nil {
		return err
	}
	set, err := eval.LoadCases(*cases, insts)
	if err != nil {
		return err
	}
	var recs []eval.Record
	if *results != "" {
		if recs, err = eval.ReadJSONL[eval.Record](*results); err != nil {
			return err
		}
	}
	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	if err := view.RenderCases(f, view.BuildCases(insts, set, recs, *cases, time.Now())); err != nil {
		_ = f.Close() // the render error is what matters
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println(*out)
	if *open {
		return openBrowser(ctx, *out)
	}
	return nil
}

// warnIfVisible says when case files sit inside a task's repository, where
// a commit could carry gold patches into a later task's base.
func warnIfVisible(casesDir string, insts []eval.Instance) {
	abs, err := filepath.Abs(casesDir)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, in := range insts {
		repo, err := filepath.Abs(in.Repo)
		if err != nil || seen[repo] {
			continue
		}
		seen[repo] = true
		if rel, err := filepath.Rel(repo, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			fmt.Fprintf(os.Stderr, "warning: %s is inside %s. Case files hold gold patches and hidden tests: keep them out of the repository (or git-ignored) so no commit carries them to a solver.\n", casesDir, in.Repo)
		}
	}
}
