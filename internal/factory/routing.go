// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

// Routing: what a finished station visit does to its item. It records the
// visit, then passes the item on, sends it back for rework, or retries the
// station, by the station's on_fail and the blueprint's rework limits.

import (
	"fmt"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/clip"
	"github.com/chasehammett/relay/internal/config"
)

// finish records a stage visit's outcome and moves the item on.
func (f *Foreman) finish(id string, st config.Stage, visit int, o outcome) {
	var art string
	if o.artifact != "" {
		it, err := f.Store.Get(id)
		if err == nil {
			name := fmt.Sprintf("%s-%d.md", st.Name, it.Visits[st.Name])
			art, _ = f.Store.WriteArtifact(id, name, o.artifact)
		}
	}
	bp := f.config().Factory
	var final string
	var lesson *Lesson
	f.flow.Lock()
	children := f.splitOff(id, st, &o)
	it, err := f.Store.Update(id, func(x *Item) error {
		// Canceled, or canceled and queued again: this visit no longer counts.
		if x.Status != Running || x.Stage != st.Name || x.Visits[st.Name] != visit {
			return errSkip
		}
		f.checkFinishProof(x, bp, st, &o)
		record(x, st, o, art, f.now())
		x.Children = append(x.Children, children...)
		final = advance(x, bp, st, o.result, o.summary)
		if (o.result == "fail" || o.result == "rejected") && x.Status == Queued && x.Stage == st.OnFail {
			lesson = &Lesson{Time: time.Now(), From: st.Name, To: st.OnFail, Item: x.ID, Points: lessonPoints(o.summary)}
		}
		return nil
	})
	if err == nil {
		// The lesson lands before the scheduler can start the station it
		// is for, so the very next visit reads it.
		if lesson != nil && bp.Lessons {
			f.Store.AddLesson(*lesson)
		}
		f.count(final)
	} else {
		f.dropChildren(children, "the item they were split from was stopped")
	}
	f.flow.Unlock()
	if err != nil {
		return
	}
	f.gardenAfter(lesson)
	f.vaultItem(it)
	f.logf("%s: %s %s -> %s %s", id, st.Name, o.result, it.Stage, it.Status)
}

// record closes the open visit with its outcome and adds its cost, run and
// branch to the item.
func record(x *Item, st config.Stage, o outcome, art string, now time.Time) {
	n := len(x.History) - 1
	if n >= 0 && x.History[n].Stage == st.Name && x.History[n].Ended.IsZero() {
		h := &x.History[n]
		h.Ended, h.Result, h.Summary, h.Artifact = now, o.result, clip.Marked(o.summary, 4000), art
		h.RunID, h.CostUSD, h.Tokens = o.runID, o.cost, o.tokens
		h.Receipt = o.receipt
		if o.agent != "" {
			h.Agent = o.agent
		}
	}
	x.CostUSD += o.cost
	if o.runID != "" {
		x.RunIDs = append(x.RunIDs, o.runID)
	}
	if o.branch != "" {
		x.Branch = o.branch
	}
	if o.proof != nil {
		x.Proof = append(x.Proof, *o.proof)
	}
}

// advance applies a stage result to an item and returns the item's new
// status if it reached the end (done or failed), else "".
func advance(x *Item, bp *config.Factory, st config.Stage, result, summary string) string {
	switch result {
	case "pass", "approved":
		return passOn(x, bp, st)
	case split: // the stories go on; this item's own work ends here
		x.Status, x.Feedback = Done, ""
		return Done
	case "fail", "rejected":
		return sendBack(x, st, summary)
	case interrupted:
		x.Status = Queued
		return ""
	}
	return retryStation(x, st, summary)
}

func passOn(x *Item, bp *config.Factory, st config.Stage) string {
	x.Feedback = ""
	i := bp.Index(st.Name)
	if i < 0 || i == len(bp.Stages)-1 {
		x.Status = Done
		return Done
	}
	x.Stage, x.Status = bp.Stages[i+1].Name, Queued
	return ""
}

// sendBack reworks the item at OnFail while the limit allows, else fails it.
func sendBack(x *Item, st config.Stage, summary string) string {
	fails := x.count(st.Name, isFail)
	if st.OnFail != "" && fails <= st.Rework() {
		x.Stage, x.Status = st.OnFail, Queued
		x.Feedback = fmt.Sprintf("From %s (failure %d of %d allowed):\n\n%s", st.Name, fails, st.Rework(), summary)
		return ""
	}
	x.Status = Failed
	if st.OnFail != "" {
		x.Reason = fmt.Sprintf("%s failed %d times; the rework limit is %d", st.Name, fails, st.Rework())
	} else {
		x.Reason = fmt.Sprintf("%s failed: %s", st.Name, firstLine(summary))
	}
	return Failed
}

// retryStation handles an error: the station broke, not the work. It is
// retried twice before the item fails.
func retryStation(x *Item, st config.Stage, summary string) string {
	errs := x.count(st.Name, func(r string) bool { return r == "error" })
	if errs <= 2 {
		x.Status = Queued
		x.NotBefore = time.Now().Add(retryDelay * time.Duration(1<<(errs-1)))
		return ""
	}
	x.Status = Failed
	x.Reason = fmt.Sprintf("%s errored %d times: %s", st.Name, errs, firstLine(summary))
	return Failed
}

// count is how many of a stage's visits had a matching result. Results a
// Retry marked do not match: a retried stage starts with fresh budgets.
func (it *Item) count(stage string, match func(string) bool) int {
	n := 0
	for _, h := range it.History {
		if h.Stage == stage && !strings.HasSuffix(h.Result, "-retried") && match(h.Result) {
			n++
		}
	}
	return n
}

// count tracks failures in a row and pulls the andon cord at the limit.
func (f *Foreman) count(final string) {
	switch final {
	case Done:
		f.mu.Lock()
		f.streak = 0
		f.mu.Unlock()
	case Failed:
		f.mu.Lock()
		f.streak++
		n, limit := f.streak, f.cfg.Factory.Andon()
		f.mu.Unlock()
		if limit > 0 && n >= limit {
			f.Stop(fmt.Sprintf("%d items failed in a row; check the failing stage, then start the line", n))
		}
	}
}

func (f *Foreman) fail(id, reason string) {
	_, err := f.Store.Update(id, func(x *Item) error { x.Status, x.Reason = Failed, reason; return nil })
	if err == nil {
		f.count(Failed)
	}
}
