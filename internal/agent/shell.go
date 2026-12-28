// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

// Shell runs a check's command in dir and returns its output. Checks run
// code an agent wrote, so the command sees a scrubbed environment plus the
// names in extraEnv. Whatever it started is stopped when it ends or ctx
// does, so a server left in the background cannot hold up the line.
func Shell(ctx context.Context, dir, command string, extraEnv []string) ([]byte, error) {
	return ShellWith(ctx, dir, command, extraEnv, nil)
}

// ShellWith is Shell that also sets the KEY=VALUE pairs in set, such as the
// directory a proof command writes its evidence to.
func ShellWith(ctx context.Context, dir, command string, extraEnv, set []string) ([]byte, error) {
	cmd, err := sandboxed(ctx, dir, command)
	if err != nil {
		return []byte(err.Error()), err
	}
	cmd.Env = append(ShellEnvironment(os.Environ(), extraEnv), set...)
	ownProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	stopGroup(cmd)
	if errors.Is(err, exec.ErrWaitDelay) { // it passed, but a child kept its output open
		err = nil
	}
	return out, err
}
