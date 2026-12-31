// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"sync"
)

// Lazy is an agent built the first time it runs. Fallback candidates are
// lazy, so listing one costs nothing: a local model is not started, and an
// agent whose key is missing simply fails when its turn comes, which moves
// the call on to the next candidate.
type Lazy struct {
	ID    string
	Build func() (Agent, error)

	once  sync.Once
	built Agent
	err   error
}

// Name is the agent's config name.
func (l *Lazy) Name() string { return l.ID }

// Run builds the agent on first use and runs it.
func (l *Lazy) Run(ctx context.Context, req Request) (Result, error) {
	l.once.Do(func() { l.built, l.err = l.Build() })
	if l.err != nil {
		return Result{Agent: l.ID}, l.err
	}
	return l.built.Run(ctx, req)
}

// Unwrap is the built agent, or nil before the first run.
func (l *Lazy) Unwrap() Agent { return l.built }
