// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package runrecord

// RUN.md: a short view of a run for a person who opens its directory. It
// says where the run is, what was verified at which revision, what blocks
// it, and the next safe action, and it links evidence by references inside
// the run directory. It holds no secrets, prompts, source content or
// absolute paths: the goal is one clipped line, task titles are left out.

import (
	"fmt"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/workspace"
)

func renderView(rep *pipeline.Report, m Meta, repo *workspace.Repo, tip string, last *RunOutcome, now time.Time) string {
	san := newSanitizer(repo)
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	line("# Run %s", rep.RunID)
	line("")
	line("> A view of this run's checkpoint (`%s`), rebuilt each time the run saves one. Relay never reads this file: editing it changes nothing, grants nothing and cannot advance the run.", ReportFile)
	line("")
	line("| | |")
	line("| --- | --- |")
	line("| Goal | %s |", cell(san.text(rep.Goal, 120)))
	if repo != nil {
		line("| Repository | %s |", cell(san.text(repoName(repo), 80)))
	}
	line("| Base | `%s` |", short(rep.Base))
	if tip != "" && tip != rep.Base {
		line("| Integration | `%s` at `%s` |", rep.Integration, short(tip))
	} else {
		line("| Integration | `%s`, nothing landed yet |", rep.Integration)
	}
	line("| Workflow | %s |", cell(joinNonEmpty(" · ", m.Workflow, m.RelayVersion)))
	if m.Policy != "" {
		line("| Policy | %s |", cell(m.Policy))
	}
	line("| Phase | %s, round %d |", firstOf(rep.State, "starting"), rep.Rounds)
	line("| Updated | %s |", now.Format(time.RFC3339))
	line("")

	writeVerified(&b, rep, m, tip, last)
	writeRequirements(&b, rep, san)
	writeTasks(&b, rep)
	if blockers := blockersOf(rep, san); len(blockers) > 0 {
		line("## Blockers")
		line("")
		for _, x := range blockers {
			line("- %s", x)
		}
		line("")
	}

	line("## Next safe action")
	line("")
	line("%s", nextAction(rep, m, last))
	line("")

	line("## Evidence")
	line("")
	line("Paths are relative to this run's directory.")
	line("")
	line("- `%s`: the checkpoint, which resume reads", ReportFile)
	line("- `ledger.jsonl`, `events.jsonl`: every agent call's cost, every state change")
	if last != nil {
		line("- `%s/`: outcome records, one per closed-out checkpoint", OutcomesDir)
	}
	return b.String()
}

func writeVerified(b *strings.Builder, rep *pipeline.Report, m Meta, tip string, last *RunOutcome) {
	fmt.Fprintf(b, "## Verified\n\n")
	e := evidence(rep, m, resultOf(rep, tip))
	for _, c := range []Check{e.Local.Gates, e.Local.Verifier, e.Local.Proof} {
		fmt.Fprintf(b, "- %s\n", checkLine(c))
	}
	if last != nil && last.Checkpoint != "" {
		fmt.Fprintf(b, "- outcome: **%s**, `%s/%s.json`\n", last.Disposition, OutcomesDir, last.ID)
	}
	fmt.Fprintf(b, "\n")
}

// writeRequirements lists the verifier's judgements as relay checked them,
// with each citation and what relay found behind it.
func writeRequirements(b *strings.Builder, rep *pipeline.Report, san sanitizer) {
	v := rep.Verdict
	if len(v.Requirements) == 0 {
		if v.Evidence == pipeline.VerdictNoEvidence {
			fmt.Fprintf(b, "## Requirements\n\nThe verifier judged no requirement against evidence: its verdict rests on its word and the gates.\n\n")
		}
		return
	}
	fmt.Fprintf(b, "## Requirements\n\nChecked against `%s`; verdict evidence: **%s**.\n\n", short(v.CheckedAt), v.Evidence)
	for _, f := range v.Requirements {
		claim := ""
		if f.Claimed != "" {
			claim = fmt.Sprintf(" (verifier said %s; %s)", f.Claimed, san.text(f.Why, 120))
		}
		fmt.Fprintf(b, "- **%s** %s: %s%s\n", f.ID, f.Status, san.text(f.Text, 120), claim)
		for _, e := range f.Evidence {
			mark := "ok"
			if !e.Valid {
				mark = "does not check out"
			}
			fmt.Fprintf(b, "  - `%s` %s: %s\n", san.text(e.Ref, 120), mark, san.text(e.Note, 120))
		}
		if f.Status != pipeline.Satisfied && f.Missing != "" {
			fmt.Fprintf(b, "  - missing: %s\n", san.text(f.Missing, 160))
		}
	}
	fmt.Fprintf(b, "\n")
}

