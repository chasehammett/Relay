// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"fmt"
	"strings"
)

// Agreement labels for relay's own verdict against the hidden tests.
const (
	AgreeAccept      = "agree: accepted"
	AgreeReject      = "agree: rejected"
	FalseAcceptLabel = "false accept"
	FalseRejectLabel = "false reject"
)

// Agreement sets relay's own verdict on an attempt against the independent
// hidden-test outcome and explains any disagreement in terms a reviewer can
// check: which hidden tests failed and which requirements they belong to, or
// what withheld the pass and whether that rejection stood on evidence. c may
// be nil. Solvers without a verdict of their own (solo, oracles) get "".
func Agreement(r Record, c *Case) (label, why string) {
	o := r.Orchestration
	if o == nil {
		return "", ""
	}
	failed := append(append([]string(nil), r.FailedF2P...), r.FailedP2P...)
	reqs := ""
	if c != nil {
		if ids := requirementOf(c, failed); ids != "" {
			reqs = " (requirement " + ids + ")"
		}
	}
	switch {
	case o.SelfPass && r.Resolved:
		return AgreeAccept, "relay passed it and every hidden test passes"
	case !o.SelfPass && !r.Resolved:
		return AgreeReject, fmt.Sprintf("relay withheld the pass and the hidden tests agree: %s", outcomeLine(r, failed, reqs))
	case o.SelfPass:
		return FalseAcceptLabel, fmt.Sprintf("relay passed it, but %s. Its gates and verifier did not check this%s",
			outcomeLine(r, failed, reqs), evidenceNote(o))
	}
	return FalseRejectLabel, falseRejectWhy(o)
}

// falseRejectWhy explains what withheld the pass on work the hidden tests
// accept, and whether a verifier rejection stood on checked evidence.
func falseRejectWhy(o *Orchestration) string {
	const green = "the hidden tests pass and so did the gates; "
	switch {
	case !o.GatesPass:
		return "the hidden tests pass but relay's gates failed: the gates are stricter than the task, or broken"
	case o.VerdictPass || o.VerifierSkipped:
		return "the hidden tests pass; relay withheld the pass for another reason (missing proof, a task that did not land)"
	}
	var un []string
	for _, f := range o.VerifierRequirements {
		if f.Status == "unverified" {
			un = append(un, f.ID+": "+firstOf(f.Why, f.Missing))
		}
	}
	switch {
	case len(un) > 0:
		return green + "the verifier's rejection did not stand on checked evidence (" + strings.Join(un, "; ") + ")"
	case o.VerifierEvidence == "none" || o.VerifierEvidence == "":
		return green + "the verifier rejected it without judging any requirement against evidence: " + o.VerifierSummary
	}
	return green + "the verifier cited evidence of a violation the hidden tests do not check, worth a reviewer's look: " + o.VerifierSummary
}

func outcomeLine(r Record, failed []string, reqs string) string {
	if len(failed) == 0 {
		return "the hidden tests did not pass (" + r.Status + ")"
	}
	if len(failed) > 4 {
		failed = append(failed[:4], fmt.Sprintf("%d more", len(failed)-4))
	}
	return "hidden tests " + strings.Join(failed, ", ") + " fail" + reqs
}

func evidenceNote(o *Orchestration) string {
	switch o.VerifierEvidence {
	case "grounded":
		return "; the verifier's evidence checked out, so the requirements it judged did not cover what the hidden tests check"
	case "none", "":
		return "; the verifier judged no requirement against evidence"
	}
	return ""
}
