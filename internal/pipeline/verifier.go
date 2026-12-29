// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Verifier stage: judge the merged result and turn findings into the next round's tasks.

package pipeline

import (
	"context"
	"fmt"
	"strings"

	"github.com/chasehammett/relay/internal/gates"
	"github.com/chasehammett/relay/internal/redact"
)

func (p *Pipeline) verify(ctx context.Context, round int, goal string, plan Plan, outs []Outcome, gateReport, diff, evidence string, cat *catalog) (Verdict, error) {
	prompt := verifierPrompt(goal, plan, outs, gateReport, diffForReview(diff, 80000), p.teamLog(6000), evidence, cat.prompt(), evidenceMode(p.Cfg.VerifierEvidence))
	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		res, err := p.call(ctx, p.Verifier, "verifier", fmt.Sprintf("round%d", round), attempt, prompt, p.Repo.IntegDir)
		if err != nil {
			return Verdict{}, err
		}
		var w wireVerdict
		if err := decodeJSON(res.Output, &w); err == nil {
			return settle(w, cat, evidenceMode(p.Cfg.VerifierEvidence)), nil
		} else {
			lastErr = err
		}
		prompt += "\n\nYour previous reply was not valid JSON (" + lastErr.Error() + "). Reply with only the JSON."
	}
	return Verdict{}, fmt.Errorf("verifier output was not valid JSON: %w", lastErr)
}

// notLanded returns the tasks of a round that failed or were skipped.
func notLanded(outs []Outcome) []Outcome {
	var out []Outcome
	for _, o := range outs {
		if o.Status == StatusFailed || o.Status == StatusSkipped || o.Status == StatusOverwritten {
			out = append(out, o)
		}
	}
	return out
}

// fixTasks turns verifier issues (and gate failures it may not have itemised)
// into the next round's work. Fix tasks run sequentially: they usually touch
// the same code, so parallel merges would just conflict.
//
// At most maxFix tasks are created (0 means no cap); any further issues are
// appended to the last task's instructions rather than dropped.
func fixTasks(round int, v Verdict, gatesOK bool, gres []gates.Result, unlanded []Outcome, maxFix int) []Task {
	var out []Task
	prev := ""
	add := func(title, instr string) {
		if maxFix > 0 && len(out) >= maxFix {
			last := &out[len(out)-1]
			last.Instructions += "\n\nAlso: " + title + "\n" + instr
			return
		}
		id := fmt.Sprintf("r%d-fix%d", round, len(out)+1)
		t := Task{ID: id, Title: title, Instructions: instr,
			Acceptance: "The issue is resolved and all gates pass."}
		if prev != "" {
			t.DependsOn = []string{prev}
		}
		out = append(out, t)
		prev = id
	}
	for _, is := range v.Issues {
		add(is.Title, is.Instructions)
	}
	for _, o := range unlanded {
		instr := o.Task.Instructions + "\n\nAcceptance: " + o.Task.Acceptance
		if o.Error != "" {
			instr += "\n\nThe previous round could not land this task:\n" + o.Error
		}
		add("Retry: "+o.Task.Title, instr)
	}
	if !gatesOK && len(out) == 0 {
		add("Make the gates pass", "The merged result fails its checks:\n"+redact.String(gates.Report(gres)))
	}
	if len(out) == 0 { // verifier failed it without saying why
		add("Address verifier concerns", "The verifier rejected the change: "+v.Summary)
	}
	return out
}

// Issue is a problem the verifier found; it becomes a fix task next round.
type Issue struct {
	Title        string `json:"title"`
	Instructions string `json:"instructions"`
}

type Verdict struct {
	Pass    bool    `json:"pass"`
	Summary string  `json:"summary"`
	Issues  []Issue `json:"issues"`
	// Requirements are the verifier's judgements after relay checked their
	// evidence. Evidence says how the verdict stands: "grounded" (every
	// judgement held up), "ungrounded" (relay changed at least one to
	// unverified), or "none" (the verifier judged no requirement, so its
	// verdict rests on its word and the gates). CheckedAt is the
	// integration commit the citations refer to.
	Requirements []RequirementFinding `json:"requirements,omitempty"`
	Evidence     string               `json:"evidence,omitempty"`
	CheckedAt    string               `json:"checked_at,omitempty"`
}

// Evidence states of a verdict.
const (
	VerdictGrounded   = "grounded"
	VerdictUngrounded = "ungrounded"
	VerdictNoEvidence = "none"
)

// Unverified lists the requirements relay could not confirm either way.
func (v Verdict) Unverified() []RequirementFinding {
	var out []RequirementFinding
	for _, f := range v.Requirements {
		if f.Status == Unverified {
			out = append(out, f)
		}
	}
	return out
}

// wireVerdict is the verdict as the verifier writes it.
type wireVerdict struct {
	Pass         bool          `json:"pass"`
	Summary      string        `json:"summary"`
	Issues       []Issue       `json:"issues"`
	Requirements []wireFinding `json:"requirements"`
}

// settle checks the verifier's evidence and decides the verdict. A pass
// needs every requirement satisfied with evidence that checks out; a
// requirement relay cannot confirm becomes a fix task asking for proof.
func settle(w wireVerdict, cat *catalog, mode string) Verdict {
	v := Verdict{Pass: w.Pass, Summary: w.Summary, Issues: w.Issues, CheckedAt: cat.commit}
	if len(w.Requirements) == 0 && len(cat.goalIDs) == 0 {
		v.Evidence = VerdictNoEvidence
		if v.Pass && mode == EvidenceStrict {
			v.Pass = false
			v.Issues = append(v.Issues, Issue{Title: "Show the change meets the goal",
				Instructions: "The verifier passed the change without judging any requirement against evidence. Make each part of the goal checked by a test the gates run."})
		}
		if v.Pass {
			v.Issues = nil
		}
		return v
	}
	reqs, grounded := cat.ground(w.Requirements, mode)
	v.Requirements = reqs
	v.Evidence = VerdictGrounded
	if !grounded {
		v.Evidence = VerdictUngrounded
	}
	all := true
	for _, f := range reqs {
		if f.Status != Satisfied {
			all = false
		}
	}
	v.Pass = v.Pass && all
	if v.Pass {
		v.Issues = nil
		return v
	}
	v.Issues = append(v.Issues, findingIssues(reqs, len(v.Issues) > 0)...)
	return v
}

// findingIssues turns unmet requirements into fix tasks. When the verifier
// wrote its own issues, only the judgements relay changed get one.
func findingIssues(reqs []RequirementFinding, modelIssues bool) []Issue {
	var out []Issue
	for _, f := range reqs {
		switch {
		case f.Status == Satisfied:
		case modelIssues && f.Claimed == "":
		case f.Status == Violated:
			out = append(out, Issue{Title: f.ID + " is not met: " + clipText(f.Text, 80),
				Instructions: fmt.Sprintf("The verifier found %s violated. Evidence: %s", f.ID, citeLine(f.Evidence))})
		default:
			out = append(out, Issue{Title: "Show that " + f.ID + " is met",
				Instructions: fmt.Sprintf("Relay could not confirm %s (%s): %s. Do not argue that it is met: make it checkable, with a test the gates run or the expected proof artifact.", f.ID, clipText(f.Text, 120), f.Missing)})
		}
	}
	return out
}

func citeLine(ev []Evidence) string {
	var parts []string
	for _, e := range ev {
		if e.Valid {
			parts = append(parts, e.Ref+" ("+e.Note+")")
		}
	}
	if len(parts) == 0 {
		return "none that checks out"
	}
	return strings.Join(parts, "; ")
}

func clipText(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
