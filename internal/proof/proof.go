// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package proof runs the command that shows a change works, usually the
// full test suite, and keeps what it produced: a test report, coverage,
// logs. No proof, no merge: a run or a factory station that requires proof
// does not pass without it.
//
// The command runs in the checkout with RELAY_PROOF_DIR set to an empty
// directory it writes its evidence to. Proof exists when the command exits 0
// and wrote at least one file there. Reviewers (the verifier, a person on
// the panel) then read the evidence along with the diff.
package proof

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/redact"
)

// EnvDir is the variable naming the directory evidence goes in.
const EnvDir = "RELAY_PROOF_DIR"

// MaxFiles is how many evidence files are kept track of.
const MaxFiles = 100

// Spec is how to get proof: a command, and whether it is required.
type Spec struct {
	Run      string
	Required bool
	Timeout  time.Duration // default 15 minutes
	Env      []string      // extra variable names the command may see
	// Expect names evidence that must exist, as paths or path.Match
	// patterns under the evidence directory: one per thing the change must
	// produce, so a missing one is named instead of hidden by the others.
	Expect []string
}

// Proof is what a proof command left behind.
type Proof struct {
	Command string   `json:"command"`
	OK      bool     `json:"ok"`    // exited 0
	Dir     string   `json:"dir"`   // where the evidence is
	Files   []string `json:"files"` // evidence, relative to Dir
	Output  string   `json:"output,omitempty"`
	Error   string   `json:"error,omitempty"`
	// Expect is the spec's expected evidence; Digests are the sha256 of
	// each evidence file, so a receipt can name exactly what was judged.
	Expect  []string          `json:"expect,omitempty"`
	Digests map[string]string `json:"digests,omitempty"`
}

// Collect runs spec.Run in workDir with an emptied outDir as RELAY_PROOF_DIR.
func Collect(ctx context.Context, spec Spec, workDir, outDir string) Proof {
	p := Proof{Command: spec.Run, Dir: outDir, Expect: spec.Expect}
	_ = os.RemoveAll(outDir)
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		p.Error = err.Error()
		return p
	}
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := agent.ShellWith(cctx, workDir, spec.Run, spec.Env, []string{EnvDir + "=" + outDir})
	p.Output = redact.String(agent.Tail(string(out), 8000))
	switch {
	case err == nil:
		p.OK = true
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		p.Error = fmt.Sprintf("timed out after %v", timeout)
	default:
		p.Error = err.Error()
	}
	p.Files = Files(outDir)
	p.Digests = digests(outDir, p.Files)
	if err := os.WriteFile(filepath.Join(outDir, "output.txt"), []byte(p.Output), 0o600); err == nil {
		p.Files = append(p.Files, "output.txt")
	}
	return p
}

// Files lists the regular files under dir, relative, sorted, at most
// MaxFiles. Links are skipped, so evidence cannot point outside dir.
func Files(dir string) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || len(out) >= MaxFiles {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err == nil && rel != "output.txt" {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// Missing says why this is not proof, or "" when it is: the command must
// succeed and leave evidence beyond its own output.
func (p Proof) Missing() string {
	switch {
	case p.Command == "":
		return ""
	case !p.OK && p.Error != "":
		return "the proof command failed: " + p.Error
	case !p.OK:
		return "the proof command failed"
	case len(p.Evidence()) == 0:
		return "the proof command succeeded but wrote no evidence to $" + EnvDir + " (a test report or log)"
	}
	if m := p.MissingExpected(); len(m) > 0 {
		return "expected evidence is missing: " + strings.Join(m, ", ")
	}
	return ""
}

// MissingExpected lists the expected evidence no file matches.
func (p Proof) MissingExpected() []string {
	var out []string
	for _, want := range p.Expect {
		found := false
		for _, f := range p.Evidence() {
			if ok, _ := path.Match(want, f); ok || f == want {
				found = true
				break
			}
		}
		if !found {
			out = append(out, want)
		}
	}
	return out
}

func digests(dir string, files []string) map[string]string {
	if len(files) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		sum := sha256.Sum256(b)
		out[f] = "sha256:" + hex.EncodeToString(sum[:])
	}
	return out
}

// Evidence is the files the command wrote, without relay's output.txt.
func (p Proof) Evidence() []string {
	var out []string
	for _, f := range p.Files {
		if f != "output.txt" {
			out = append(out, f)
		}
	}
	return out
}

// Images are the evidence files a panel can show as pictures.
func (p Proof) Images() []string {
	var out []string
	for _, f := range p.Evidence() {
		switch strings.ToLower(filepath.Ext(f)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp":
			out = append(out, f)
		}
	}
	return out
}

// Summary describes the proof for a reviewing model: the command, how it
// ended, the evidence files, and the text of small text files.
func (p Proof) Summary(max int) string {
	if p.Command == "" {
		return ""
	}
	var b strings.Builder
	status := "succeeded"
	if !p.OK {
		status = "FAILED"
		if p.Error != "" {
			status += " (" + p.Error + ")"
		}
	}
	fmt.Fprintf(&b, "$ %s\n%s; evidence files: %s\n", p.Command, status, orNone(p.Evidence()))
	if m := p.MissingExpected(); len(m) > 0 {
		fmt.Fprintf(&b, "EXPECTED BUT MISSING: %s\n", strings.Join(m, ", "))
	}
	for _, f := range p.Evidence() {
		if b.Len() >= max {
			break
		}
		if !textual(f) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.Dir, filepath.FromSlash(f)))
		if err != nil || !utf8.Valid(data) {
			continue
		}
		fmt.Fprintf(&b, "\n--- %s ---\n%s\n", f, redact.String(agent.Tail(string(data), 2000)))
	}
	if p.Output != "" {
		fmt.Fprintf(&b, "\n--- command output ---\n%s\n", agent.Tail(p.Output, 2000))
	}
	s := b.String()
	if len(s) > max {
		s = s[:max] + "\n[cut]"
	}
	return s
}

func textual(f string) bool {
	switch strings.ToLower(filepath.Ext(f)) {
	case ".txt", ".log", ".md", ".json", ".xml", ".html", ".csv", ".tap", ".yaml", ".yml":
		return true
	}
	return false
}

func orNone(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	if len(s) > 20 {
		return strings.Join(s[:20], ", ") + fmt.Sprintf(" and %d more", len(s)-20)
	}
	return strings.Join(s, ", ")
}
