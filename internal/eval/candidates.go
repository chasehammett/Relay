// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/workspace"
)

func archiveCandidates(dst, runDir string, outcomes []pipeline.Outcome) ([]workspace.Candidate, error) {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return nil, fmt.Errorf("archive held candidates: %w", err)
	}
	var saved []workspace.Candidate
	var archiveErr error
	for _, outcome := range outcomes {
		if outcome.Candidate == nil {
			continue
		}
		c := *outcome.Candidate
		patch, err := copyCandidatePatch(dst, filepath.Join(runDir, c.Patch))
		if err != nil {
			archiveErr = errors.Join(archiveErr, fmt.Errorf("archive held candidate: %w", err))
			continue
		}
		c.Patch = patch
		saved = append(saved, c)
	}
	return saved, archiveErr
}

func copyCandidatePatch(dst, path string) (string, error) {
	src, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	f, err := os.CreateTemp(dst, "candidate-*.patch")
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(f, src)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
