// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/workspace"
)

func TestRequiredOfflineProofBlocksStaleApproval(t *testing.T) {
	if os.Getenv("RELAY_VERIFY_WORKER_TEST") != "1" {
		t.Skip("requires the dedicated local offline worker")
	}
	ts, f, _ := setup(t, "")
	repo := f.Repo
	commit := func(message string) {
		git(t, repo, "add", "cents.mjs", "proof.test.mjs")
		git(t, repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-qm", message)
	}
	write := func(file, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("proof.test.mjs", "import assert from 'node:assert/strict';\nimport test from 'node:test';\nimport { cents } from './cents.mjs';\ntest('cents regression', () => assert.equal(cents(0.29), 29, 'RELAY_CENTS_29'));\n")
	write("cents.mjs", "export const cents = value => Math.trunc(value * 100);\n")
	commit("base")
	base, err := workspace.Resolve(t.Context(), repo, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	write("cents.mjs", "export const cents = value => Math.round(value * 100);\n")
	commit("fix")
	git(t, repo, "branch", "relay/proof/integration")
	current, _ := f.Config()
	cfg := *current
	cfg.Factory = &config.Factory{Stages: []config.Stage{
		{Name: "proof", Kind: config.StageGate, TestProof: &config.TestProof{
			Test: "proof.test.mjs", Files: []string{"cents.mjs"}, ExpectedTests: 1, ExpectedFailure: "RELAY_CENTS_29",
		}},
		{Name: "ship", Kind: config.StageHuman},
	}}
	if err := f.SetConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	f.Stop("seed the disposable item")
	it, err := f.Store.Add("Proof fixture", "", "proof")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Store.Update(it.ID, func(item *factory.Item) error {
		item.Base, item.Branch = base, "relay/proof/integration"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.Start()
	waitFor(t, func() bool {
		x, _ := f.Store.Get(it.ID)
		return x.Status == factory.Waiting || x.Status == factory.Failed
	})
	got, _ := f.Store.Get(it.ID)
	if got.Status != factory.Waiting || got.Stage != "ship" || got.History[0].Receipt == nil ||
		!strings.Contains(got.History[0].Summary, "Base failed with RELAY_CENTS_29; all 1 checks passed") {
		t.Fatalf("proof did not pass the actual worker: %+v", got)
	}
	if _, err := f.HandoffRef(t.Context(), got); err != nil {
		t.Fatal(err)
	}

	write("cents.mjs", "export const cents = value => 0;\n")
	commit("advance the branch after verification")
	git(t, repo, "branch", "-f", "relay/proof/integration")
	code, reply := do(t, ts, "", http.MethodPost, "/api/items/"+it.ID+"/approve", "{}")
	if code != http.StatusConflict || !strings.Contains(reply["error"].(string), "proof is stale") {
		t.Fatalf("approval was not held: %d %v", code, reply)
	}
	if _, err := f.HandoffRef(t.Context(), got); err == nil {
		t.Fatal("stale proof authorized handoff")
	}
}
