// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	offline "github.com/chasehammett/relay/examples/offline-verification"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/redact"
)

// ProofReceipt binds a passing proof to the exact item revisions and inputs.
type ProofReceipt struct {
	Base     string           `json:"base"`
	Revision string           `json:"revision"`
	Plan     config.TestProof `json:"plan"`
	TestHash string           `json:"test_hash"`
	Image    string           `json:"image"`
}

// proofWorker reports whether this machine can run the offline worker, and
// runOffline runs it. Tests replace both.
var (
	proofWorker = func() bool { return runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" }
	runOffline  = offline.Run
)

func (f *Foreman) proofTip(ctx context.Context, it *Item) (string, error) {
	if !strings.HasPrefix(it.Branch, "relay/") || it.Base == "" {
		return "", errors.New("test proof needs a base commit and a local Relay integration branch")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "refs/heads/"+it.Branch)
	cmd.Dir = f.Repo
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("the item branch could not be resolved for test proof")
	}
	return strings.TrimSpace(string(out)), nil
}

func (f *Foreman) runTestProof(ctx context.Context, it *Item, st config.Stage) outcome {
	if !proofWorker() {
		return outcome{result: "error", summary: "test proof needs the Apple Silicon offline worker"}
	}
	tip, err := f.proofTip(ctx, it)
	if err != nil {
		return outcome{result: "fail", summary: err.Error()}
	}
	input := map[string]any{"kind": "proof", "base": it.Base, "revision": tip,
		"ref": "refs/heads/" + it.Branch, "repository": f.Repo, "proof": st.TestProof}
	raw, err := runOffline(ctx, input)
	if err != nil {
		return outcome{result: "error", summary: redact.String(err.Error())}
	}
	var result struct {
		Passed   bool   `json:"passed"`
		Summary  string `json:"summary"`
		Base     string `json:"base"`
		Revision string `json:"revision"`
		TestHash string `json:"testHash"`
		Image    string `json:"image"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return outcome{result: "error", summary: err.Error()}
	}
	o := outcome{result: "fail", summary: result.Summary, artifact: "## Offline test proof\n\n    " + redact.String(string(raw)) + "\n"}
	if result.Passed && result.Base == it.Base && result.Revision == tip && result.TestHash != "" && result.Image != "" {
		o.result = "pass"
		o.receipt = &ProofReceipt{Base: it.Base, Revision: tip, Plan: *st.TestProof, TestHash: result.TestHash, Image: result.Image}
	}
	return o
}

func (f *Foreman) verifyProof(ctx context.Context, it *Item, st config.Stage, r *ProofReceipt) error {
	if r == nil || st.TestProof == nil || r.Base != it.Base || r.TestHash == "" || r.Image == "" {
		return errors.New("required test proof is missing or its plan changed")
	}
	p := st.TestProof
	if r.Plan.Test != p.Test || r.Plan.ExpectedTests != p.ExpectedTests ||
		r.Plan.ExpectedFailure != p.ExpectedFailure || !slices.Equal(r.Plan.Files, p.Files) {
		return errors.New("required test proof is missing or its plan changed")
	}
	tip, err := f.proofTip(ctx, it)
	if err != nil {
		return err
	}
	if tip != r.Revision {
		return errors.New("required test proof is stale: the item branch moved")
	}
	return nil
}

func (f *Foreman) requireProof(ctx context.Context, it *Item, bp *config.Factory, before int) error {
	i := bp.TestProofIndex()
	if i < 0 || i >= before {
		return nil
	}
	st := bp.Stages[i]
	for n := len(it.History) - 1; n >= 0; n-- {
		step := it.History[n]
		if step.Stage == st.Name {
			if step.Result != "pass" {
				break
			}
			return f.verifyProof(ctx, it, st, step.Receipt)
		}
	}
	return fmt.Errorf("%s: required test proof has not passed", st.Name)
}

func (f *Foreman) authorizeDecision(it *Item, bp *config.Factory, stage int, approve bool) error {
	if !approve {
		return nil
	}
	return f.requireProof(context.Background(), it, bp, stage)
}

// HandoffRef returns the exact verified commit for a protected handoff.
func (f *Foreman) HandoffRef(ctx context.Context, it *Item) (string, error) {
	bp := f.config().Factory
	i := bp.TestProofIndex()
	if i < 0 {
		return it.Branch, nil
	}
	if err := f.requireProof(ctx, it, bp, len(bp.Stages)); err != nil {
		return "", err
	}
	for n := len(it.History) - 1; n >= 0; n-- {
		if step := it.History[n]; step.Stage == bp.Stages[i].Name {
			return step.Receipt.Revision, nil
		}
	}
	return "", errors.New("required test proof is missing")
}

// checkFinishProof rechecks after the worker or the last protected station.
// A branch moving between dispatch and record cannot yield a passing visit.
func (f *Foreman) checkFinishProof(it *Item, bp *config.Factory, st config.Stage, o *outcome) {
	if o.result != "pass" {
		return
	}
	ctx := context.Background()
	i := bp.Index(st.Name)
	var err error
	switch {
	case st.TestProof != nil && i >= 0:
		err = f.verifyProof(ctx, it, bp.Stages[i], o.receipt)
	case st.TestProof != nil:
		err = errors.New("required test-proof gate changed during the run")
	default:
		err = f.requireProof(ctx, it, bp, i)
	}
	if err != nil {
		o.result, o.summary, o.receipt = "fail", err.Error(), nil
	}
}
