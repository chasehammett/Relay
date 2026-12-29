// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/pipeline"
)

func qualified(id, verdict string) *Case {
	c := &Case{Contract: CaseContract, InstanceID: id}
	q := Qualification{Verdict: verdict}
	if verdict != Qualified {
		q.Reasons = []Finding{{Code: CodeWeakTests, Detail: "known-bad fix \"stale\" passes"}}
	}
	q.Digest = qualDigest(&q)
	c.record(q)
	return c
}

// A broken case never counts against a solver: its attempts leave every
// number, and the report says which cases were left out and why.
func TestReportScoresOnlyQualifiedCases(t *testing.T) {
	recs := []Record{
		{InstanceID: "good", Solver: "solo-a", Seed: 1, GradeResult: GradeResult{Resolved: true, Status: Resolved}},
		{InstanceID: "weak", Solver: "solo-a", Seed: 1, GradeResult: GradeResult{Status: F2PFailed}},
		{InstanceID: "unq", Solver: "solo-a", Seed: 1, GradeResult: GradeResult{Status: F2PFailed}},
	}
	rev := qualified("rev", Qualified)
	if err := rev.AddReview("chase", Rejected, "R2 is ambiguous", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	recs = append(recs, Record{InstanceID: "rev", Solver: "solo-a", Seed: 1, GradeResult: GradeResult{Status: F2PFailed}})
	rep := ReportCases(recs, map[string]*Case{"good": qualified("good", Qualified), "weak": qualified("weak", Rejected), "rev": rev})
	for _, want := range []string{
		"1 of 4 cases are qualified and scored",
		"| weak | rejected | weak_tests:",
		"| unq | not qualified |",
		"| rev | rejected | reviewer overrode qualified: chase, R2 is ambiguous |",
		"| solo-a | 1/1 | 100.0%",
	} {
		if !strings.Contains(rep, want) {
			t.Errorf("report lacks %q:\n%s", want, rep)
		}
	}
}

// An attempt the harness could not grade is not a solver failure.
func TestHarnessErrorsLeaveTheRate(t *testing.T) {
	recs := []Record{
		{InstanceID: "a", Solver: "solo-x", Seed: 1, GradeResult: GradeResult{Resolved: true, Status: Resolved}},
		{InstanceID: "b", Solver: "solo-x", Seed: 1, GradeResult: GradeResult{Status: HarnessError, Error: "disk full"}},
		{InstanceID: "b", Solver: "solo-y", Seed: 1, GradeResult: GradeResult{Resolved: true, Status: Resolved}},
	}
	for _, s := range Summarize(recs) {
		if s.Solver == "solo-x" && (s.Graded != 1 || s.Infra != 1 || s.Rate != 1) {
			t.Errorf("solo-x: graded %d infra %d rate %v", s.Graded, s.Infra, s.Rate)
		}
	}
	if pw := Compare(recs, "solo-x", "solo-y"); pw.Pairs != 0 {
		t.Errorf("an ungraded attempt was paired: %+v", pw)
	}
	if !strings.Contains(Report(recs, 2), "1 ungraded (harness), not counted") {
		t.Error("report does not say an attempt was left out")
	}
}

func TestAgreementExplainsDisagreement(t *testing.T) {
	c := &Case{Requirements: []Requirement{{ID: "R2", Tests: []string{"p::TestErr"}}}}
	unsupported := Record{GradeResult: GradeResult{Resolved: true, Status: Resolved},
		Orchestration: &Orchestration{GatesPass: true, VerifierEvidence: "ungrounded",
			VerifierRequirements: []pipeline.RequirementFinding{{ID: "R1", Status: "unverified", Why: "rejected without citing any evidence"}}}}
	for _, tc := range []struct {
		r           Record
		label, want string
	}{
		{unsupported, FalseRejectLabel, "did not stand on checked evidence (R1: rejected without citing any evidence)"},
		{Record{GradeResult: GradeResult{Status: F2PFailed, FailedF2P: []string{"p::TestErr"}}, Orchestration: &Orchestration{SelfPass: true, GatesPass: true, VerdictPass: true}},
			FalseAcceptLabel, "hidden tests p::TestErr fail (requirement R2)"},
		{Record{GradeResult: GradeResult{Resolved: true, Status: Resolved}, Orchestration: &Orchestration{}}, FalseRejectLabel, "relay's gates failed"},
		{Record{GradeResult: GradeResult{Resolved: true, Status: Resolved}, Orchestration: &Orchestration{SelfPass: true}}, AgreeAccept, "every hidden test passes"},
		{Record{GradeResult: GradeResult{Resolved: true}}, "", ""},
	} {
		label, why := Agreement(tc.r, c)
		if label != tc.label || !strings.Contains(why, tc.want) {
			t.Errorf("got %q %q, want %q containing %q", label, why, tc.label, tc.want)
		}
	}
}
