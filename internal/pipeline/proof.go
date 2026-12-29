// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// No proof, no merge: the run's proof command (usually the full test suite)
// shows the merged change working, and its report reaches the verifier.

package pipeline

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/chasehammett/relay/internal/proof"
	"github.com/chasehammett/relay/internal/team"
)

// prove runs the config's proof command on the merged result, once the
// gates pass, and returns the evidence for the verifier and why it is not
// proof ("" when it is, or when no proof is required).
func (p *Pipeline) prove(ctx context.Context, rep *Report, round int, gatesOK bool) (string, string) {
	spec := p.Cfg.Proof
	if spec == nil {
		return "", ""
	}
	if !gatesOK {
		rep.Proof = nil
		if spec.Required {
			return "", "the gates failed, so the proof command was not run"
		}
		return "", ""
	}
	p.logf("round %d: proving it works: %s", round, spec.Run)
	pr := proof.Collect(ctx, proof.Spec{Run: spec.Run, Required: spec.Required, Env: spec.Env, Expect: spec.Expect,
		Timeout: time.Duration(spec.TimeoutMinutes) * time.Minute},
		p.Repo.IntegDir, filepath.Join(p.Repo.RunDir(), "proof", fmt.Sprintf("round-%d", round)))
	rep.Proof = &pr
	missing := pr.Missing()
	if p.board != nil {
		text := fmt.Sprintf("round %d: %d evidence file(s) from %s", round, len(pr.Evidence()), spec.Run)
		if missing != "" {
			text = fmt.Sprintf("round %d: no proof yet: %s", round, missing)
		}
		who := p.name("verifier", "the verifier: judges the merged result with its proof")
		_ = p.board.Post(team.Message{From: who, Kind: team.KindProof, Text: text, Files: pr.Evidence()})
	}
	if missing != "" {
		p.logf("round %d: %s", round, missing)
	}
	if !spec.Required {
		missing = ""
	}
	return pr.Summary(8000), missing
}
