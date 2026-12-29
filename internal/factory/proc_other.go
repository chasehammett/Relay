// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package factory

// processAlive cannot check cheaply here, so a stale lock is assumed live;
// delete .git/relay/factory/lock by hand after a crash.
func processAlive(int) bool { return true }
