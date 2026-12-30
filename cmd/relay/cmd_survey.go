// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/fileio"
	"github.com/chasehammett/relay/internal/survey"
	"github.com/chasehammett/relay/internal/workspace"
)

const surveyUsage = `relay survey: find the work in a repository

  relay survey                    run the project's checks and read its code and plan documents (no model calls)
  relay survey -goals 5           then have the planner turn what was found into goals relay can run
  relay survey -goals 5 -queue    and queue them on the factory line

The survey is written to .git/relay/survey/<time>/ as survey.json and SURVEY.md.
Run a goal with: relay run -goal-file .git/relay/survey/<time>/goal-1.md
`

// cmdSurvey surveys a repository, deterministically first, and optionally
// turns the findings into goals with one planner call.
func cmdSurvey(ctx context.Context, args []string) error {
	return surveyTo(ctx, args, os.Stdout)
}

func surveyTo(ctx context.Context, args []string, w io.Writer) error {
	fs := flag.NewFlagSet("survey", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("C", ".", "the repository")
	cfgPath := fs.String("c", "relay.json", "config: the planner for -goals, the factory for -queue")
	noChecks := fs.Bool("no-checks", false, "do not run the project's checks")
	goals := fs.Int("goals", 0, "ask the planner for at most this many goals (one model call)")
	focus := fs.String("focus", "", "what matters most right now, for the planner")
	budget := fs.Float64("budget", 0.10, "stop the planner call past this many dollars")
	timeout := fs.Duration("check-timeout", 10*time.Minute, "cap on each check")
	queue := fs.Bool("queue", false, "queue the goals on the factory line")
	asJSON := fs.Bool("json", false, "print the survey as JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(w, surveyUsage)
			return nil
		}
		return fmt.Errorf("%w\n\n%s", err, surveyUsage)
	}
	if *queue && *goals == 0 {
		return errors.New("-queue needs -goals")
	}
	s, err := survey.Scan(ctx, survey.Options{Root: *dir, SkipChecks: *noChecks, CheckTimeout: *timeout})
	if err != nil {
		return err
	}
	if *goals > 0 {
		if abs, err := filepath.Abs(*cfgPath); err == nil {
			s.Config = abs
		}
		cfg, err := loadTrusted(*cfgPath)
		if err != nil {
			return err
		}
		roles, err := config.BuildRolesWith(ctx, cfg, nil)
		if err != nil {
			return err
		}
		if err := s.PlanGoals(ctx, roles.Planner, survey.GoalOptions{Max: *goals, BudgetUSD: *budget, Focus: *focus}); err != nil {
			return err
		}
	}
	out, err := saveSurvey(s)
	if err != nil {
		return err
	}
	if *queue {
		if err := queueGoals(ctx, w, *cfgPath, s); err != nil {
			return err
		}
	}
	if *asJSON {
		b, _ := json.MarshalIndent(s, "", "  ")
		fmt.Fprintln(w, string(b))
		return nil
	}
	fmt.Fprint(w, s.Markdown(12))
	fmt.Fprintf(w, "\nwritten to %s\n", out)
	return nil
}

// saveSurvey writes survey.json, SURVEY.md and one goal-N.md per goal.
func saveSurvey(s *survey.Survey) (string, error) {
	dir := filepath.Join(workspace.StateDir(s.Root), "survey", s.Time.Format("20060102-150405"))
	s.Dir = dir
	if err := fileio.WriteJSON(filepath.Join(dir, "survey.json"), s, 0o644); err != nil {
		return "", err
	}
	if err := fileio.WriteAtomic(filepath.Join(dir, "SURVEY.md"), []byte(s.Markdown(0)), 0o644); err != nil {
		return "", err
	}
	for i, g := range s.Goals {
		if err := fileio.WriteAtomic(filepath.Join(dir, fmt.Sprintf("goal-%d.md", i+1)), []byte(g.Text()), 0o644); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func queueGoals(ctx context.Context, w io.Writer, cfgPath string, s *survey.Survey) error {
	f, err := openFactory(ctx, cfgPath, s.Root)
	if err != nil {
		return err
	}
	defer func() { _ = f.Store.Close() }()
	for _, g := range s.Goals {
		it, err := f.Add(g.Title, strings.TrimSpace(strings.TrimPrefix(g.Text(), g.Title)))
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "queued %s (%s, %s)\n", it.ID, g.Route, g.Size)
	}
	return nil
}
