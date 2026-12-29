// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// RunSetup runs an instance's setup command in a checkout. It is how a
// checkout of a JavaScript repository gets its dependencies without an
// install per commit: link one node_modules in, and list it in the
// checkout's git exclude so it is never part of a patch.
func RunSetup(ctx context.Context, dir, repo, setup string) error {
	if strings.TrimSpace(setup) == "" {
		return nil
	}
	c := exec.CommandContext(ctx, "sh", "-c", setup)
	c.Dir = dir
	c.Env = append(os.Environ(), "RELAY_EVAL_REPO="+repo)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("setup %q: %v: %s", setup, err, tail(string(out), 2000))
	}
	return nil
}
