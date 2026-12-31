// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"testing"
)

func TestLazyBuildsOnFirstRun(t *testing.T) {
	builds := 0
	l := &Lazy{ID: "dory", Build: func() (Agent, error) {
		builds++
		return &Func{ID: "dory", F: func(context.Context, Request) (Result, error) { return Result{Output: "ok"}, nil }}, nil
	}}
	if l.Name() != "dory" || builds != 0 || l.Unwrap() != nil {
		t.Fatal("listing a lazy agent must not build it")
	}
	for i := 0; i < 2; i++ {
		if res, err := l.Run(context.Background(), Request{}); err != nil || res.Output != "ok" {
			t.Fatalf("run: %v %q", err, res.Output)
		}
	}
	if builds != 1 || l.Unwrap() == nil {
		t.Errorf("built %d times", builds)
	}
	bad := &Lazy{ID: "gemini", Build: func() (Agent, error) { return nil, errors.New("GEMINI_API_KEY is not set") }}
	if res, err := bad.Run(context.Background(), Request{}); err == nil || res.Agent != "gemini" {
		t.Errorf("a failed build is the run's error: %v", err)
	}
}
