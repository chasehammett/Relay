// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Evidence-grounded verdicts. The verifier judges the merged integration
// state requirement by requirement and cites evidence for each judgement.
// Relay then checks every citation itself, against things the pipeline
// recorded and the agents could not write: gate results, task outcomes, the
// lines the merged diff changed, and proof files with their digests. A
// judgement whose evidence does not check out becomes "unverified", whichever
// way the verifier leaned. A model's assertion, a worker's completion message,
// a test that never ran, or a gate that failed cannot establish success, and
// a rejection with nothing behind it is not a finding.

package pipeline

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/chasehammett/relay/internal/gates"
	"github.com/chasehammett/relay/internal/proof"
)

// Requirement statuses in a verdict.
const (
	Satisfied  = "satisfied"
	Violated   = "violated"
	Unverified = "unverified"
)

// Evidence modes (config verifier_evidence).
const (
	EvidenceLenient = ""       // satisfied needs a changed line and any passing check
	EvidenceStrict  = "strict" // satisfied needs a changed line and a named test or artifact, and a verdict with no requirements cannot pass
)

// Evidence is one citation, as the verifier wrote it and as relay found it.
type Evidence struct {
	Ref    string `json:"ref"` // gate:<name> test:<name> task:<id> file:<path>:<line>[-<line>] artifact:<path>
	Kind   string `json:"kind"`
	Valid  bool   `json:"valid"`
	Note   string `json:"note,omitempty"`   // what relay found, or why the citation failed
	Digest string `json:"digest,omitempty"` // for artifacts: the file's sha256 when judged
	// support: what the citation can show. "changed" (a line the merged diff
	// changed), "pass" (a check that ran and passed), "fail" (a check or task
	// that failed), "context" (an existing, unchanged line).
	Support string `json:"support,omitempty"`
}

// RequirementFinding is the verifier's judgement of one requirement, after
// relay checked its evidence.
type RequirementFinding struct {
	ID         string     `json:"id"`
	Text       string     `json:"text"`
	Status     string     `json:"status"`            // after checking
	Claimed    string     `json:"claimed,omitempty"` // what the verifier said, when relay changed it
	Evidence   []Evidence `json:"evidence,omitempty"`
	Confidence float64    `json:"confidence,omitempty"`
	Missing    string     `json:"missing,omitempty"` // evidence that would settle it
	Why        string     `json:"why,omitempty"`     // why relay changed the status
}

// wireFinding is a finding as the verifier writes it.
type wireFinding struct {
	ID         string   `json:"id"`
	Text       string   `json:"text"`
	Status     string   `json:"status"`
	Evidence   []string `json:"evidence"`
	Confidence float64  `json:"confidence"`
	Missing    string   `json:"missing"`
}

// catalog is what a citation may point at, gathered by the pipeline.
type catalog struct {
	dir       string                  // integration checkout
	commit    string                  // the integration commit judged
	gates     map[string]gates.Result // by name
	gateOrder []string
	tasks     map[string]string       // task id -> status
	changed   map[string]map[int]bool // path -> new-side lines the diff added
	artifacts map[string]string       // proof file -> digest
	expected  []string                // expected proof evidence that is missing
	goalIDs   []string                // requirement ids the goal itself declares
}

var goalReq = regexp.MustCompile(`(?m)^\s*[-*]?\s*\**(R\d+)\**\s*[:.)]`)

func newCatalog(dir, commit string, gres []gates.Result, pr *proof.Proof, diff string, outs []Outcome, goal string) *catalog {
	c := &catalog{dir: dir, commit: commit, gates: map[string]gates.Result{}, tasks: map[string]string{},
		changed: changedLines(diff), artifacts: map[string]string{}}
	for _, g := range gres {
		c.gates[g.Name] = g
		c.gateOrder = append(c.gateOrder, g.Name)
	}
	for _, o := range outs {
		c.tasks[o.Task.ID] = o.Status // later rounds overwrite earlier ones
	}
	if pr != nil {
		for f, d := range pr.Digests {
			if f != "output.txt" {
				c.artifacts[f] = d
			}
		}
		c.expected = pr.MissingExpected()
	}
	for _, m := range goalReq.FindAllStringSubmatch(goal, -1) {
		if !containsStr(c.goalIDs, m[1]) {
			c.goalIDs = append(c.goalIDs, m[1])
		}
	}
	return c
}

