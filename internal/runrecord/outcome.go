// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package runrecord

// RunOutcome/v1: what one finished, failed, denied or interrupted checkpoint
// of a run established, derived only from durable evidence (the checkpoint,
// the integration branch, the files in the run directory).
//
// Identity. A record's ID is a digest of the run ID and the checkpoint it
// was derived from. Closing out the same checkpoint again finds the record
// and writes nothing new. A later checkpoint (say, a resume that finished
// the run) gets its own record, which names the earlier one in Previous;
// the earlier record is kept.
//
// Disposition. Verified success needs all of it: the run passed, the gates
// and an independent verifier ran on the exact result revision, that
// revision differs from the base, and the proof passed if the config asks
// for one. A skipped verifier, an empty diff, stale evidence or missing
// proof is never verified success. A failure at relay's own commit or merge
// step is a harness failure even if the model's change was good, so it does
// not count against the model.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/chasehammett/relay/internal/fileio"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/workspace"
)

// Contract is the record format's name and version.
const Contract = "relay.run-outcome/v1"

// Dispositions.
const (
	VerifiedSuccess    = "verified_success"
	VerifiedRegression = "verified_regression"
	ModelToolFailure   = "model_tool_failure"
	HarnessFailure     = "harness_failure"
	Denied             = "denied"
	InfraFailure       = "infrastructure_failure"
	Interrupted        = "interrupted"
	Unknown            = "unknown"
)

// RunOutcome is one RunOutcome/v1 record.
type RunOutcome struct {
	Contract string `json:"contract"`
	ID       string `json:"id"`
	// Run and Checkpoint identify the state the record was derived from:
	// the run ID and a digest of its report.json at closeout.
	Run        string `json:"run"`
	Checkpoint string `json:"checkpoint"`
	// Previous is the ID of this run's last earlier record, if any.
	Previous    string `json:"previous,omitempty"`
	Repo        string `json:"repo"`
	Base        string `json:"base"`
	Integration string `json:"integration"`
	// Result is the integration branch's tip, when it moved past the base.
	Result string `json:"result_revision,omitempty"`

	Execution   Execution `json:"execution"`
	Evidence    Evidence  `json:"evidence"`
	Disposition string    `json:"disposition"`
	// Reason says why, in one sanitized line.
	Reason string `json:"reason"`
	Usage  Usage  `json:"usage"`
	// Unavailable names the fields this run could not supply, so a missing
	// value is never mistaken for a zero.
	Unavailable []string `json:"unavailable,omitempty"`
}

