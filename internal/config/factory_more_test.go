// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"
)

func lineWith(stages []Stage, schedules ...Schedule) *Config {
	return &Config{
		Agents:   map[string]AgentSpec{"a": {Type: "cli", Command: []string{"true"}}},
		Roles:    Roles{Planner: "a", Worker: "a", Verifier: "a"},
		Parallel: 1, MaxAttempts: 1, MaxRounds: 1, MaxTasks: 1, MaxFixTasks: 1,
		Factory: &Factory{Stages: stages, Schedules: schedules},
	}
}

func TestSplitTimeoutAndScheduleValidation(t *testing.T) {
	build := Stage{Name: "build", Kind: StageRelay}
	bad := map[string]*Config{
		"cannot be last":             lineWith([]Stage{build, {Name: "split", Kind: StageSplit, Agent: "a"}}),
		"split stages need an agent": lineWith([]Stage{{Name: "split", Kind: StageSplit}, build}),
		"panels are for agent":       lineWith([]Stage{{Name: "split", Kind: StageSplit, Panel: []string{"a", "a"}}, build}),
		"max_items is for split":     lineWith([]Stage{{Name: "spec", Kind: StageAgent, Agent: "a", MaxItems: 4}, build}),
		"at least 2":                 lineWith([]Stage{{Name: "split", Kind: StageSplit, Agent: "a", MaxItems: 1}, build}),
		"on_timeout is for human":    lineWith([]Stage{{Name: "spec", Kind: StageAgent, Agent: "a", TimeoutMinutes: 5, OnTimeout: "approve"}, build}),
		"needs timeout_minutes":      lineWith([]Stage{{Name: "ok", Kind: StageHuman, OnTimeout: "approve"}, build}),
		"not approve or reject":      lineWith([]Stage{{Name: "ok", Kind: StageHuman, TimeoutMinutes: 5, OnTimeout: "maybe"}, build}),
		"not both":                   lineWith([]Stage{build}, Schedule{Name: "s", Title: "T", EveryHours: 1, At: "03:00"}),
		"not both ":                  lineWith([]Stage{build}, Schedule{Name: "s", Title: "T"}),
		"a title is required":        lineWith([]Stage{build}, Schedule{Name: "s", EveryHours: 1}),
		"a name is required":         lineWith([]Stage{build}, Schedule{Title: "T", EveryHours: 1}),
		"duplicate schedule":         lineWith([]Stage{build}, Schedule{Name: "s", Title: "T", EveryHours: 1}, Schedule{Name: "s", Title: "U", EveryHours: 2}),
		"not a time like":            lineWith([]Stage{build}, Schedule{Name: "s", Title: "T", At: "3am"}),
		"not a time like ":           lineWith([]Stage{build}, Schedule{Name: "s", Title: "T", At: "25:00"}),
	}
	for want, c := range bad {
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), strings.TrimSpace(want)) {
			t.Errorf("want error containing %q, got %v", want, err)
		}
	}
	ok := lineWith([]Stage{
		{Name: "split", Kind: StageSplit, Agent: "a", MaxItems: 5, Skills: []string{"pstack:tdd"}},
		{Name: "approve", Kind: StageHuman, TimeoutMinutes: 120, OnTimeout: OnTimeoutApprove},
		build,
	}, Schedule{Name: "nightly", Title: "Update dependencies", At: "03:00"}, Schedule{Name: "weekly", Title: "Flaky tests", EveryHours: 168})
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if ok.Factory.Stages[0].SplitLimit() != 5 || (Stage{}).SplitLimit() != DefaultMaxItems {
		t.Error("split limit")
	}
	if md := ok.Factory.Mermaid(); !strings.Contains(md, `s_split[/"split (split)`) {
		t.Errorf("mermaid should draw the split as a trapezoid:\n%s", md)
	}
	if !strings.Contains(ok.Factory.DOT(), "shape=trapezium") {
		t.Error("dot should draw the split as a trapezium")
	}
	if lint := strings.Join(ok.Factory.Lint(), "\n"); strings.Contains(lint, "split") {
		t.Errorf("a split before a build is fine:\n%s", lint)
	}
	late := lineWith([]Stage{build, {Name: "split", Kind: StageSplit, Agent: "a", OnFail: "build"}, {Name: "ok", Kind: StageHuman}})
	if err := late.Validate(); err != nil {
		t.Fatal(err)
	}
	lint := strings.Join(late.Factory.Lint(), "\n")
	if !strings.Contains(lint, "split: no relay stage after the split") || !strings.Contains(lint, "split: a split station passes or splits and never fails") {
		t.Errorf("lint:\n%s", lint)
	}
}
