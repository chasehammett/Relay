// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A CLI that says its plan's limit is reached returns ErrPlanLimit with
// the CLI's own line, whether it exits non-zero or prints only that.
func TestPlanLimitIsRecognised(t *testing.T) {
	ctx := context.Background()
	for name, script := range map[string]string{
		"exit 1":       `echo "■ You've hit your usage limit. Upgrade to Pro or try again at Dec 30th, 2026 3:12 AM." >&2; exit 1`,
		"exit 0":       `echo "You've reached your usage limit. Upgrade your plan or add credits to continue, or try again after Dec 30, 03:12."`,
		"claude style": `echo "Claude usage limit reached. Your limit will reset at 3am." ; exit 1`,
	} {
		c := &CLI{ID: "codex-login", Command: []string{"sh", "-c", script}, Timeout: time.Minute}
		_, err := c.Run(ctx, Request{Dir: t.TempDir(), Prompt: "p"})
		if !errors.Is(err, ErrPlanLimit) || !strings.Contains(err.Error(), "try again") && !strings.Contains(err.Error(), "reset") {
			t.Errorf("%s: %v", name, err)
		}
		if Retryable(err) {
			t.Errorf("%s: a plan limit is not retried", name)
		}
	}
	normal := &CLI{ID: "x", Command: []string{"sh", "-c", "echo 'done: the usage limits page now lists plans'"}, Timeout: time.Minute}
	if _, err := normal.Run(ctx, Request{Dir: t.TempDir(), Prompt: "p"}); err != nil {
		t.Errorf("an answer that only mentions limits: %v", err)
	}
	long := &CLI{ID: "x", Command: []string{"sh", "-c", "printf 'You have hit your usage limit handling in billing.go; %0700d' 0"}, Timeout: time.Minute}
	if _, err := long.Run(ctx, Request{Dir: t.TempDir(), Prompt: "p"}); err != nil {
		t.Errorf("a long successful answer is an answer: %v", err)
	}
}
