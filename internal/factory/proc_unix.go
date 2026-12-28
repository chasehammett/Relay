// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package factory

import "syscall"

func processAlive(pid int) bool { return syscall.Kill(pid, 0) == nil }
