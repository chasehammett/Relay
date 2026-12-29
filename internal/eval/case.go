// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Case records: the reviewable, versioned description of one benchmark task
// and the evidence that it is fit to score agents with.
//
// A task from relay mine says what a solver must do and how it is graded.
// It does not say whether that grading is any good. A valid gold patch and
// passing tests are not the truth: a different correct fix must be accepted,
// and tests that are too weak accept a wrong one. The case record holds what
// a reviewer needs to judge that:
//
//   - numbered requirements, each linked to the hidden tests that check it
//   - fixes known to be wrong (known_bad), which the tests must reject
//   - other correct fixes (accepted_alternatives), which the tests must accept
//   - the qualification: every patch relay graded, and the verdict
//   - reviews: what people concluded, appended, never rewritten
//
// Case files hold the gold patch and the hidden tests' expectations, so they
// live beside tasks.jsonl and are never put in a solver's checkout or prompt.

package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// CaseContract names the case record format.
const CaseContract = "relay.case/v1"

// Case verdicts. Only a qualified case counts toward a solver's score.
const (
	Qualified    = "qualified"    // the grading was shown to separate right fixes from wrong ones
	Rejected     = "rejected"     // the grading is wrong: it accepts a bad fix or refuses a good one
	Inconclusive = "inconclusive" // not enough evidence either way: flaky, infrastructure, gaps, leaks
)

// Requirement is one numbered thing the task asks for and the hidden tests
// (FAIL_TO_PASS or PASS_TO_PASS names) that check it.
type Requirement struct {
	ID    string   `json:"id"` // R1, R2, ...
	Text  string   `json:"text"`
	Tests []string `json:"tests,omitempty"`
	// Regression marks a requirement that existing behaviour keeps working,
	// so tests that already passed before the fix are the right check.
	Regression bool `json:"regression,omitempty"`
}

// CasePatch is a fix written to probe the grading: a known-bad one the
// tests must reject, or an accepted alternative they must accept.
type CasePatch struct {
	Name string `json:"name"`
	// Violates names the requirement a known-bad patch breaks.
	Violates string `json:"violates,omitempty"`
	Note     string `json:"note,omitempty"`
	Patch    string `json:"patch"`
}

// Case is one task's review record.
type Case struct {
	Contract     string        `json:"contract"`
	InstanceID   string        `json:"instance_id"`
	Requirements []Requirement `json:"requirements,omitempty"`
	KnownBad     []CasePatch   `json:"known_bad,omitempty"`
	Alternatives []CasePatch   `json:"accepted_alternatives,omitempty"`

	// Qualification is the latest. Earlier ones whose inputs or results
	// differ are kept in History, so a changed verdict is never silent.
	Qualification *Qualification  `json:"qualification,omitempty"`
	History       []Qualification `json:"history,omitempty"`
	Reviews       []Review        `json:"reviews,omitempty"`
}

// Finding is one reason behind a verdict, or a warning.
type Finding struct {
	Code        string `json:"code"`
	Detail      string `json:"detail"`
	Requirement string `json:"requirement,omitempty"`
	Patch       string `json:"patch,omitempty"` // which graded patch showed it
}

// Finding codes.
const (
	CodeGoldFails         = "gold_fails"           // the reference fix does not resolve its own task
	CodeEmptyResolves     = "empty_resolves"       // changing nothing already passes
	CodeTestsDeletable    = "tests_deletable"      // deleting the tests passes
	CodeWeakTests         = "weak_tests"           // a known-bad fix passes
	CodeOverfitsGold      = "overfits_gold"        // an accepted alternative fails
	CodeFlaky             = "flaky"                // the same patch graded differently across runs
	CodeInfrastructure    = "infrastructure"       // the harness could not run a grade
	CodeBadProbe          = "bad_probe"            // an authored probe patch does not apply
	CodeUntested          = "requirement_untested" // a requirement no hidden test checks
	CodeOnlyOldTests      = "requirement_not_new"  // a requirement checked only by tests that already passed
	CodeUnknownTest       = "unknown_test"         // a requirement names a test the task does not grade
	CodeUnmappedTest      = "unmapped_test"        // a FAIL_TO_PASS test no requirement claims
	CodeNoRequirements    = "no_requirements"      // nothing is numbered, so coverage cannot be checked
	CodeStatementLeak     = "statement_leak"       // the task text reveals hidden tests or the gold fix
	CodeUnexercisedHunk   = "unexercised_hunk"     // dropping part of the gold fix still passes
	CodeStateDrift        = "state_drift"          // a test no longer behaves as it did when the task was mined
	CodeInterfaceUnstated = "interface_unstated"   // the tests need a name or file the task text never states
)

