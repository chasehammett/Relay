// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/proof"
	"github.com/chasehammett/relay/internal/team"
)

// Proof is the evidence one visit to a proof station left: files in the
// item's proof/<stage>-<visit>/ directory, which the panel shows.
type Proof struct {
	Stage  string    `json:"stage"`
	Visit  int       `json:"visit"`
	Time   time.Time `json:"time"`
	Files  []string  `json:"files"`
	Images []string  `json:"images,omitempty"`
}

// Name is the proof's directory under the item's proof/ folder.
func (p Proof) Name() string { return fmt.Sprintf("%s-%d", p.Stage, p.Visit) }

// judgeProof fails a passing proof station that left no evidence, and
// records what it left. No proof, no pass.
func (f *Foreman) judgeProof(o *outcome, it *Item, st config.Stage, visit int, dir string) {
	pr := proof.Proof{Command: st.Run, OK: true, Dir: dir, Files: proof.Files(dir)}
	if why := pr.Missing(); why != "" {
		o.result, o.summary = "fail", why
		_ = os.RemoveAll(dir)
		return
	}
	o.proof = &Proof{Stage: st.Name, Visit: visit, Time: time.Now(), Files: pr.Evidence(), Images: pr.Images()}
	o.summary = fmt.Sprintf("exit 0; %d evidence file(s): %s", len(pr.Evidence()), strings.Join(first(pr.Evidence(), 5), ", "))
	if b := f.floorBoard(); b != nil {
		cfg := f.config()
		who, err := b.Join(st.Name+"#"+it.ID, fmt.Sprintf("the %s station on %s (%s)", st.Name, it.ID, it.Title), team.Pool(cfg.Team.Names, cfg.Team.Advisors))
		if err == nil {
			_ = b.Post(team.Message{From: who, Kind: team.KindProof, Text: o.summary, Files: first(pr.Evidence(), 10)})
		}
	}
}

func first(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ProofDir is where an item's proof for one station visit is kept.
func (s *Store) ProofDir(id, name string) string {
	return filepath.Join(s.ItemDir(id), "proof", name)
}