// prompt lists what the verifier may cite.
func (c *catalog) prompt() string {
	var b strings.Builder
	b.WriteString("\nEVIDENCE YOU MAY CITE (recorded by the pipeline, not by agents). Cite with these exact forms:\n")
	for _, n := range c.gateOrder {
		fmt.Fprintf(&b, "- gate:%s  (%s)\n", n, passWord(c.gates[n].Passed))
	}
	ids := make([]string, 0, len(c.tasks))
	for id := range c.tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		fmt.Fprintf(&b, "- task:%s  (%s)\n", id, c.tasks[id])
	}
	files := make([]string, 0, len(c.changed))
	for f := range c.changed {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		fmt.Fprintf(&b, "- file:%s:<line>  (changed lines %s)\n", f, lineRanges(c.changed[f]))
	}
	arts := make([]string, 0, len(c.artifacts))
	for f := range c.artifacts {
		arts = append(arts, f)
	}
	sort.Strings(arts)
	for _, f := range arts {
		fmt.Fprintf(&b, "- artifact:%s\n", f)
	}
	for _, f := range c.expected {
		fmt.Fprintf(&b, "- EXPECTED ARTIFACT MISSING: %s\n", f)
	}
	b.WriteString("- test:<name>  (a test whose name appears in a gate's output; a test that did not run cannot be cited)\n")
	b.WriteString("- file:<path>:<line> may also point at an unchanged line of the merged code\n")
	if len(c.goalIDs) > 0 {
		fmt.Fprintf(&b, "The goal numbers its requirements: judge each of %s by that id.\n", strings.Join(c.goalIDs, ", "))
	}
	return b.String()
}

func passWord(ok bool) string {
	if ok {
		return "passed"
	}
	return "FAILED"
}

var lineRef = regexp.MustCompile(`^(.+):(\d+)(?:-(\d+))?$`)

// resolve checks one citation against the catalog.
func (c *catalog) resolve(ref string) Evidence {
	ref = strings.TrimSpace(ref)
	kind, rest, _ := strings.Cut(ref, ":")
	e := Evidence{Ref: ref, Kind: kind}
	switch kind {
	case "gate":
		c.resolveGate(&e, rest)
	case "test":
		c.resolveTest(&e, rest)
	case "task":
		c.resolveTask(&e, rest)
	case "artifact":
		c.resolveArtifact(&e, rest)
	case "file":
		c.resolveFile(&e, rest)
	default:
		e.Note = "unknown kind of evidence; worker messages and the team channel are not evidence"
	}
	return e
}

func (c *catalog) resolveGate(e *Evidence, name string) {
	g, ok := c.gates[name]
	if !ok {
		e.Note = "no gate named " + name + " ran on the merged result"
		return
	}
	e.Valid, e.Support, e.Note = true, "pass", "gate passed on "+short(c.commit)
	if !g.Passed {
		e.Support, e.Note = "fail", "gate FAILED on "+short(c.commit)
	}
}

func (c *catalog) resolveTest(e *Evidence, name string) {
	if name == "" {
		e.Note = "no test named"
		return
	}
	for _, n := range c.gateOrder {
		g := c.gates[n]
		if !strings.Contains(g.Output, name) {
			continue
		}
		e.Valid, e.Support, e.Note = true, "pass", "named in the output of gate "+n+", which passed"
		if !g.Passed {
			e.Support, e.Note = "fail", "named in the output of gate "+n+", which FAILED"
		}
		return
	}
	e.Note = "no gate output mentions this test: it may not have run"
}

func (c *catalog) resolveTask(e *Evidence, id string) {
	st, ok := c.tasks[id]
	if !ok {
		e.Note = "no task " + id + " in this run"
		return
	}
	e.Valid, e.Note, e.Support = true, "task "+st, "pass"
	if st != StatusMerged {
		e.Support = "fail"
	}
}

func (c *catalog) resolveArtifact(e *Evidence, p string) {
	d, ok := c.artifacts[p]
	switch {
	case ok:
		e.Valid, e.Support, e.Digest, e.Note = true, "pass", d, "proof file present"
	case containsStr(c.expected, p):
		e.Note = "expected artifact was never produced"
	default:
		e.Note = "no proof file " + p
	}
}

func (c *catalog) resolveFile(e *Evidence, rest string) {
	m := lineRef.FindStringSubmatch(rest)
	if m == nil {
		e.Note = "want file:<path>:<line>"
		return
	}
	p := path.Clean(filepath.ToSlash(m[1]))
	if strings.HasPrefix(p, "../") || p == ".." || path.IsAbs(p) || strings.HasPrefix(p, ".git/") || strings.HasPrefix(p, ".relay/") {
		e.Note = "path outside the checkout"
		return
	}
	lo, _ := strconv.Atoi(m[2])
	hi := lo
	if m[3] != "" {
		hi, _ = strconv.Atoi(m[3])
	}
	n, err := countLines(filepath.Join(c.dir, filepath.FromSlash(p)))
	switch {
	case lo < 1 || hi < lo:
		e.Note = "bad line range"
		return
	case err != nil:
		e.Note = "no such file in the merged checkout"
		return
	case hi > n:
		e.Note = fmt.Sprintf("the file has %d lines", n)
		return
	}
	e.Valid, e.Support, e.Note = true, "context", "unchanged line of the merged code"
	for l := lo; l <= hi; l++ {
		if c.changed[p][l] {
			e.Support, e.Note = "changed", "line changed by the merged diff at "+short(c.commit)
			return
		}
	}
}

