// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package offline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Run invokes the bundled Node verifier with only the controller's local runtime environment.
func Run(ctx context.Context, input any) (json.RawMessage, error) {
	node := nodePath()
	if node == "" {
		return nil, errors.New("verification requires Node.js 24.4 or newer in the standard macOS or system PATH")
	}
	dir, err := os.MkdirTemp("", "relay-line-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.CopyFS(dir, Files); err != nil {
		return nil, err
	}
	body, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, filepath.Join(dir, "src", "line.mjs"))
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + controllerPath, "TMPDIR=" + os.TempDir()}
	cmd.Stdin = bytes.NewReader(body)
	out, err := cmd.Output()
	if err != nil {
		var message struct{ Error string }
		if json.Unmarshal(out, &message) == nil && message.Error != "" {
			return nil, errors.New(message.Error)
		}
		return nil, fmt.Errorf("verification controller could not complete: %w", err)
	}
	return json.RawMessage(out), nil
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

const controllerPath = "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"

func nodePath() string {
	for _, dir := range filepath.SplitList(controllerPath) {
		if candidate := filepath.Join(dir, "node"); isExecutable(candidate) {
			return candidate
		}
	}
	return ""
}

// Available reports whether a controller Node executable is installed.
func Available() bool { return nodePath() != "" }
