// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package subscription

import (
	_ "embed"
	"os"
	"path/filepath"

	"github.com/chasehammett/relay/internal/fileio"
)

// CodexSkill is the skill that teaches Codex to drive relay.
//
//go:embed codexskill/SKILL.md
var CodexSkill []byte

// InstallCodexSkill writes the skill where Codex finds a user's skills:
// $CODEX_HOME/skills/relay, by default ~/.codex/skills/relay.
func InstallCodexSkill() (string, error) {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(h, ".codex")
	}
	path := filepath.Join(home, "skills", "relay", "SKILL.md")
	return path, fileio.WriteAtomic(path, CodexSkill, 0o644)
}
