// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The sandbox: commands that run code an agent wrote (gates, proof, check
// stations, run_command) can run inside bubblewrap on Linux. The machine is
// read-only except the checkout, a private /tmp and the build caches; the
// places your keys and logins live are hidden; and the network is off unless
// the config allows it. Without a sandbox those commands still get a
// scrubbed environment (ShellEnvironment), but they could read ~/.ssh.

package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
)

// Sandbox is how commands on agent-written code are confined.
type Sandbox struct {
	Kind    string   // "bwrap"; empty: none
	Network bool     // let commands reach the network
	Hide    []string // extra paths to hide, absolute or under the home folder
	Write   []string // extra paths commands may write, besides the checkout
}

var sandbox atomic.Pointer[Sandbox]

// SetSandbox confines every command that runs agent-written code from now
// on; nil turns the sandbox off. relay sets it from the config.
func SetSandbox(s *Sandbox) {
	if s != nil && s.Kind == "" {
		s = nil
	}
	sandbox.Store(s)
}

// HiddenByDefault are the places under the home folder a sandboxed command
// cannot see: SSH and cloud keys, git and package-registry credentials,
// coding agents' logins and relay's own trust records.
var HiddenByDefault = []string{".ssh", ".aws", ".azure", ".config/gcloud", ".config/gh", ".gnupg", ".kube", ".docker",
	".netrc", ".git-credentials", ".npmrc", ".pypirc", ".claude", ".claude.json", ".codex", ".config/relay", ".config/glab-cli"}

// WritableByDefault are the build caches under the home folder a sandboxed
// command may still write, so a build does not start cold every time.
var WritableByDefault = []string{".cache", "go", ".npm", ".cargo/registry", ".m2", ".gradle/caches"}

// sandboxArgs is the bwrap command line that runs argv in dir.
func (s *Sandbox) args(dir string, argv []string) ([]string, error) {
	bin, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, errors.New("sandbox: bubblewrap (bwrap) is not installed; install it or remove \"sandbox\" from relay.json")
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	under := func(p string) string {
		if filepath.IsAbs(p) || home == "" {
			return p
		}
		return filepath.Join(home, p)
	}
	a := []string{bin, "--die-with-parent", "--new-session", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp"}
	for _, w := range append(append([]string(nil), WritableByDefault...), s.Write...) {
		if p := under(w); exists(p) {
			a = append(a, "--bind", p, p)
		}
	}
	a = append(a, "--bind", dir, dir)
	for _, h := range append(append([]string(nil), HiddenByDefault...), s.Hide...) {
		p := under(h)
		fi, err := os.Lstat(p)
		switch {
		case err != nil:
		case fi.IsDir():
			a = append(a, "--tmpfs", p)
		default:
			a = append(a, "--ro-bind", "/dev/null", p)
		}
	}
	if !s.Network {
		a = append(a, "--unshare-net")
	}
	return append(append(a, "--chdir", dir, "--"), argv...), nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// command builds the command for argv in dir, inside the sandbox when one
// is set. A sandbox that cannot start is an error, never a silent bypass.
func command(ctx context.Context, dir string, argv []string) (*exec.Cmd, error) {
	if s := sandbox.Load(); s != nil {
		if s.Kind != "bwrap" {
			return nil, fmt.Errorf("sandbox: unknown kind %q", s.Kind)
		}
		wrapped, err := s.args(dir, argv)
		if err != nil {
			return nil, err
		}
		argv = wrapped
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	return cmd, nil
}

// sandboxed is a shell command line in dir, confined when a sandbox is set.
func sandboxed(ctx context.Context, dir, line string) (*exec.Cmd, error) {
	return command(ctx, dir, []string{"sh", "-c", line})
}
