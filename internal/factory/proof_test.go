// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/config"
)

// A proof station passes only with evidence, and keeps it on the item.
func TestProofStation(t *testing.T) {
	bp := config.Factory{Stages: []config.Stage{
		{Name: "build", Kind: config.StageRelay, Cascade: []string{"w"}},
		{Name: "prove", Kind: config.StageGate, Proof: true, OnFail: "build", MaxRework: 1, Run: `if [ -f proof-ready ]; then printf PNG > "$RELAY_PROOF_DIR/home.png"; echo ok > "$RELAY_PROOF_DIR/run.log"; fi`},
		{Name: "ship", Kind: config.StageHuman},
	}}
	r := newRig(t, bp, map[string]*scripted{})
	it, _ := r.f.Add("Ship the page", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(it.ID)
	if got.Stage == "ship" || len(got.Proof) != 0 {
		t.Fatalf("no evidence, no pass: %s at %s, proof %v", got.Status, got.Stage, got.Proof)
	}
	if h := got.History; !strings.Contains(h[1].Summary, "wrote no evidence") {
		t.Fatalf("the station says why: %+v", h[1])
	}

	os.WriteFile(filepath.Join(r.repo, "proof-ready"), []byte("1"), 0o600)
	run(t, r.repo, "git", "add", ".")
	run(t, r.repo, "git", "commit", "-q", "-m", "ready")
	it2, _ := r.f.Add("Ship the page again", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ = r.f.Store.Get(it2.ID)
	if got.Stage != "ship" || len(got.Proof) != 1 {
		t.Fatalf("with evidence the item reaches ship: %s at %s (%s)", got.Status, got.Stage, got.Reason)
	}
	p := got.Proof[0]
	if strings.Join(p.Files, ",") != "home.png,run.log" || strings.Join(p.Images, ",") != "home.png" {
		t.Fatalf("proof record: %+v", p)
	}
	if _, err := os.Stat(filepath.Join(r.f.Store.ProofDir(it2.ID, p.Name()), "home.png")); err != nil {
		t.Fatal(err)
	}
}
