// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"fmt"
	"strings"
)

// GoldHunk is one hunk of a patch, and the patch without it.
type GoldHunk struct {
	Label   string // path:line of the hunk in the new file
	Without string // the whole patch minus this hunk
}

// GoldHunks splits a unified diff into hunks and, for each, builds the patch
// with that hunk left out. Binary file sections are kept whole and never
// probed. A file whose only hunk is dropped is dropped entirely.
func GoldHunks(patch string) []GoldHunk {
	type file struct {
		head   string
		hunks  []string
		labels []string
		binary bool
	}
	var files []file
	for _, fp := range SplitPatch(patch) {
		f := file{binary: strings.Contains(fp.Text, "GIT binary patch") || strings.Contains(fp.Text, "\nBinary files ")}
		var cur *strings.Builder
		for _, line := range strings.SplitAfter(fp.Text, "\n") {
			if strings.HasPrefix(line, "@@") && !f.binary {
				f.hunks = append(f.hunks, "")
				f.labels = append(f.labels, fmt.Sprintf("%s:%d", fp.Path, newStart(line)))
				cur = &strings.Builder{}
			}
			if cur == nil {
				f.head += line
				continue
			}
			cur.WriteString(line)
			f.hunks[len(f.hunks)-1] = cur.String()
		}
		files = append(files, f)
	}
	var out []GoldHunk
	for fi, f := range files {
		for hi := range f.hunks {
			var b strings.Builder
			for fj, g := range files {
				if fj != fi {
					b.WriteString(g.head)
					for _, h := range g.hunks {
						b.WriteString(h)
					}
					continue
				}
				if len(g.hunks) == 1 {
					continue // the file's only change: leave the file out
				}
				b.WriteString(g.head)
				for hj, h := range g.hunks {
					if hj != hi {
						b.WriteString(h)
					}
				}
			}
			out = append(out, GoldHunk{Label: f.labels[hi], Without: b.String()})
		}
	}
	return out
}

// newStart reads the new-file start line from "@@ -a,b +c,d @@".
func newStart(h string) int {
	i := strings.Index(h, " +")
	if i < 0 {
		return 0
	}
	var n int
	_, _ = fmt.Sscanf(h[i+2:], "%d", &n)
	return n
}
