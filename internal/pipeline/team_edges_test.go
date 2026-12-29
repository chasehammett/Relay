// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/team"
)

type cliOnly struct{}

func (cliOnly) Name() string { return "cli" }
func (cliOnly) Run(context.Context, agent.Request) (agent.Result, error) {
	return agent.Result{}, nil
}

// The team seat without a full run: a shared floor board, seats, the plan
// post, a task's end, a CLI agent's shell instructions and a missing advisor.
func TestTeamSeatsOnASharedBoard(t *testing.T) {
	b, err := team.Open(filepath.Join(t.TempDir(), "team.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	p := &Pipeline{Cfg: &config.Config{Team: config.Team{Enabled: true, Advisors: []string{"opus"}, MaxAsks: 2}},
		TeamBoard: b, TeamPrefix: "item-1/", ConfigPath: "/x/relay.json", Log: &log}
	if err := p.openTeam(); err != nil || p.board != b {
		t.Fatalf("a shared board: %v", err)
	}
	if err := p.openTeam(); err != nil {
		t.Fatal("a second open")
	}
	m := p.seat("t1", "t1", "")
	if m == nil || p.seat("t1", "t1", "") != m || m.MaxAsks != 2 || len(m.ExtraEnv) != 1 {
		t.Fatalf("seat: %+v", m)
	}
	if p.member("t1", "t1", "") == nil {
		t.Error("member")
	}
	if _, err := p.askAdvisor(context.Background(), "t1", "t1", "ghost", "?", ""); err == nil {
		t.Error("an unknown advisor answered")
	}
	p.postPlan(1, Plan{Understanding: "build a parser", Summary: "two tasks"}, []Task{{ID: "t1", Title: "lexer"}, {ID: "t2", Title: "parser", DependsOn: []string{"t1"}}})
	p.postPlan(2, Plan{}, []Task{{ID: "t3", Title: "fix"}})
	p.taskDone(Outcome{Task: Task{ID: "t1", Title: "lexer"}, Status: StatusFailed, Error: "tests failed\nmore"})
	all, _ := b.All()
	text := ""
	for _, msg := range all {
		text += msg.Kind + " " + msg.Text + "\n"
	}
	for _, want := range []string{"The goal, as I understand it: build a parser", "(after t1)", "Round 2 fixes", "failed: lexer - tests failed"} {
		if !strings.Contains(text, want) {
			t.Errorf("board lacks %q:\n%s", want, text)
		}
	}
	sec := p.teamSection(cliOnly{}, m)
	if !strings.Contains(sec, "relay team read") || !strings.Contains(sec, "advisors: opus") {
		t.Errorf("a CLI agent's team section: %s", sec)
	}
	if p.teamSection(cliOnly{}, nil) != "" {
		t.Error("no seat, no section")
	}
	other, _ := b.Join("item-2/t1", "builder", nil)
	b.Post(team.Message{From: other, Kind: team.KindNote, Text: "not ours"})
	b.Post(team.Message{From: m.Who, Kind: team.KindNote, Text: "ours"})
	rep := &Report{}
	p.tallyTeam(rep)
	if rep.Team == nil || rep.Team.ByKind[team.KindNote] != 1 || rep.Team.ByKind[team.KindPlan] != 2 {
		t.Errorf("tally counts this run's agents, by their seats: %+v", rep.Team)
	}
	if len(rep.Team.Kinds()) == 0 {
		t.Error("kinds")
	}

	off := &Pipeline{Cfg: &config.Config{}}
	if err := off.openTeam(); err != nil || off.board != nil {
		t.Error("team off opens nothing")
	}
	if off.seat("t1", "t1", "") != nil || off.member("t1", "t1", "") != nil || off.teamLog(10) != "" {
		t.Error("no board, no seats")
	}
	off.postPlan(1, Plan{}, nil)
	off.taskDone(Outcome{})
	off.tallyTeam(&Report{})
}