// ground checks a verifier's findings and settles the verdict. It returns
// the checked findings and whether every judgement held up.
func (c *catalog) ground(in []wireFinding, mode string) ([]RequirementFinding, bool) {
	var out []RequirementFinding
	grounded := true
	seen := map[string]bool{}
	for i, w := range in {
		f := RequirementFinding{ID: strings.TrimSpace(w.ID), Text: w.Text, Status: strings.ToLower(strings.TrimSpace(w.Status)),
			Confidence: w.Confidence, Missing: w.Missing}
		if f.ID == "" {
			f.ID = fmt.Sprintf("R%d", i+1)
		}
		seen[f.ID] = true
		for _, r := range w.Evidence {
			f.Evidence = append(f.Evidence, c.resolve(r))
		}
		claimed := f.Status
		switch f.Status {
		case Satisfied:
			f.Why = c.satisfiedGap(f.Evidence, mode)
		case Violated:
			f.Why = violatedGap(f.Evidence)
		case Unverified:
		default:
			f.Why = fmt.Sprintf("status %q is not satisfied, violated or unverified", w.Status)
		}
		if f.Why != "" {
			f.Status, f.Claimed = Unverified, claimed
			grounded = false
			if f.Missing == "" {
				f.Missing = f.Why
			}
		}
		out = append(out, f)
	}
	for _, id := range c.goalIDs {
		if !seen[id] {
			out = append(out, RequirementFinding{ID: id, Status: Unverified, Why: "the verifier did not judge this requirement",
				Missing: "a judgement of " + id + " with evidence"})
			grounded = false
		}
	}
	return out, grounded
}

// satisfiedGap says what a "satisfied" judgement lacks, or "" if it holds:
// a line the merged diff changed, a check that ran and passed, and nothing
// cited that failed.
func (c *catalog) satisfiedGap(ev []Evidence, mode string) string {
	var changed, ran, failed, invalid bool
	for _, e := range ev {
		switch {
		case !e.Valid:
			invalid = true
		case e.Support == "changed":
			changed = true
		case e.Support == "fail":
			failed = true
		case e.Support == "pass" && (mode != EvidenceStrict || e.Kind == "test" || e.Kind == "artifact"):
			ran = true
		}
	}
	switch {
	case invalid:
		return "cites evidence that does not exist"
	case failed:
		return "cites a check or task that failed"
	case !changed:
		return "cites no line the merged change made"
	case !ran && mode == EvidenceStrict:
		return "cites no named test or proof artifact that ran"
	case !ran:
		return "cites no check that ran and passed"
	}
	return ""
}

// violatedGap says what a "violated" judgement lacks, or "" if it holds: at
// least one valid citation that can show a fault, a line of the merged code
// or a check or task that failed. A passing check shows nothing wrong.
func violatedGap(ev []Evidence) string {
	for _, e := range ev {
		if e.Valid && e.Support != "pass" {
			return ""
		}
	}
	if len(ev) == 0 {
		return "rejected without citing any evidence"
	}
	return "rejected without evidence that checks out or shows a fault"
}

// changedLines reads a unified diff and returns, per file, the new-side
// line numbers of added lines.
func changedLines(diff string) map[string]map[int]bool {
	out := map[string]map[int]bool{}
	var file string
	n := 0
	sc := bufio.NewScanner(strings.NewReader(diff))
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
			if file == "/dev/null" {
				file = ""
			}
		case strings.HasPrefix(l, "@@"):
			if i := strings.Index(l, " +"); i >= 0 {
				_, _ = fmt.Sscanf(l[i+2:], "%d", &n)
			}
		case file == "" || strings.HasPrefix(l, "diff --git") || strings.HasPrefix(l, "--- "):
		case strings.HasPrefix(l, "+"):
			if out[file] == nil {
				out[file] = map[int]bool{}
			}
			out[file][n] = true
			n++
		case strings.HasPrefix(l, " "):
			n++
		}
	}
	return out
}

func lineRanges(lines map[int]bool) string {
	var ns []int
	for n := range lines {
		ns = append(ns, n)
	}
	sort.Ints(ns)
	var parts []string
	for i := 0; i < len(ns); {
		j := i
		for j+1 < len(ns) && ns[j+1] == ns[j]+1 {
			j++
		}
		if i == j {
			parts = append(parts, strconv.Itoa(ns[i]))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", ns[i], ns[j]))
		}
		i = j + 1
		if len(parts) == 12 {
			parts = append(parts, "...")
			break
		}
	}
	return strings.Join(parts, ",")
}

func countLines(p string) (int, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return 0, err
	}
	n := strings.Count(string(b), "\n")
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n, nil
}

func containsStr(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func short(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}
