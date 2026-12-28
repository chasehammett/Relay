// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

// Schedules and human-gate timeouts: the two ways the line moves without
// anyone touching it. A schedule adds recurring work (Gas City's orders,
// OpenHands' scheduled workflows); a human stage with on_timeout decides for
// a person who has not answered (Attractor's interviewer default), so an
// unattended line does not stall at a gate overnight.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/chasehammett/relay/internal/config"
)

func (s *Store) schedulesPath() string { return filepath.Join(s.Dir, "schedules.json") }

// ScheduleRuns returns when each schedule last took its turn.
func (s *Store) ScheduleRuns() map[string]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadRunsLocked()
	out := make(map[string]time.Time, len(s.ran))
	for k, v := range s.ran {
		out[k] = v
	}
	return out
}

// markScheduled records a schedule's turn, on disk so a restart keeps the
// timetable.
func (s *Store) markScheduled(name string, t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadRunsLocked()
	s.ran[name] = t
	b, err := json.MarshalIndent(s.ran, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.schedulesPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.schedulesPath())
}

func (s *Store) loadRunsLocked() {
	if s.ran != nil {
		return
	}
	s.ran = map[string]time.Time{}
	if b, err := os.ReadFile(s.schedulesPath()); err == nil {
		_ = json.Unmarshal(b, &s.ran)
	}
}

// NextDue is when a schedule next adds an item, after its last turn.
func NextDue(sc config.Schedule, last time.Time) time.Time {
	if sc.EveryHours > 0 {
		return last.Add(time.Duration(sc.EveryHours * float64(time.Hour)))
	}
	mins, err := config.ParseClock(sc.At)
	if err != nil {
		return time.Time{}
	}
	y, m, d := last.Date()
	due := time.Date(y, m, d, mins/60, mins%60, 0, 0, last.Location())
	if !due.After(last) {
		due = due.AddDate(0, 0, 1)
	}
	return due
}

// ScheduleStatus is a schedule and when it next runs, for the panel.
type ScheduleStatus struct {
	config.Schedule
	Last time.Time `json:"last,omitempty"`
	Next time.Time `json:"next,omitempty"`
}

// Schedules lists the blueprint's schedules with their timetable.
func (f *Foreman) Schedules() []ScheduleStatus {
	runs := f.Store.ScheduleRuns()
	var out []ScheduleStatus
	for _, sc := range f.config().Factory.Schedules {
		st := ScheduleStatus{Schedule: sc, Last: runs[sc.Name]}
		if !st.Last.IsZero() {
			st.Next = NextDue(sc, st.Last)
		}
		out = append(out, st)
	}
	return out
}

// runSchedules adds the items whose time has come. A schedule seen for the
// first time starts its clock now rather than firing at once, and one
// whose last item is still on the line skips its turn instead of piling up.
// After downtime a schedule fires once, not once per missed turn.
func (f *Foreman) runSchedules(now time.Time) {
	bp := f.config().Factory
	if len(bp.Schedules) == 0 {
		return
	}
	if stopped, _ := f.Line(); stopped {
		return
	}
	runs := f.Store.ScheduleRuns()
	for _, sc := range bp.Schedules {
		last, seen := runs[sc.Name]
		if !seen {
			f.mark(sc.Name, now)
			continue
		}
		if now.Before(NextDue(sc, last)) {
			continue
		}
		if prev := f.openFrom(sc.Name); prev != "" {
			f.logf("schedule %s: skipped, %s is still on the line", sc.Name, prev)
			f.Store.Emit(Event{Kind: "schedule", Status: "skipped", Detail: sc.Name + ": " + prev + " is still on the line"})
			f.mark(sc.Name, now)
			continue
		}
		it, err := f.Add(sc.Title, sc.Description)
		if err != nil {
			f.logf("schedule %s: %v", sc.Name, err)
			continue
		}
		if it, err = f.Store.Update(it.ID, func(x *Item) error { x.Schedule = sc.Name; return nil }); err == nil {
			f.vaultItem(it)
		}
		f.Store.Emit(Event{Item: it.ID, Kind: "schedule", Status: "added", Detail: sc.Name})
		f.logf("schedule %s: added %s", sc.Name, it.ID)
		f.mark(sc.Name, now)
	}
}

func (f *Foreman) mark(name string, t time.Time) {
	if err := f.Store.markScheduled(name, t); err != nil {
		f.logf("schedule %s: %v", name, err)
	}
}

// openFrom returns an item a schedule added that is still on the line.
func (f *Foreman) openFrom(schedule string) string {
	for _, it := range f.Store.List() {
		if it.Schedule == schedule && it.Active() {
			return it.ID
		}
	}
	return ""
}

// timedHuman returns a human stage's default decision and its deadline for
// an item waiting there, or ok false when it waits for a person however long.
func timedHuman(it *Item, bp *config.Factory) (approve bool, deadline time.Time, ok bool) {
	if it.Status != Waiting {
		return false, time.Time{}, false
	}
	i := bp.Index(it.Stage)
	if i < 0 {
		return false, time.Time{}, false
	}
	st := bp.Stages[i]
	n := len(it.History) - 1
	if st.Kind != config.StageHuman || st.OnTimeout == "" || st.TimeoutMinutes <= 0 || n < 0 || it.History[n].Stage != st.Name {
		return false, time.Time{}, false
	}
	return st.OnTimeout == config.OnTimeoutApprove, it.History[n].Started.Add(time.Duration(st.TimeoutMinutes) * time.Minute), true
}

// expireHumans decides for items whose human stage timed out.
func (f *Foreman) expireHumans(now time.Time) {
	bp := f.config().Factory
	for _, it := range f.Store.List() {
		approve, deadline, ok := timedHuman(it, bp)
		if !ok || now.Before(deadline) {
			continue
		}
		verb := "rejects"
		if approve {
			verb = "approves"
		}
		note := fmt.Sprintf("no decision within %s; the %s station %s by default", deadline.Sub(it.History[len(it.History)-1].Started).Round(time.Minute), it.Stage, verb)
		if _, err := f.Decide(it.ID, approve, note); err == nil {
			f.Store.Log(it.ID, Activity{Stage: it.Stage, Source: "foreman", Text: note})
			f.logf("%s: %s", it.ID, note)
		}
	}
}

// idleState reports whether anything is still moving, and, when the only
// things left are human stations that will decide by themselves, says which
// and when, so relay factory run -until-idle does not wait in silence.
func (f *Foreman) idleState() (busy bool, timedOnly string) {
	bp := f.config().Factory
	var next time.Time
	timed := 0
	for _, it := range f.Store.List() {
		if it.Status == Queued || it.Status == Running {
			return true, ""
		}
		// A human stage that decides on its own after a timeout is still
		// work in progress; one that waits for a person is not.
		if _, deadline, ok := timedHuman(it, bp); ok {
			timed++
			if next.IsZero() || deadline.Before(next) {
				next = deadline
			}
		}
	}
	if timed == 0 {
		return false, ""
	}
	return true, fmt.Sprintf("waiting for %d item(s) at timed approvals; the next decides by itself at %s (approve with relay factory approve <id>, or press Ctrl-C)",
		timed, next.Format("15:04"))
}
