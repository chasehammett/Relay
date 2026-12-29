// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"fmt"
	"sort"
	"strings"
)

// scoreQualified keeps the records whose case is qualified and writes the
// report's case section: how many cases qualified, and each excluded case
// with its verdict and first reason.
func scoreQualified(recs []Record, cases map[string]*Case) ([]Record, string) {
	ids := map[string]bool{}
	for _, r := range recs {
		ids[r.InstanceID] = true
	}
	var sorted []string
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Strings(sorted)

	var excluded []caseRow
	counts := map[string]int{}
	keep := map[string]bool{}
	for _, id := range sorted {
		r := classifyCase(id, cases[id])
		counts[r.verdict]++
		if r.verdict == Qualified {
			keep[id] = true
		} else {
			excluded = append(excluded, r)
		}
	}
	var scored []Record
	dropped := 0
	for _, r := range recs {
		if keep[r.InstanceID] {
			scored = append(scored, r)
		} else {
			dropped++
		}
	}

	var b strings.Builder
	b.WriteString("## Case quality\n\n")
	fmt.Fprintf(&b, "%d of %d cases are qualified and scored", counts[Qualified], len(sorted))
	var parts []string
	for _, v := range []string{Rejected, Inconclusive, "not qualified"} {
		if counts[v] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[v], v))
		}
	}
	if len(parts) > 0 {
		fmt.Fprintf(&b, "; %s. %d attempt(s) on those cases are left out of every number below, so a broken case never counts against a solver", strings.Join(parts, ", "), dropped)
	}
	b.WriteString(".\n\n")
	if len(excluded) > 0 {
		b.WriteString("| case | verdict | why |\n|---|---|---|\n")
		for _, r := range excluded {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", r.id, r.verdict, strings.ReplaceAll(clipLine2(r.why, 160), "|", "\\|"))
		}
		b.WriteString("\n")
	}
	return scored, b.String()
}

type caseRow struct{ id, verdict, why string }

// classifyCase is a case's effective verdict and, if it is not scored, why.
func classifyCase(id string, c *Case) caseRow {
	if c == nil || c.Qualification == nil {
		return caseRow{id, "not qualified", "no qualification on file; run relay qualify"}
	}
	v := c.Effective()
	why := "reviewer verdict"
	if len(c.Qualification.Reasons) > 0 {
		f := c.Qualification.Reasons[0]
		why = f.Code + ": " + f.Detail
	}
	if v != c.Qualification.Verdict {
		why = fmt.Sprintf("reviewer overrode %s: %s", c.Qualification.Verdict, lastReview(c))
	}
	return caseRow{id, v, why}
}

func lastReview(c *Case) string {
	if len(c.Reviews) == 0 {
		return ""
	}
	r := c.Reviews[len(c.Reviews)-1]
	return r.Reviewer + ", " + r.Note
}

func clipLine2(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