func writeTasks(b *strings.Builder, rep *pipeline.Report) {
	if len(rep.Outcomes) == 0 && len(rep.RoundTasks) == 0 {
		return
	}
	fmt.Fprintf(b, "## Tasks\n\n")
	done := map[string]bool{}
	for _, o := range rep.Outcomes {
		note := ""
		if o.FailedAt != "" {
			note = ", failed at relay's " + o.FailedAt + " step"
		}
		if o.Candidate != nil {
			note += ", unverified patch held in `" + o.Candidate.Patch + "`"
		}
		fmt.Fprintf(b, "- r%d `%s` %s (%d attempt(s)%s)\n", o.Round, o.Task.ID, o.Status, o.Attempts, note)
		if o.Round == rep.Rounds {
			done[o.Task.ID] = true
		}
	}
	for _, t := range rep.RoundTasks {
		if !done[t.ID] {
			fmt.Fprintf(b, "- r%d `%s` pending\n", rep.Rounds, t.ID)
		}
	}
	fmt.Fprintf(b, "\n")
}

func resultOf(rep *pipeline.Report, tip string) string {
	if tip != rep.Base {
		return tip
	}
	return ""
}

func checkLine(c Check) string {
	switch c.Result {
	case "pass", "fail":
		s := fmt.Sprintf("%s: %s at `%s`", c.Name, c.Result, short(c.Revision))
		if c.Stale {
			s += " (stale: the branch moved since)"
		}
		return s
	case "skipped":
		return c.Name + ": skipped, nothing landed to check"
	case "not_configured":
		return c.Name + ": not configured"
	}
	return c.Name + ": not run yet"
}

func blockersOf(rep *pipeline.Report, san sanitizer) []string {
	var out []string
	for _, is := range rep.Verdict.Issues {
		out = append(out, "verifier: "+san.text(is.Title, 120))
		if len(out) == 5 {
			break
		}
	}
	for _, o := range rep.Outcomes {
		if o.Round == rep.Rounds && o.Status != pipeline.StatusMerged && o.Error != "" {
			out = append(out, fmt.Sprintf("`%s`: %s", o.Task.ID, san.text(o.Error, 160)))
		}
	}
	return out
}

func nextAction(rep *pipeline.Report, m Meta, last *RunOutcome) string {
	switch {
	case rep.State == pipeline.RunPassed && last != nil && last.Disposition == VerifiedSuccess:
		return fmt.Sprintf("Review the change: `git diff %s..%s`. Merge it or open a pull request (`relay pr %s`).", short(rep.Base), rep.Integration, rep.RunID)
	case rep.State == pipeline.RunPassed:
		return "The run reported a pass that its evidence does not verify (see the outcome record). Review the integration branch before using it."
	case last != nil && last.Disposition == Denied:
		return "The run was stopped by policy. Raise the limit or change the plan in the config, then continue: " + firstOf(m.NextAction, "resume the run") + "."
	case m.NextAction != "":
		return "Continue from the checkpoint: " + m.NextAction + ". Work that already landed is not repeated."
	}
	return "Continue from the checkpoint. Work that already landed is not repeated."
}

func repoName(repo *workspace.Repo) string {
	parts := strings.Split(strings.TrimRight(repo.Root, "/"), "/")
	return parts[len(parts)-1]
}

func cell(s string) string { return strings.ReplaceAll(s, "|", "\\|") }

func joinNonEmpty(sep string, vals ...string) string {
	var keep []string
	for _, v := range vals {
		if v != "" {
			keep = append(keep, v)
		}
	}
	return strings.Join(keep, sep)
}
