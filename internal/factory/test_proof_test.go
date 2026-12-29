// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
)

// fakeWorker stands in for the offline worker. It answers with the given
// fields, filling base and revision from the request unless told otherwise.
func fakeWorker(t *testing.T, on bool, answer func(in map[string]any) (map[string]any, error)) {
	t.Helper()
	oldW, oldR := proofWorker, runOffline
	t.Cleanup(func() { proofWorker, runOffline = oldW, oldR })
	proofWorker = func() bool { return on }
	runOffline = func(_ context.Context, input any) (json.RawMessage, error) {
		in := input.(map[string]any)
		out, err := answer(in)
		if err != nil {
			return nil, err
		}
		if out == nil {
			return json.RawMessage("not json"), nil
		}
		return json.Marshal(out)
	}
}

func proofLine() config.Factory {
	return config.Factory{Stages: []config.Stage{
		{Name: "build", Kind: config.StageRelay, Cascade: []string{"w"}},
		{Name: "prove", Kind: config.StageGate, OnFail: "build", MaxRework: 1,
			TestProof: &config.TestProof{Test: "app.test.mjs", ExpectedTests: 2, ExpectedFailure: "EXPECTED_FAILURE"}},
		{Name: "ship", Kind: config.StageHuman},
	}}
}

func passing(in map[string]any) (map[string]any, error) {
	return map[string]any{"passed": true, "summary": "2 tests", "base": in["base"], "revision": in["revision"],
		"testHash": "h1", "image": "img"}, nil
}

