// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

// Decisions people make about items: approving or rejecting at a human
// station, cancelling, and retrying a failed item.

import (
	"fmt"
	"time"

	"github.com/chasehammett/relay/internal/config"
)

// enterHuman parks an item at a human stage.
func (f *Foreman) enterHuman(id string, st config.Stage) {
	it, err := f.Store.Update(id, func(x *Item) error {
		if x.Status != Queued {
			return errSkip
		}
		x.Status = Waiting
		x.Visits[st.Name]++
		x.History = append(x.History, Step{Stage: st.Name, Visit: x.Visits[st.Name], Started: time.Now()})
		return nil
	})
	if err == nil {
		f.vaultItem(it)
	}
}

// Decide approves or rejects an item waiting at a human stage. A rejection
// note becomes the rework feedback.
func (f *Foreman) Decide(id string, approve bool, note string) (*Item, error) {
	bp := f.config().Factory
	var final string
	var lesson *Lesson
	f.flow.Lock()
	defer f.flow.Unlock()
	it, err := f.Store.Update(id, func(x *Item) error {
		if x.Status != Waiting {
			return fmt.Errorf("item %s is not waiting for a decision (it is %s)", id, x.Status)
		}
		i := bp.Index(x.Stage)
		if i < 0 {
			return fmt.Errorf("stage %q is no longer in the blueprint", x.Stage)
		}
		st := bp.Stages[i]
		if err := f.authorizeDecision(x, bp, i, approve); err != nil {
			return err
		}
		result := "approved"
		if !approve {
			result = "rejected"
			if note == "" {
				note = "rejected by the operator"
			}
		}
		if n := len(x.History) - 1; n >= 0 && x.History[n].Ended.IsZero() {
			x.History[n].Ended, x.History[n].Result, x.History[n].Summary = time.Now(), result, note
		}
		final = advance(x, bp, st, result, note)
		if !approve && x.Status == Queued && st.OnFail != "" && x.Stage == st.OnFail {
			lesson = &Lesson{Time: time.Now(), From: st.Name, To: st.OnFail, Item: x.ID, Points: lessonPoints(note)}
		}
		return nil
	})
	if err == nil {
		if lesson != nil && bp.Lessons {
			f.Store.AddLesson(*lesson)
		}
		f.vaultItem(it)
		f.count(final)
		f.Wake()
	}
	return it, err
}

// Cancel stops an item wherever it is.
func (f *Foreman) Cancel(id string) (*Item, error) {
	it, err := f.Store.Update(id, func(x *Item) error {
		if !x.Active() {
			return fmt.Errorf("item %s already ended (%s)", id, x.Status)
		}
		x.Status, x.Reason = Canceled, "canceled by the operator"
		if n := len(x.History) - 1; n >= 0 && x.History[n].Ended.IsZero() {
			x.History[n].Ended, x.History[n].Result = time.Now(), "canceled"
		}
		return nil
	})
	if err == nil {
		f.mu.Lock()
		if c, ok := f.cancel[id]; ok {
			c()
		}
		f.mu.Unlock()
	}
	if err == nil {
		f.vaultItem(it)
	}
	return it, err
}

// Retry puts a failed or canceled item back in the queue at the stage where
// it stopped, with fresh rework and error budgets for that stage.
func (f *Foreman) Retry(id string) (*Item, error) {
	it, err := f.Store.Update(id, func(x *Item) error {
		if x.Active() || x.Status == Done {
			return fmt.Errorf("item %s is %s; only failed or canceled items can be retried", id, x.Status)
		}
		for i := range x.History {
			if x.History[i].Stage == x.Stage && x.History[i].Result != "pass" && x.History[i].Result != "approved" {
				x.History[i].Result += "-retried"
			}
		}
		x.Status, x.Reason = Queued, ""
		return nil
	})
	if err == nil {
		f.Wake()
	}
	if err == nil {
		f.vaultItem(it)
	}
	return it, err
}