// TestState is one graded test across the three states mining uses: the
// base commit with its own tests, the base plus the hidden tests (pre), and
// the base plus gold and the hidden tests (post). "absent" means the test
// did not run in that state.
type TestState struct {
	Test string `json:"test"`
	Kind string `json:"kind"` // FAIL_TO_PASS or PASS_TO_PASS
	Base string `json:"base"`
	Pre  string `json:"pre"`
	Post string `json:"post"`
}

// PatchRun is one patch qualification graded, and how.
type PatchRun struct {
	Kind   string        `json:"kind"` // gold, empty, delete_tests, known_bad, alternative, gold_minus_hunk
	Name   string        `json:"name"`
	Grades []GradeResult `json:"grades"`
}

// Patch kinds in a qualification.
const (
	KindGold        = "gold"
	KindEmpty       = "empty"
	KindDeleteTests = "delete_tests"
	KindKnownBad    = "known_bad"
	KindAlternative = "alternative"
	KindMinusHunk   = "gold_minus_hunk"
)

// Qualification is the evidence and verdict for a case at one point.
type Qualification struct {
	Verdict  string      `json:"verdict"`
	Reasons  []Finding   `json:"reasons,omitempty"`  // why it is not qualified
	Warnings []Finding   `json:"warnings,omitempty"` // worth a reviewer's look, not disqualifying
	Runs     []PatchRun  `json:"runs"`
	States   []TestState `json:"states,omitempty"`
	// Inputs are digests of what was graded; Digest covers inputs and
	// results, so the same case graded the same way has the same digest.
	Inputs map[string]string `json:"inputs"`
	Digest string            `json:"digest"`
	At     time.Time         `json:"at"`
}

// Review is a person's judgement of a case, appended with who and when. It
// never changes the qualification it reviewed: a reviewer who disagrees
// records an override, and the report shows both.
type Review struct {
	At       time.Time `json:"at"`
	Reviewer string    `json:"reviewer"`
	// Verdict is the reviewer's verdict for the case; empty agrees with the
	// qualification.
	Verdict string `json:"verdict,omitempty"`
	// Note is the justification: what the reviewer checked and concluded,
	// citing the requirement and the line of the record it rests on.
	Note string `json:"note"`
	// Confidence is the reviewer's: high, medium or low. Link points at a
	// recording or document of the review, if there is one.
	Confidence string `json:"confidence,omitempty"`
	Link       string `json:"link,omitempty"`
	// Reviewed is the digest of the qualification the reviewer looked at.
	Reviewed string `json:"reviewed"`
}

// TaskText is what a solver is given: the task's own text, then the case's
// numbered requirements, one "R1: ..." line each, as a linked issue or a
// written spec would state them. Qualification checks this whole text for
// leaks, so a requirement may say what must be true but never quote a hidden
// test or the gold fix. The verifier judges each R line in these words.
func TaskText(in *Instance, c *Case) string {
	if c == nil || len(c.Requirements) == 0 {
		return in.ProblemStatement
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(in.ProblemStatement))
	b.WriteString("\n\nRequirements:\n")
	for _, r := range c.Requirements {
		tag := ""
		if r.Regression {
			tag = " [regression]" // existing behaviour: shown by a test that ran, not a changed line
		}
		fmt.Fprintf(&b, "%s%s: %s\n", r.ID, tag, strings.TrimSpace(r.Text))
	}
	return b.String()
}

// Effective is the verdict that decides scoring: the latest review that
// reviewed the current qualification and gave a verdict, else the
// qualification's own. A case never qualified is inconclusive.
func (c *Case) Effective() string {
	if c.Qualification == nil {
		return Inconclusive
	}
	for i := len(c.Reviews) - 1; i >= 0; i-- {
		r := c.Reviews[i]
		if r.Reviewed == c.Qualification.Digest && r.Verdict != "" {
			return r.Verdict
		}
	}
	return c.Qualification.Verdict
}

// AddReview appends a review of the current qualification.
func (c *Case) AddReview(reviewer, verdict, note string, at time.Time) error {
	return c.AddReviewWith(Review{Reviewer: reviewer, Verdict: verdict, Note: note, At: at})
}

