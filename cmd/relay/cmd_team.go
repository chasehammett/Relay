// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay team: the team channel from a shell. CLI agents (Claude Code, Codex,
// OpenCode) on a team run use it to talk to the agents working beside them,
// and you can use it to watch a run's agents coordinate or to tell them
// something mid-run. Inside a run, RELAY_TEAM and RELAY_TEAM_MEMBER say which
// board and who is speaking; outside one, it opens the latest run's board as
// "human".

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/redact"
	"github.com/chasehammett/relay/internal/team"
	"github.com/chasehammett/relay/internal/workspace"
)

const teamUsage = `relay team: the channel a run's agents share

  relay team read [-all]                           what teammates posted for you since you last read
  relay team post [-to NAME] [-kind K] [-files a,b] "text"
                                                   kind: note, question, answer, blocker, release, proof
  relay team claim FILE...                         claim files before you edit them; says who holds one already
  relay team ask -to ADVISOR "question"            wait for an advisor's answer (team.advisors)
  relay team log [-run ID] [-follow]               the whole conversation; -follow keeps printing

Inside a run the board and your name come from RELAY_TEAM and RELAY_TEAM_MEMBER.
Outside one, -run picks a run (default the latest) and you post as "human".
`

func cmdTeam(ctx context.Context, args []string) error { return cmdTeamTo(ctx, args, os.Stdout) }

func cmdTeamTo(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "help" {
		fmt.Fprint(out, teamUsage)
		return nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "read":
		return teamRead(rest, out)
	case "post":
		return teamPost(rest, out)
	case "claim":
		return teamClaim(rest, out)
	case "ask":
		return teamAsk(ctx, rest, out)
	case "log":
		return teamLog(ctx, rest, out)
	}
	return fmt.Errorf("unknown team command %q\n\n%s", sub, teamUsage)
}

// teamSeat is the board and the speaker for this process.
func teamSeat(runID string) (*team.Board, string, error) {
	path := os.Getenv(team.EnvBoard)
	if path == "" {
		var err error
		if path, err = latestBoard(runID); err != nil {
			return nil, "", err
		}
	}
	if _, err := os.Stat(path); err != nil {
		return nil, "", fmt.Errorf("no team channel at %s: is the run's team enabled?", path)
	}
	b, err := team.Open(path)
	if err != nil {
		return nil, "", err
	}
	who := os.Getenv(team.EnvMember)
	if who == "" {
		who = "human"
	}
	return b, who, nil
}

// latestBoard finds the team channel of run id, or of the newest run that has one.
func latestBoard(id string) (string, error) {
	root, err := workspace.Root(context.Background(), ".")
	if err != nil {
		root = "."
	}
	runs := filepath.Join(root, ".relay", "runs")
	if id != "" {
		return filepath.Join(runs, id, "team.jsonl"), nil
	}
	matches, _ := filepath.Glob(filepath.Join(runs, "*", "team.jsonl"))
	var best string
	var bestAt time.Time
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.ModTime().After(bestAt) {
			best, bestAt = m, fi.ModTime()
		}
	}
	if best == "" {
		return "", errors.New("no run with a team channel here; set \"team\": {\"enabled\": true} in relay.json and start a run")
	}
	return best, nil
}

func teamRead(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("team read", flag.ExitOnError)
	all := fs.Bool("all", false, "everything, not only what is new for you")
	run := fs.String("run", "", "run ID (outside a run; default the latest)")
	_ = fs.Parse(args)
	b, who, err := teamSeat(*run)
	if err != nil {
		return err
	}
	cursorFile := b.Path() + ".read-" + safeName(who)
	last := 0
	if !*all {
		if data, err := os.ReadFile(cursorFile); err == nil {
			last, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
	}
	msgs, err := b.Since(last)
	if err != nil {
		return err
	}
	var mine []team.Message
	for _, m := range msgs {
		last = m.ID
		if *all || (m.From != who && m.For(who)) {
			mine = append(mine, m)
		}
	}
	if err := os.WriteFile(cursorFile, []byte(strconv.Itoa(last)), 0o600); err != nil {
		return err
	}
	if len(mine) == 0 {
		fmt.Fprintln(out, "nothing new from the team")
		return nil
	}
	fmt.Fprint(out, team.Format(mine))
	return nil
}

func teamPost(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("team post", flag.ExitOnError)
	to := fs.String("to", "", "a teammate's name (default everyone)")
	kind := fs.String("kind", team.KindNote, "note, question, answer, blocker, release or proof")
	files := fs.String("files", "", "comma-separated files the message is about")
	run := fs.String("run", "", "run ID (outside a run; default the latest)")
	_ = fs.Parse(args)
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" {
		return errors.New(`team post needs text: relay team post "what you want to say"`)
	}
	if *kind == team.KindClaim || *kind == team.KindDone || *kind == team.KindPlan {
		return fmt.Errorf("use relay team claim for claims; %s messages are posted by relay", *kind)
	}
	b, who, err := teamSeat(*run)
	if err != nil {
		return err
	}
	if err := b.Post(team.Message{From: who, To: *to, Kind: *kind, Text: redact.String(text), Files: splitList(*files)}); err != nil {
		return err
	}
	fmt.Fprintln(out, "posted")
	return nil
}

