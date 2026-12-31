// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package localmodels

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func launch(p Profile, logDir string) (Running, error) {
	argv := p.CommandLine()
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return Running{}, err
	}
	logPath := filepath.Join(logDir, p.Name+".log")
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Running{}, err
	}
	defer func() { _ = lf.Close() }()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = lf, lf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // its own group: relay exiting or Ctrl-C does not stop it
	if err := cmd.Start(); err != nil {
		return Running{}, err
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }() // reap it if relay outlives it
	return Running{PID: pid, Port: p.Port, Started: time.Now().UTC(), Log: logPath, Command: argv}, nil
}

// terminate sends SIGTERM to a server's process group, then SIGKILL after
// ten seconds.
func terminate(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	for i := 0; i < 100 && alive(pid); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if alive(pid) {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
}

// alive reports whether a process exists (signal 0 checks without sending
// anything). A zombie counts as gone.
func alive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}
