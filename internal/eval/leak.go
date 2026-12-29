// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"fmt"
	"regexp"
	"strings"
)

// minLeakLine is how long a code line must be before its appearance in the
// task text counts as a leak; shorter lines ("return nil") match by chance.
const minLeakLine = 30

var (
	identLike = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	quoted    = regexp.MustCompile("[\"'`]([^\"'`\n]{8,})[\"'`]")
)

// LeakFindings reports where the task text a solver sees gives away what
// only the grader should know: the names of hidden tests the commit added,
// lines of their assertions, the paths of new hidden test files, or lines of
// the gold fix. A leaked task measures copying, not solving.
func LeakFindings(in *Instance) []Finding {
	stmt := strings.ToLower(in.ProblemStatement)
	if strings.TrimSpace(stmt) == "" {
		return nil
	}
	var out []Finding
	seen := map[string]bool{}
	leak := func(detail string) {
		if !seen[detail] {
			seen[detail] = true
			out = append(out, Finding{Code: CodeStatementLeak, Detail: detail})
		}
	}
	added, context := patchLines(in.TestPatch)
	for _, name := range hiddenTestNames(in, added, context) {
		if strings.Contains(stmt, strings.ToLower(name)) {
			leak(fmt.Sprintf("the task text names hidden test %q", name))
		}
	}
	for _, p := range newFiles(in.TestPatch) {
		if strings.Contains(stmt, strings.ToLower(p)) {
			leak(fmt.Sprintf("the task text names hidden test file %q", p))
		}
	}
	for _, l := range added {
		if len(l) >= minLeakLine && strings.Contains(stmt, strings.ToLower(l)) {
			leak(fmt.Sprintf("the task text contains a line of the hidden tests: %q", clipLine(l)))
		}
	}
	goldAdded, _ := patchLines(in.Patch)
	for _, l := range goldAdded {
		if len(l) >= minLeakLine && strings.Contains(stmt, strings.ToLower(l)) {
			leak(fmt.Sprintf("the task text contains a line of the gold fix: %q", clipLine(l)))
		}
	}
	return out
}

// hiddenTestNames are the FAIL_TO_PASS tests the hidden patch introduced, by
// the name a person would write: Go's TestName, Python's test_name, or the
// quoted title of a Vitest or Jest case. Tests that already existed at the
// base commit are visible to solvers anyway, so naming them is no leak.
func hiddenTestNames(in *Instance, added, context []string) []string {
	newFile := map[string]bool{}
	for _, p := range newFiles(in.TestPatch) {
		newFile[p] = true
	}
	var titles []string
	for _, l := range added {
		for _, m := range quoted.FindAllStringSubmatch(l, -1) {
			titles = append(titles, m[1])
		}
	}
	var out []string
	for _, id := range in.FailToPass {
		file, short := id, id
		if i := strings.LastIndex(id, "::"); i >= 0 {
			file, short = id[:i], id[i+2:]
		}
		if in.parser() == ParserGoTest {
			short, _, _ = strings.Cut(short, "/")
		}
		switch {
		case identLike.MatchString(short):
			if len(short) >= 6 && (newFile[file] || (containsWord(added, short) && !containsWord(context, short))) {
				out = append(out, short)
			}
		default: // a spaced title: match the quoted string it was written as
			for _, t := range titles {
				if strings.HasSuffix(short, t) && !containsWord(context, t) {
					out = append(out, t)
					break
				}
			}
		}
	}
	return out
}

// patchLines returns a patch's added lines and its context and removed
// lines, trimmed, without diff markers or file headers.
func patchLines(patch string) (added, context []string) {
	for _, l := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			if t := strings.TrimSpace(l[1:]); t != "" {
				added = append(added, t)
			}
		case strings.HasPrefix(l, " "), strings.HasPrefix(l, "-"):
			if t := strings.TrimSpace(l[1:]); t != "" {
				context = append(context, t)
			}
		}
	}
	return added, context
}

// newFiles lists the files a patch creates.
func newFiles(patch string) []string {
	var out []string
	for _, fp := range SplitPatch(patch) {
		if strings.Contains(fp.Text, "\nnew file mode") {
			out = append(out, fp.Path)
		}
	}
	return out
}

func containsWord(lines []string, w string) bool {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(w) + `\b`)
	for _, l := range lines {
		if re.MatchString(l) {
			return true
		}
	}
	return false
}

func clipLine(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}
