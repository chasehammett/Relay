// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"regexp"
	"strings"
)

var proofFile = regexp.MustCompile(`^(?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*\.(?:mjs|json)$`)
var proofMarker = regexp.MustCompile(`^[A-Z][A-Z0-9_]{7,79}$`)

func (s Stage) validateTestProof() error {
	if s.Kind != StageGate || s.Run != "" || s.MinCoverage != 0 || len(s.Env) != 0 || s.Agent != "" || len(s.Cascade) != 0 {
		return fmt.Errorf("test_proof is an offline gate and cannot use a shell command, environment, coverage or an agent")
	}
	p := s.TestProof
	if !p.validInputs() {
		return fmt.Errorf("test_proof needs a .test.mjs file, 1 to 1000 tests, up to eleven dependencies and an exact uppercase assertion marker")
	}
	seen := map[string]bool{p.Test: true}
	for _, file := range p.Files {
		if !proofFile.MatchString(file) || seen[file] {
			return fmt.Errorf("invalid or duplicate test_proof file %q", file)
		}
		seen[file] = true
	}
	return nil
}

func (p TestProof) validInputs() bool {
	return proofFile.MatchString(p.Test) && strings.HasSuffix(p.Test, ".test.mjs") &&
		p.ExpectedTests >= 1 && p.ExpectedTests <= 1000 && proofMarker.MatchString(p.ExpectedFailure) && len(p.Files) <= 11
}

func (f *Factory) validateTestProofOrder() error {
	proof := f.TestProofIndex()
	if proof < 0 {
		return nil
	}
	for i, stage := range f.Stages {
		switch {
		case i != proof && stage.TestProof != nil:
			return fmt.Errorf("the Line supports one required test-proof gate")
		case i < proof && stage.Kind == StagePublish:
			return fmt.Errorf("the test-proof gate must precede publishing")
		case i > proof && stage.Kind == StageRelay:
			return fmt.Errorf("build stations must precede the test-proof gate")
		}
	}
	return nil
}

// TestProofIndex returns the position of the required gate, or -1.
func (f *Factory) TestProofIndex() int {
	for i, stage := range f.Stages {
		if stage.TestProof != nil {
			return i
		}
	}
	return -1
}
