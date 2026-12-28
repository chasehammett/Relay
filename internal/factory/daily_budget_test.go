// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/config"
)

// The daily cap holds the whole line: once today's spend reaches it, nothing
// new starts, -until-idle says why, and the next day the line moves again.
func TestDailyBudgetHoldsTheLine(t *testing.T) {
	small := answers("# Brief\nok")
	bp := config.Factory{BudgetUSDPerDay: 0.01, Stages: []config.Stage{
		{Name: "office-hours", Kind: config.StageAgent, Agent: "small"},
		{Name: "ship", Kind: config.StageHuman},
	}}
	r := newRig(t, bp, map[string]*scripted{"small": small})
	day := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	r.f.Clock = func() time.Time { return day }
	for _, title := range []string{"first", "second", "third"} {
		if _, err := r.f.Add(title, ""); err != nil {
			t.Fatal(err)
		}
	}
	err := r.idle(t)
	if err == nil || !strings.Contains(err.Error(), "today's budget of $0.01 is spent") {
		t.Fatalf("want the line held by the budget, got %v", err)
	}
	queued := 0
	for _, it := range r.f.Store.List() {
		if it.Status == Queued {
			queued++
		}
	}
	// Each visit costs $0.01: visits already started finish, then nothing new starts.
	if spent := r.f.SpentOn(day); spent < 0.01 || queued == 0 {
		t.Fatalf("spent %v with %d items still queued; the cap holds once reached, and holds the rest", spent, queued)
	}
	if r.f.Held() == "" {
		t.Fatal("the line should report the hold")
	}
	day = day.Add(24 * time.Hour)
	if r.f.Held() != "" {
		t.Fatal("a new day lifts the hold")
	}
}
