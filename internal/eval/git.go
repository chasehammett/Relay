// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"

	"github.com/chasehammett/relay/internal/workspace"
)

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return workspace.Git(ctx, workspace.GitCmd{Dir: dir}, args...)
}
