// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package offline embeds the verifier shipped with Relay's Line.
package offline

import "embed"

//go:embed src
var Files embed.FS
