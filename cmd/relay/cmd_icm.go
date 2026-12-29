// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay icm: check a repository against ICM's walk test, and write the
// pointer files that lead every agent to AGENTS.md.

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/chasehammett/relay/internal/icm"
)

const icmUsage = `usage: relay icm check    [-C dir]   walk the repository as ICM: entry file, pointers, contracts, links
       relay icm pointers [-C dir]   write CLAUDE.md, GEMINI.md and the Copilot, Cursor and Windsurf files that point at AGENTS.md`

func cmdICM(args []string) error {
	if len(args) == 0 {
		return errors.New(icmUsage)
	}
	fs := flag.NewFlagSet("icm "+args[0], flag.ExitOnError)
	dir := fs.String("C", ".", "repository")
	_ = fs.Parse(args[1:])
	switch args[0] {
	case "check":
		problems := icm.Check(*dir)
		if len(problems) == 0 {
			fmt.Println("ICM walk test passes: the entry file routes, pointers point, every contract has Inputs, Process, Outputs and Check, and links resolve.")
			return nil
		}
		fmt.Fprintln(os.Stderr, strings.Join(problems, "\n"))
		return fmt.Errorf("%d ICM problem(s)", len(problems))
	case "pointers":
		wrote, err := icm.WritePointers(*dir)
		for _, p := range wrote {
			fmt.Println("wrote", p)
		}
		if err == nil && len(wrote) == 0 {
			fmt.Println("every pointer file already exists")
		}
		return err
	}
	return errors.New(icmUsage)
}
