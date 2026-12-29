// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package view

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/eval"
	"github.com/chasehammett/relay/internal/pipeline"
)

func TestCasesPage(t *testing.T) {
	const r2test = "example.com/cache::TestReloadErrorIsReturned"
	in := eval.Instance{InstanceID: "cache-ttl", BaseCommit: "0123456789abcdef", Patch: "diff --git a/cache.go b/cache.go\n+gold line\n",
		TestPatch:        "diff --git a/cache_ttl_test.go b/cache_ttl_test.go\n+hidden line\n",
		ProblemStatement: "Expire values <script>alert(1)</script>", FailToPass: []string{r2test}}
	c := &eval.Case{Contract: eval.CaseContract, InstanceID: "cache-ttl",
		Requirements: []eval.Requirement{{ID: "R2", Text: "a failed reload returns its error", Tests: []string{r2test}}},
		KnownBad:     []eval.CasePatch{{Name: "stale-fallback", Violates: "R2", Patch: "diff --git a/cache.go b/cache.go\n+stale\n"}},
		Qualification: &eval.Qualification{Verdict: eval.Rejected, Digest: "sha256:aaaabbbbccccdddd", At: time.Unix(1_800_000_000, 0),
			Reasons: []eval.Finding{{Code: eval.CodeWeakTests, Detail: "known-bad fix \"stale-fallback\" passes every hidden test", Requirement: "R2"}},
			Runs: []eval.PatchRun{{Kind: eval.KindGold, Name: "gold", Grades: []eval.GradeResult{{Resolved: true, Status: eval.Resolved}}},
				{Kind: eval.KindKnownBad, Name: "stale-fallback", Grades: []eval.GradeResult{{Resolved: true, Status: eval.Resolved}}}}},
		History: []eval.Qualification{{Verdict: eval.Qualified, Digest: "sha256:0000111122223333"}},
	}
	c.Reviews = []eval.Review{{At: time.Unix(1_800_000_100, 0), Reviewer: "chase", Verdict: eval.Rejected, Note: "R2 has no real test", Confidence: "high", Link: "https://example.com/rec", Reviewed: c.Qualification.Digest}}
	recs := []eval.Record{
		{InstanceID: "cache-ttl", Solver: "relay", Seed: 1, GradeResult: eval.GradeResult{Status: eval.F2PFailed, FailedF2P: []string{r2test}},
			Orchestration: &eval.Orchestration{SelfPass: true, GatesPass: true, VerdictPass: true, VerifierEvidence: pipeline.VerdictGrounded,
				VerifierRequirements: []pipeline.RequirementFinding{{ID: "R1", Status: pipeline.Satisfied, Evidence: []pipeline.Evidence{{Ref: "file:cache.go:22", Valid: true}}}}}},
		{InstanceID: "cache-ttl", Solver: "solo-a", Seed: 1, GradeResult: eval.GradeResult{Resolved: true, Status: eval.Resolved}},
	}
	other := eval.Instance{InstanceID: "unqualified-task"}
	p := BuildCases([]eval.Instance{in, other}, map[string]*eval.Case{"cache-ttl": c}, recs, "cases", time.Unix(1_800_000_200, 0))
	if p.Cases[0].Disagree != 1 || p.Counts["not qualified"] != 1 {
		t.Fatalf("disagreements %d, counts %v", p.Cases[0].Disagree, p.Counts)
	}
	var b bytes.Buffer
	if err := RenderCases(&b, p); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{
		"For evaluators only",
		"stale-fallback passed",         // the escaped known-bad, on its requirement
		"weak_tests",                    // why it was rejected
		"<strong>false accept</strong>", // relay passed, hidden tests fail
		"TestReloadErrorIsReturned fail (requirement R2)",
		"hidden line", "gold line", // gold and test diffs for the evaluator
		"R2 has no real test", // the review, with who
		"1 earlier qualification(s), kept unchanged",
		"relay review -cases cases -case cache-ttl",
		"unqualified-task",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(html, "<script>alert(1)</script>") {
		t.Error("task text is not escaped")
	}
}
