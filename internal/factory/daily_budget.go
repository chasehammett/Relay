// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"fmt"

	"time"

	"github.com/chasehammett/relay/internal/config"
)

// The line's daily spending cap (factory.budget_usd_per_day). A run has
// budget_usd; an unattended line runs many, so it needs a cap of its own.

// SpentOn is what the line spent on the local calendar day of day: the cost
// of every station visit that ended that day.
func (f *Foreman) SpentOn(day time.Time) float64 {
	y, m, d := day.Date()
	var total float64
	for _, it := range f.Store.List() {
		for _, s := range it.History {
			if s.Ended.IsZero() {
				continue
			}
			if ey, em, ed := s.Ended.In(day.Location()).Date(); ey == y && em == m && ed == d {
				total += s.CostUSD
			}
		}
	}
	return total
}

// Held says why the line starts nothing new right now, or "" when it may:
// today's spend has reached the daily cap.
func (f *Foreman) Held() string {
	bp := f.config().Factory
	if bp == nil || bp.BudgetUSDPerDay <= 0 {
		return ""
	}
	if spent := f.SpentOn(f.now()); spent >= bp.BudgetUSDPerDay {
		return fmt.Sprintf("today's budget of $%.2f is spent ($%.2f); new work starts after midnight, or raise factory.budget_usd_per_day",
			bp.BudgetUSDPerDay, spent)
	}
	return ""
}

// leftToday is what a build may spend before the daily cap, and whether a
// cap is set.
func (f *Foreman) leftToday() (float64, bool) {
	bp := f.config().Factory
	if bp == nil || bp.BudgetUSDPerDay <= 0 {
		return 0, false
	}
	left := bp.BudgetUSDPerDay - f.SpentOn(f.now())
	if left < 0 {
		left = 0
	}
	return left, true
}

func (f *Foreman) now() time.Time {
	if f.Clock != nil {
		return f.Clock()
	}
	return time.Now()
}

// withinToday is cfg with budget_usd lowered to what is left of today's
// cap, when that is less: a build may not spend past the line's day.
func (f *Foreman) withinToday(cfg *config.Config) *config.Config {
	left, capped := f.leftToday()
	if !capped || (cfg.BudgetUSD != 0 && left >= cfg.BudgetUSD) {
		return cfg
	}
	c := *cfg
	c.BudgetUSD = max(left, 0.0001) // 0 would mean no budget at all
	return &c
}

// holdForBudget reports whether the scheduler must start nothing, logging
// the reason once when the hold begins. Called under flow.
func (f *Foreman) holdForBudget() bool {
	why := f.Held()
	if why != "" && f.held != why {
		f.logf("line held: %s", why)
	}
	f.held = why
	return why != ""
}
