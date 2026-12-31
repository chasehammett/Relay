// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package localmodels

import "errors"

// Starting and stopping servers is for macOS and Linux for now; on Windows
// relay still finds models and servers, and uses ones you start yourself.
func launch(Profile, string) (Running, error) {
	return Running{}, errors.New("relay starts model servers on macOS and Linux; on Windows, start it yourself and relay will use it")
}

func terminate(int) {}

func alive(int) bool { return false }