func teamClaim(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("team claim needs at least one file")
	}
	b, who, err := teamSeat("")
	if err != nil {
		return err
	}
	all, err := b.All()
	if err != nil {
		return err
	}
	held := team.Claims(all)
	var mine []string
	for _, f := range args {
		f = filepath.ToSlash(filepath.Clean(f))
		if h := held[f]; h != "" && h != who {
			fmt.Fprintf(out, "%s is already changing %s: tell them what you plan with relay team post -to %s before editing it\n", h, f, h)
			continue
		}
		mine = append(mine, f)
	}
	if len(mine) == 0 {
		return nil
	}
	if err := b.Post(team.Message{From: who, Kind: team.KindClaim, Files: mine}); err != nil {
		return err
	}
	fmt.Fprintf(out, "claimed %s\n", strings.Join(mine, ", "))
	return nil
}

// teamAsk runs an advisor read-only in this directory, the same way a run
// does for relay's own harness, and posts the question and answer.
func teamAsk(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("team ask", flag.ExitOnError)
	to := fs.String("to", "", "the advisor to ask")
	_ = fs.Parse(args)
	question := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if *to == "" || question == "" {
		return errors.New(`team ask needs an advisor and a question: relay team ask -to NAME "question"`)
	}
	b, who, err := teamSeat("")
	if err != nil {
		return err
	}
	advisors := splitList(os.Getenv(team.EnvAdvisors))
	if !slices.Contains(advisors, *to) {
		if err := b.Post(team.Message{From: who, To: *to, Kind: team.KindQuestion, Text: redact.String(question)}); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s is not an advisor (advisors: %s), so the question is posted for %s; check relay team read for the reply\n", *to, strings.Join(advisors, ", "), *to)
		return nil
	}
	if err := askBudgetLeft(b, who, advisors); err != nil {
		return err
	}
	a, err := advisorAgent(ctx, *to)
	if err != nil {
		return err
	}
	if err := b.Post(team.Message{From: who, To: *to, Kind: team.KindQuestion, Text: redact.String(question)}); err != nil {
		return err
	}
	dir, _ := os.Getwd()
	res, err := a.Run(ctx, agent.Request{Role: "advisor", Prompt: pipeline.AdvisorPrompt("", who, question, ""), Dir: dir, ReadOnly: true})
	if err != nil {
		return fmt.Errorf("%s could not answer: %w", *to, err)
	}
	answer := strings.TrimSpace(res.Output)
	if err := b.Post(team.Message{From: *to, To: who, Kind: team.KindAnswer, Text: answer, Cost: res.CostUSD}); err != nil {
		return err
	}
	fmt.Fprintln(out, answer)
	return nil
}

// askBudgetLeft enforces team.max_asks across processes, by counting this
// member's questions to advisors on the board.
func askBudgetLeft(b *team.Board, who string, advisors []string) error {
	all, err := b.All()
	if err != nil {
		return err
	}
	limit, _ := strconv.Atoi(os.Getenv(team.EnvMaxAsks))
	if limit <= 0 {
		limit = 3
	}
	asked := 0
	for _, m := range all {
		if m.From == who && m.Kind == team.KindQuestion && slices.Contains(advisors, m.To) {
			asked++
		}
	}
	if asked >= limit {
		return fmt.Errorf("you have used all %d questions to advisors for this task; decide with what you know", limit)
	}
	return nil
}

// advisorAgent builds the named advisor from the run's config.
func advisorAgent(ctx context.Context, name string) (agent.Agent, error) {
	cfgPath := os.Getenv(team.EnvConfig)
	if cfgPath == "" {
		return nil, errors.New("team ask runs inside a team run, which sets " + team.EnvConfig)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	return config.Build(ctx, name, cfg.Agents[name])
}

func teamLog(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("team log", flag.ExitOnError)
	run := fs.String("run", "", "run ID (default the latest with a team channel)")
	follow := fs.Bool("follow", false, "keep printing new messages until interrupted")
	_ = fs.Parse(args)
	b, _, err := teamSeat(*run)
	if err != nil {
		return err
	}
	last := 0
	for {
		msgs, err := b.Since(last)
		if err != nil {
			return err
		}
		if len(msgs) > 0 {
			fmt.Fprint(out, team.Format(msgs))
			last = msgs[len(msgs)-1].ID
		}
		if !*follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == '.' || r == ' ' {
			return '_'
		}
		return r
	}, s)
}