// AddReviewWith appends a review with its confidence and link.
func (c *Case) AddReviewWith(r Review) error {
	switch r.Confidence {
	case "", "high", "medium", "low":
	default:
		return fmt.Errorf("confidence %q: want high, medium or low", r.Confidence)
	}
	if r.Link != "" && !strings.HasPrefix(r.Link, "https://") && !strings.HasPrefix(r.Link, "http://") {
		return fmt.Errorf("link %q: want an http(s) URL", r.Link)
	}
	return c.addReview(r)
}

func (c *Case) addReview(in Review) error {
	reviewer, verdict, note, at := in.Reviewer, in.Verdict, in.Note, in.At
	if c.Qualification == nil {
		return errors.New("the case has not been qualified; run relay qualify first")
	}
	switch verdict {
	case "", Qualified, Rejected, Inconclusive:
	default:
		return fmt.Errorf("verdict %q: want qualified, rejected or inconclusive", verdict)
	}
	if strings.TrimSpace(reviewer) == "" || strings.TrimSpace(note) == "" {
		return errors.New("a review needs a reviewer and a note")
	}
	c.Reviews = append(c.Reviews, Review{At: at.UTC(), Reviewer: reviewer, Verdict: verdict, Note: note,
		Confidence: in.Confidence, Link: in.Link, Reviewed: c.Qualification.Digest})
	return nil
}

// record sets a new qualification, moving the old one to History if it
// differs. Re-qualifying with identical results changes nothing but the time
// stamp of the current one.
func (c *Case) record(q Qualification) {
	if c.Qualification != nil && c.Qualification.Digest != q.Digest {
		c.History = append(c.History, *c.Qualification)
	}
	c.Qualification = &q
}

var caseIDSafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// CasePath is where an instance's case file lives in dir.
func CasePath(dir, instanceID string) string {
	return filepath.Join(dir, caseIDSafe.ReplaceAllString(instanceID, "_")+".case.json")
}

// LoadCase reads an instance's case file, or returns a new empty case.
func LoadCase(dir, instanceID string) (*Case, error) {
	b, err := os.ReadFile(CasePath(dir, instanceID))
	if os.IsNotExist(err) {
		return &Case{Contract: CaseContract, InstanceID: instanceID}, nil
	}
	if err != nil {
		return nil, err
	}
	var c Case
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", CasePath(dir, instanceID), err)
	}
	if c.Contract != CaseContract {
		return nil, fmt.Errorf("%s: contract %q, want %q", CasePath(dir, instanceID), c.Contract, CaseContract)
	}
	if c.InstanceID != instanceID {
		return nil, fmt.Errorf("%s: instance_id %q, want %q", CasePath(dir, instanceID), c.InstanceID, instanceID)
	}
	return &c, nil
}

// SaveCase writes a case file atomically.
func SaveCase(dir string, c *Case) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	p := CasePath(dir, c.InstanceID)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// LoadCases reads every case for insts that has a file in dir.
func LoadCases(dir string, insts []Instance) (map[string]*Case, error) {
	out := map[string]*Case{}
	for _, in := range insts {
		if _, err := os.Stat(CasePath(dir, in.InstanceID)); os.IsNotExist(err) {
			continue
		}
		c, err := LoadCase(dir, in.InstanceID)
		if err != nil {
			return nil, err
		}
		out[in.InstanceID] = c
	}
	return out, nil
}

func digestOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// qualDigest covers everything that decides a qualification and nothing that
// varies between identical runs (times, temp paths in error text).
func qualDigest(q *Qualification) string {
	type grade struct {
		Status               string
		F2P, P2P             [2]int
		FailedF2P, FailedP2P []string
	}
	type run struct {
		Kind, Name string
		Grades     []grade
	}
	var runs []run
	for _, r := range q.Runs {
		rr := run{Kind: r.Kind, Name: r.Name}
		for _, g := range r.Grades {
			rr.Grades = append(rr.Grades, grade{g.Status, [2]int{g.F2PPassed, g.F2PTotal}, [2]int{g.P2PPassed, g.P2PTotal}, g.FailedF2P, g.FailedP2P})
		}
		runs = append(runs, rr)
	}
	keys := make([]string, 0, len(q.Inputs))
	for k := range q.Inputs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var in []string
	for _, k := range keys {
		in = append(in, k+"="+q.Inputs[k])
	}
	b, _ := json.Marshal(struct {
		Contract string
		Verdict  string
		Reasons  []Finding
		Warnings []Finding
		Runs     []run
		States   []TestState
		Inputs   []string
	}{CaseContract, q.Verdict, q.Reasons, q.Warnings, runs, q.States, in})
	return digestOf(string(b))
}
