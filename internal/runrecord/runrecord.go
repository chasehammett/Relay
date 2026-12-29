// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package runrecord writes what a run leaves behind in its directory, from
// the run's authoritative state: the checkpoint (report.json), a short
// person-readable view of it (RUN.md, see runmd.go), and at closeout a
// RunOutcome/v1 record (see outcome.go).
//
// The CLI (relay run, relay resume) and the Line's relay station write
// through the same Writer, so the files look the same however a run started.
//
// Authority stays in report.json, the ledger, the events and the integration
// branch. RUN.md is never read back: editing or deleting it changes nothing,
// and it is rebuilt from the checkpoint the next time one is written. It
// grants no permissions and cannot advance a run.
package runrecord

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chasehammett/relay/internal/clip"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/redact"
	"github.com/chasehammett/relay/internal/workspace"
)

// The files a run directory holds, relative to it.
const (
	ReportFile  = "report.json"
	ViewFile    = "RUN.md"
	OutcomesDir = "outcomes"
)

// Meta is what the run's state does not hold but its records name: how the
// run was started and with what.
type Meta struct {
	// Workflow says which entry point drove the run: "cli run",
	// "cli resume", or "line <station> for item <id>".
	Workflow string
	// RelayVersion is the build that ran it.
	RelayVersion string
	// Policy is the config's name and content digest, so a record says
	// exactly which settings applied.
	Policy string
	// Agents are the configured agents for each role.
	Agents []AgentRef
	// ProofRequired is set when the config has a proof command, so a run
	// without passing proof cannot count as verified.
	ProofRequired bool
	// NextAction is the safe way to continue an unfinished run on this
	// entry point, such as "relay resume <id>".
	NextAction string
}

// AgentRef names one role's agent. It holds no URLs, keys or commands.
type AgentRef struct {
	Role    string `json:"role"`
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Model   string `json:"model,omitempty"`
	Harness string `json:"harness,omitempty"`
}

// MetaFrom fills Policy, Agents and ProofRequired from a config and the
// path it was read from.
func MetaFrom(cfg *config.Config, cfgPath string, m Meta) Meta {
	if b, err := os.ReadFile(cfgPath); err == nil {
		sum := sha256.Sum256(b)
		m.Policy = filepath.Base(cfgPath) + " sha256:" + hex.EncodeToString(sum[:])[:16]
	}
	if cfg == nil {
		return m
	}
	m.ProofRequired = cfg.Proof != nil
	roles := []struct{ role, name string }{{"planner", cfg.Roles.Planner}, {"worker", cfg.Roles.Worker},
		{"escalation", cfg.Roles.Escalation}, {"verifier", cfg.Roles.Verifier}}
	for _, r := range roles {
		if r.name == "" {
			continue
		}
		s := cfg.Agents[r.name]
		harness := s.Harness
		if harness == "" && s.Type != "cli" {
			harness = config.HarnessRelay
		}
		m.Agents = append(m.Agents, AgentRef{Role: r.role, Name: r.name, Type: s.Type, Model: s.ModelID, Harness: harness})
	}
	return m
}

// Writer writes one run's records. It is safe for concurrent checkpoints.
type Writer struct {
	Repo *workspace.Repo
	Meta Meta
	// Now is the clock; tests replace it.
	Now func() time.Time

	mu sync.Mutex
}

// Dir is the run directory the records go in.
func (w *Writer) Dir() string { return w.Repo.RunDir() }

func (w *Writer) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

// Checkpoint saves the report and rebuilds RUN.md from it. It is the
// pipeline's OnCheckpoint.
func (w *Writer) Checkpoint(rep *pipeline.Report) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.checkpoint(rep)
	return err
}

func (w *Writer) checkpoint(rep *pipeline.Report) ([]byte, error) {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := WriteFileAtomic(filepath.Join(w.Dir(), ReportFile), b, 0o644); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tip, _ := w.Repo.Tip(ctx)
	view := renderView(rep, w.Meta, w.Repo, tip, w.latestOutcome(), w.now())
	return b, WriteFileAtomic(filepath.Join(w.Dir(), ViewFile), []byte(view), 0o600)
}

// Close is the run's closeout: a last checkpoint, then the outcome record
// for it (a new one only if this checkpoint has none yet), then RUN.md
// again so it links the record. runErr is the error the run returned.
func (w *Writer) Close(ctx context.Context, rep *pipeline.Report, runErr error) (*RunOutcome, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	b, err := w.checkpoint(rep)
	if err != nil {
		return nil, err
	}
	tip, _ := w.Repo.Tip(ctx)
	out := derive(rep, w.Meta, w.Repo, tip, b, runErr, w.now(), w.artifacts())
	saved, err := w.saveOutcome(out)
	if err != nil {
		return nil, err
	}
	view := renderView(rep, w.Meta, w.Repo, tip, saved, w.now())
	return saved, WriteFileAtomic(filepath.Join(w.Dir(), ViewFile), []byte(view), 0o600)
}

// artifacts lists the run's evidence files that exist, as scoped references
// (relative to the run directory).
func (w *Writer) artifacts() []string {
	var out []string
	for _, f := range []string{ReportFile, "ledger.jsonl", "events.jsonl", "trace.jsonl", "relay.log"} {
		if _, err := os.Stat(filepath.Join(w.Dir(), f)); err == nil {
			out = append(out, f)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(w.Dir(), "candidates", "*")); len(m) > 0 {
		sort.Strings(m)
		for _, p := range m {
			out = append(out, "candidates/"+filepath.Base(p))
		}
	}
	return out
}

// WriteFileAtomic writes b to path through a temporary file in the same
// directory and a rename, so a reader or an interruption never sees half a
// file, and two writers never share a temporary file.
func WriteFileAtomic(path string, b []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // a no-op once renamed
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// sanitizer makes text safe for a record: secrets masked, the repository's
// and the home directory's absolute paths replaced, one line, clipped.
type sanitizer struct{ roots map[string]string }

func newSanitizer(repo *workspace.Repo) sanitizer {
	s := sanitizer{roots: map[string]string{}}
	if repo != nil && repo.Root != "" {
		s.roots[repo.Root] = "<repo>"
	}
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		s.roots[home] = "~"
	}
	return s
}

func (s sanitizer) text(v string, max int) string {
	v = redact.String(v)
	// Longest root first, so the repository inside the home directory wins.
	roots := make([]string, 0, len(s.roots))
	for r := range s.roots {
		roots = append(roots, r)
	}
	sort.Slice(roots, func(i, j int) bool { return len(roots[i]) > len(roots[j]) })
	for _, r := range roots {
		v = strings.ReplaceAll(v, r, s.roots[r])
	}
	return clip.Line(strings.Join(strings.Fields(v), " "), max)
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
