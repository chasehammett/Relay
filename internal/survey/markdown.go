// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"fmt"
	"strings"
)

// Markdown is the survey for a person: checks, goals, what needs a person,
// then findings (at most max of them; 0 means all).
func (s *Survey) Markdown(max int) string {
	var b strings.Builder
	commit := s.Commit
	if len(commit) > 12 {
		commit = commit[:12]
	}
	fmt.Fprintf(&b, "# Survey of %s at %s\n\n", s.Root, commit)
	if len(s.Stacks) > 0 {
		fmt.Fprintf(&b, "Built with %s.", strings.Join(s.Stacks, ", "))
	}
	fmt.Fprintf(&b, " %d finding(s).", len(s.Findings))
	if s.CostUSD > 0 {
		fmt.Fprintf(&b, " Planner cost $%.4f.", s.CostUSD)
	}
	b.WriteString("\n")
	if len(s.Checks) > 0 {
		b.WriteString("\n## Checks\n\n")
		for _, c := range s.Checks {
			status := "pass"
			if c.TimedOut {
				status = "did not finish"
			} else if !c.Passed {
				status = "FAIL"
				if n := len(c.Failing); n > 0 {
					status = fmt.Sprintf("FAIL, %d test(s)", n)
				}
			}
			fmt.Fprintf(&b, "- %s: %s (%.0fs) `%s`\n", c.Name, status, c.Seconds, c.Command)
		}
	}
	if len(s.Goals) > 0 {
		b.WriteString("\n## Goals\n\n")
		for i, g := range s.Goals {
			fmt.Fprintf(&b, "%d. **%s** (%s, %s)", i+1, g.Title, g.Route, g.Size)
			if g.Check != "" {
				fmt.Fprintf(&b, ", done when `%s` passes", g.Check)
			}
			fmt.Fprintf(&b, "\n   `relay run -route %s -goal-file goal-%d.md`\n", g.Route, i+1)
		}
	}
	if len(s.Human) > 0 {
		b.WriteString("\n## Needs a person\n\n")
		for _, h := range s.Human {
			fmt.Fprintf(&b, "- %s\n", h)
		}
	}
	b.WriteString("\n## Findings\n\n")
	for i, f := range s.Findings {
		if max > 0 && i == max {
			fmt.Fprintf(&b, "- ... and %d more in SURVEY.md\n", len(s.Findings)-max)
			break
		}
		fmt.Fprintf(&b, "- [%s] %s", f.Kind, f.Title)
		if f.Where != "" && f.Kind != KindCheck {
			fmt.Fprintf(&b, " (%s)", f.Where)
		}
		b.WriteString("\n")
	}
	return b.String()
}