// The test-proof gate passes only on the worker's answer for the exact base
// and branch tip, and a later station or handoff checks the receipt again.
func TestTestProofGate(t *testing.T) {
	bp := proofLine()
	r := newRig(t, bp, map[string]*scripted{})
	ctx := context.Background()
	base := strings.TrimSpace(run(t, r.repo, "git", "rev-parse", "HEAD"))
	run(t, r.repo, "git", "branch", "relay/p1")
	it := &Item{ID: "p1", Base: base, Branch: "relay/p1"}
	st := bp.Stages[1]

	fakeWorker(t, false, passing)
	if o := r.f.runTestProof(ctx, it, st); o.result != "error" || !strings.Contains(o.summary, "Apple Silicon") {
		t.Errorf("no worker: %+v", o)
	}
	fakeWorker(t, true, passing)
	if o := r.f.runTestProof(ctx, &Item{Branch: "main"}, st); o.result != "fail" {
		t.Errorf("not a relay branch: %+v", o)
	}
	if o := r.f.runTestProof(ctx, &Item{Base: base, Branch: "relay/missing"}, st); o.result != "fail" || !strings.Contains(o.summary, "could not be resolved") {
		t.Errorf("a missing branch: %+v", o)
	}
	o := r.f.runTestProof(ctx, it, st)
	if o.result != "pass" || o.receipt == nil || o.receipt.Revision != base {
		t.Fatalf("a passing proof: %+v", o)
	}
	receipt := o.receipt

	fakeWorker(t, true, func(map[string]any) (map[string]any, error) {
		return nil, errors.New("worker down ghp_" + strings.Repeat("b", 36))
	})
	if o := r.f.runTestProof(ctx, it, st); o.result != "error" || strings.Contains(o.summary, "ghp_bbbb") {
		t.Errorf("worker error: %+v", o)
	}
	fakeWorker(t, true, func(map[string]any) (map[string]any, error) { return nil, nil })
	if o := r.f.runTestProof(ctx, it, st); o.result != "error" {
		t.Errorf("a non-JSON answer: %+v", o)
	}
	fakeWorker(t, true, func(in map[string]any) (map[string]any, error) {
		out, _ := passing(in)
		out["revision"] = "somewhere-else"
		return out, nil
	})
	if o := r.f.runTestProof(ctx, it, st); o.result != "fail" || o.receipt != nil {
		t.Errorf("a proof of another revision passed: %+v", o)
	}

	// The receipt is checked against the plan and the branch tip.
	if err := r.f.verifyProof(ctx, it, st, receipt); err != nil {
		t.Errorf("a good receipt: %v", err)
	}
	if err := r.f.verifyProof(ctx, it, st, nil); err == nil {
		t.Error("no receipt passed")
	}
	changed := st
	changed.TestProof = &config.TestProof{Test: "other.test.mjs", ExpectedTests: 2, ExpectedFailure: "EXPECTED_FAILURE"}
	if err := r.f.verifyProof(ctx, it, changed, receipt); err == nil {
		t.Error("a receipt for another plan passed")
	}
	if err := r.f.verifyProof(ctx, &Item{Base: base, Branch: "relay/missing"}, st, receipt); err == nil {
		t.Error("a receipt for a missing branch passed")
	}
	run(t, r.repo, "git", "commit", "-q", "--allow-empty", "-m", "move")
	moved := strings.TrimSpace(run(t, r.repo, "git", "rev-parse", "HEAD"))
	run(t, r.repo, "git", "branch", "-f", "relay/p1", moved)
	if err := r.f.verifyProof(ctx, it, st, receipt); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Errorf("a moved branch: %v", err)
	}
	run(t, r.repo, "git", "branch", "-f", "relay/p1", base)

	// requireProof and HandoffRef read the item's history.
	if err := r.f.requireProof(ctx, it, &bp, 2); err == nil {
		t.Error("no history passed")
	}
	if err := r.f.requireProof(ctx, it, &bp, 1); err != nil {
		t.Errorf("stations before the gate need nothing: %v", err)
	}
	it.History = []Step{{Stage: "prove", Result: "fail"}}
	if err := r.f.requireProof(ctx, it, &bp, 2); err == nil {
		t.Error("a failed proof passed")
	}
	it.History = []Step{{Stage: "prove", Result: "pass", Receipt: receipt}}
	if err := r.f.requireProof(ctx, it, &bp, 2); err != nil {
		t.Errorf("a passed proof: %v", err)
	}
	if err := r.f.authorizeDecision(it, &bp, 2, false); err != nil {
		t.Errorf("rejecting needs no proof: %v", err)
	}
	if err := r.f.authorizeDecision(it, &bp, 2, true); err != nil {
		t.Errorf("approving with proof: %v", err)
	}
	if ref, err := r.f.HandoffRef(ctx, it); err != nil || ref != base {
		t.Errorf("handoff ref: %q %v", ref, err)
	}
	if ref, err := r.f.HandoffRef(ctx, &Item{Branch: "relay/p1"}); err == nil {
		t.Errorf("a handoff without proof: %q", ref)
	}

	// checkFinishProof turns a pass into a fail when the proof no longer holds.
	o = outcome{result: "pass", receipt: receipt}
	r.f.checkFinishProof(it, &bp, st, &o)
	if o.result != "pass" {
		t.Errorf("a holding proof was failed: %+v", o)
	}
	o = outcome{result: "pass"}
	r.f.checkFinishProof(it, &bp, st, &o)
	if o.result != "fail" {
		t.Errorf("a pass without a receipt: %+v", o)
	}
	gone := st
	gone.Name = "renamed"
	o = outcome{result: "pass", receipt: receipt}
	r.f.checkFinishProof(it, &bp, gone, &o)
	if o.result != "fail" || !strings.Contains(o.summary, "changed during the run") {
		t.Errorf("a gate removed mid-run: %+v", o)
	}
	o = outcome{result: "pass"}
	r.f.checkFinishProof(&Item{Branch: "relay/p1", Base: base}, &bp, bp.Stages[2], &o)
	if o.result != "fail" {
		t.Errorf("a station after the gate without proof: %+v", o)
	}
	o = outcome{result: "fail"}
	r.f.checkFinishProof(it, &bp, st, &o)
	if o.result != "fail" {
		t.Errorf("a fail stays a fail: %+v", o)
	}
}