// Execution is what ran: the entry point, the versions and the agents.
type Execution struct {
	Workflow     string     `json:"workflow"`
	RelayVersion string     `json:"relay_version,omitempty"`
	Policy       string     `json:"policy,omitempty"`
	Agents       []AgentRef `json:"agents,omitempty"`
	// Workers are the agents that took task attempts.
	Workers    []string  `json:"workers,omitempty"`
	State      string    `json:"state"`
	Rounds     int       `json:"rounds"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	ObservedAt time.Time `json:"observed_at"`
}

// Evidence is what was checked, and where. Local evidence ran on this
// machine; provider evidence (a forge's checks) is kept apart and is not
// gathered by a pipeline run.
type Evidence struct {
	Local       LocalEvidence `json:"local"`
	Provider    []Check       `json:"provider,omitempty"`
	Integration Integration   `json:"integration"`
	// Artifacts are the run's evidence files, relative to its directory.
	Artifacts []string `json:"artifacts,omitempty"`
}

// LocalEvidence is the gates, the proof and the verifier, with the revision
// they ran at.
type LocalEvidence struct {
	Gates    Check `json:"gates"`
	Proof    Check `json:"proof"`
	Verifier Check `json:"verifier"`
}

// Check is one piece of evidence. Result is pass, fail, skipped, not_run
// or not_configured. Stale means it ran at a revision other than the result.
type Check struct {
	Name     string `json:"name,omitempty"`
	Result   string `json:"result"`
	Revision string `json:"revision,omitempty"`
	Stale    bool   `json:"stale,omitempty"`
}

// Integration is what happened on the integration branch.
type Integration struct {
	EmptyDiff      bool `json:"empty_diff"`
	Landed         int  `json:"landed"`
	Failed         int  `json:"failed"`
	Skipped        int  `json:"skipped"`
	Interrupted    int  `json:"interrupted,omitempty"`
	ConflictRedos  int  `json:"conflict_redos,omitempty"`
	MergeFailures  int  `json:"merge_failures,omitempty"`
	CommitFailures int  `json:"commit_failures,omitempty"`
	StrayDiscarded int  `json:"stray_discarded,omitempty"`
	// HeldCandidates are model patches kept outside the branch (a worker
	// that ran out of turns). A model output can exist next to a failed
	// merge; this says so.
	HeldCandidates int `json:"held_candidates,omitempty"`
}

// Usage is time and money. Cost is measured from the run's ledger; relay
// keeps no separate estimate, so EstimatedCostUSD is listed as unavailable.
type Usage struct {
	ElapsedMS       int64   `json:"elapsed_ms,omitempty"`
	MeasuredCostUSD float64 `json:"measured_cost_usd"`
}

// derive builds the record for a closed-out checkpoint. checkpoint is the
// report.json bytes just written.
func derive(rep *pipeline.Report, m Meta, repo *workspace.Repo, tip string, checkpoint []byte, runErr error, now time.Time, artifacts []string) *RunOutcome {
	san := newSanitizer(repo)
	sum := sha256.Sum256(checkpoint)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	id := sha256.Sum256([]byte(Contract + "\x00" + rep.RunID + "\x00" + digest))
	o := &RunOutcome{Contract: Contract, ID: "ro-" + hex.EncodeToString(id[:])[:20], Run: rep.RunID, Checkpoint: digest,
		Base: rep.Base, Integration: rep.Integration}
	if repo != nil {
		o.Repo = filepath.Base(repo.Root)
	}
	if tip != "" && tip != rep.Base {
		o.Result = tip
	}
	o.Execution = Execution{Workflow: m.Workflow, RelayVersion: m.RelayVersion, Policy: m.Policy, Agents: m.Agents,
		State: rep.State, Rounds: rep.Rounds, StartedAt: rep.StartedAt, ObservedAt: now}
	workers := map[string]bool{}
	for _, t := range rep.Outcomes {
		if t.Agent != "" {
			workers[t.Agent] = true
		}
	}
	for w := range workers {
		o.Execution.Workers = append(o.Execution.Workers, w)
	}
	sort.Strings(o.Execution.Workers)
	o.Evidence = evidence(rep, m, o.Result)
	o.Evidence.Artifacts = artifacts
	o.Usage.MeasuredCostUSD = rep.CostUSD
	if !rep.StartedAt.IsZero() {
		o.Usage.ElapsedMS = now.Sub(rep.StartedAt).Milliseconds()
	}
	o.Disposition, o.Reason = disposition(rep, o, runErr)
	o.Reason = san.text(o.Reason, 300)
	o.Unavailable = unavailable(o, m)
	return o
}

func evidence(rep *pipeline.Report, m Meta, result string) Evidence {
	var e Evidence
	stale := rep.ChecksAt != "" && rep.ChecksAt != result
	at := func(name, res string) Check {
		c := Check{Name: name, Result: res}
		if res == "pass" || res == "fail" {
			c.Revision, c.Stale = rep.ChecksAt, stale
		}
		return c
	}
	switch {
	case rep.VerifierSkipped:
		e.Local.Gates, e.Local.Verifier = at("gates", "skipped"), at("verifier", "skipped")
	case rep.ChecksAt == "":
		e.Local.Gates, e.Local.Verifier = at("gates", "not_run"), at("verifier", "not_run")
	default:
		e.Local.Gates, e.Local.Verifier = at("gates", passFail(rep.GatesPassed)), at("verifier", passFail(rep.Verdict.Pass))
	}
	switch {
	case !m.ProofRequired:
		e.Local.Proof = at("proof", "not_configured")
	case rep.Proof == nil:
		e.Local.Proof = at("proof", "not_run")
	default:
		e.Local.Proof = at("proof", passFail(rep.Proof.OK))
	}
	e.Integration = integrationOf(rep, result)
	return e
}

// integrationOf counts what happened to each task on the integration branch.
func integrationOf(rep *pipeline.Report, result string) Integration {
	g := Integration{EmptyDiff: result == ""}
	for _, t := range rep.Outcomes {
		switch t.Status {
		case pipeline.StatusMerged:
			g.Landed++
		case pipeline.StatusSkipped:
			g.Skipped++
		case pipeline.StatusInterrupted:
			g.Interrupted++
		default:
			g.Failed++
		}
		if t.Redone {
			g.ConflictRedos++
		}
		switch t.FailedAt {
		case "merge":
			g.MergeFailures++
		case "commit":
			g.CommitFailures++
		}
		g.StrayDiscarded += len(t.Stray)
		if t.Candidate != nil {
			g.HeldCandidates++
		}
	}
	return g
}

func passFail(ok bool) string {
	if ok {
		return "pass"
	}
	return "fail"
}

// disposition decides what the evidence shows. Order matters: an
// interruption or denial is what happened even if work landed first, and
// relay's own failure is named before the model's.
func disposition(rep *pipeline.Report, o *RunOutcome, runErr error) (string, string) {
	if d, why := stopped(rep, o.Evidence.Integration, runErr); d != "" {
		return d, why
	}
	if rep.Passed {
		return passedRun(rep, o)
	}
	return failedRun(rep, o, runErr)
}

// stopped covers runs that something other than the work ended: Ctrl-C,
// a policy limit, relay's own commit or merge step, a failing endpoint.
func stopped(rep *pipeline.Report, g Integration, runErr error) (string, string) {
	switch {
	case rep.State == pipeline.RunInterrupted || errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded):
		return Interrupted, firstOf(errText(runErr), "the run stopped before it finished; resume continues from the checkpoint")
	case errors.Is(runErr, pipeline.ErrBudget):
		return Denied, "the run's budget was reached: " + errText(runErr)
	case g.MergeFailures > 0 || g.CommitFailures > 0:
		return HarnessFailure, fmt.Sprintf("relay could not land %d task(s) at its own commit or merge step: %s", g.MergeFailures+g.CommitFailures, firstHarnessError(rep))
	case runErr != nil && agent.Transport(runErr):
		return InfraFailure, "an agent endpoint or process failed: " + errText(runErr)
	case rep.Resilience.BreakerTrips > 0 && g.Landed == 0:
		return InfraFailure, fmt.Sprintf("an agent's circuit breaker tripped %d time(s) and nothing landed", rep.Resilience.BreakerTrips)
	}
	return "", ""
}

// passedRun checks a reported pass against the evidence.
func passedRun(rep *pipeline.Report, o *RunOutcome) (string, string) {
	l, g := o.Evidence.Local, o.Evidence.Integration
	switch {
	case g.EmptyDiff:
		return Unknown, "the run reported a pass, but the result does not differ from the base"
	case l.Verifier.Result != "pass" || l.Gates.Result != "pass":
		return Unknown, "the run reported a pass without the gates and verifier both passing"
	case l.Gates.Stale || l.Verifier.Stale:
		return Unknown, "the checks ran at " + short(rep.ChecksAt) + ", not at the result " + short(o.Result)
	case l.Proof.Result != "pass" && l.Proof.Result != "not_configured":
		return Unknown, "the config requires proof, and the proof is " + l.Proof.Result
	}
	return VerifiedSuccess, "gates and verifier passed at " + short(o.Result)
}

// failedRun says what a run that did not pass shows.
func failedRun(rep *pipeline.Report, o *RunOutcome, runErr error) (string, string) {
	l, g := o.Evidence.Local, o.Evidence.Integration
	switch {
	case l.Gates.Result == "fail" && !g.EmptyDiff && !l.Gates.Stale:
		return VerifiedRegression, "the gates fail at " + short(rep.ChecksAt)
	case g.EmptyDiff || g.Landed == 0:
		return ModelToolFailure, firstOf(firstTaskError(rep), errText(runErr), "no task's change landed")
	case l.Gates.Result == "pass" && l.Verifier.Result == "fail" && len(rep.Verdict.Unverified()) > 0:
		var ids []string
		for _, f := range rep.Verdict.Unverified() {
			ids = append(ids, f.ID)
		}
		return Unknown, "the gates passed; requirement(s) " + strings.Join(ids, ", ") + " could not be confirmed with evidence: " + rep.Verdict.Summary
	case l.Gates.Result == "pass" && l.Verifier.Result == "fail":
		return Unknown, "the gates passed but the verifier withheld a pass: " + rep.Verdict.Summary
	}
	return Unknown, firstOf(errText(runErr), "the run did not pass")
}

func firstHarnessError(rep *pipeline.Report) string {
	for _, t := range rep.Outcomes {
		if t.FailedAt != "" {
			return t.Task.ID + ": " + t.Error
		}
	}
	return ""
}

func firstTaskError(rep *pipeline.Report) string {
	for _, t := range rep.Outcomes {
		if t.Status != pipeline.StatusMerged && t.Error != "" {
			return t.Task.ID + ": " + t.Error
		}
	}
	return ""
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func unavailable(o *RunOutcome, m Meta) []string {
	var out []string
	add := func(ok bool, name string) {
		if !ok {
			out = append(out, name)
		}
	}
	add(o.Result != "", "result_revision")
	add(m.RelayVersion != "", "execution.relay_version")
	add(m.Policy != "", "execution.policy")
	add(len(m.Agents) > 0, "execution.agents")
	add(!o.Execution.StartedAt.IsZero(), "usage.elapsed_ms")
	out = append(out, "evidence.provider", "usage.estimated_cost_usd")
	return out
}

// saveOutcome writes the record unless this checkpoint already has one, in
// which case that one is returned. Previous links the run's latest earlier
// record.
func (w *Writer) saveOutcome(o *RunOutcome) (*RunOutcome, error) {
	dir := filepath.Join(w.Dir(), OutcomesDir)
	path := filepath.Join(dir, o.ID+".json")
	if b, err := os.ReadFile(path); err == nil {
		var have RunOutcome
		if json.Unmarshal(b, &have) == nil && have.ID == o.ID {
			return &have, nil
		}
	}
	if prev := w.latestOutcome(); prev != nil {
		o.Previous = prev.ID
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return nil, err
	}
	return o, fileio.WriteAtomic(path, append(b, '\n'), 0o600)
}

// latestOutcome is the run's most recent record, or nil.
func (w *Writer) latestOutcome() *RunOutcome {
	all, _ := Outcomes(w.Dir())
	if len(all) == 0 {
		return nil
	}
	return &all[len(all)-1]
}

// Outcomes reads a run directory's records, oldest first.
func Outcomes(runDir string) ([]RunOutcome, error) {
	files, err := filepath.Glob(filepath.Join(runDir, OutcomesDir, "ro-*.json"))
	if err != nil {
		return nil, err
	}
	var out []RunOutcome
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var o RunOutcome
		if json.Unmarshal(b, &o) == nil && o.Contract == Contract {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Execution.ObservedAt.Before(out[j].Execution.ObservedAt) })
	return out, nil
}
