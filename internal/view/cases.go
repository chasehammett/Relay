// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The case review page: one benchmark case at a time, the way a human
// evaluator reads it. Requirements, then the gold fix and hidden tests, then
// every probe relay graded, then each solver attempt with relay's own
// verdict set against the hidden tests, then the reviews. It is written for
// evaluators only: it shows the gold patch and the hidden tests, so it must
// never be placed where a solver can read it.

package view

import (
	"html/template"
	"io"
	"slices"
	"sort"
	"time"

	"github.com/chasehammett/relay/internal/eval"
)

// CasesPage is the data behind the case review page.
type CasesPage struct {
	Generated time.Time
	Counts    map[string]int
	Cases     []CaseView
	CasesDir  string
}

// CaseView is one case on the page.
type CaseView struct {
	In           *eval.Instance
	Case         *eval.Case
	Effective    string
	Requirements []RequirementView
	Attempts     []AttemptView
	Disagree     int
}

// RequirementView is a requirement with what the probes showed about it.
type RequirementView struct {
	eval.Requirement
	Caught  []string // probes some test of this requirement refused
	Escaped []string // known-bad probes that break it and still passed
}

// AttemptView is one graded solver attempt.
type AttemptView struct {
	Rec          eval.Record
	Label, Why   string
	Disagreement bool
}

// BuildCases assembles the page. Instances without a case file are shown
// as not qualified, so nothing in the dataset is silently missing.
func BuildCases(insts []eval.Instance, cases map[string]*eval.Case, recs []eval.Record, casesDir string, now time.Time) *CasesPage {
	p := &CasesPage{Generated: now.UTC(), Counts: map[string]int{}, CasesDir: casesDir}
	byCase := map[string][]eval.Record{}
	for _, r := range recs {
		byCase[r.InstanceID] = append(byCase[r.InstanceID], r)
	}
	for i := range insts {
		in := &insts[i]
		c := cases[in.InstanceID]
		cv := CaseView{In: in, Case: c, Effective: "not qualified"}
		if c != nil && c.Qualification != nil {
			cv.Effective = c.Effective()
		}
		if c == nil {
			c = &eval.Case{}
		}
		for _, rq := range c.Requirements {
			cv.Requirements = append(cv.Requirements, requirementView(rq, c))
		}
		rs := byCase[in.InstanceID]
		sort.SliceStable(rs, func(a, b int) bool {
			if rs[a].Solver != rs[b].Solver {
				return rs[a].Solver < rs[b].Solver
			}
			return rs[a].Seed < rs[b].Seed
		})
		for _, r := range rs {
			label, why := eval.Agreement(r, c)
			av := AttemptView{Rec: r, Label: label, Why: why,
				Disagreement: label == eval.FalseAcceptLabel || label == eval.FalseRejectLabel}
			if av.Disagreement {
				cv.Disagree++
			}
			cv.Attempts = append(cv.Attempts, av)
		}
		p.Counts[cv.Effective]++
		p.Cases = append(p.Cases, cv)
	}
	return p
}

func requirementView(rq eval.Requirement, c *eval.Case) RequirementView {
	v := RequirementView{Requirement: rq}
	if c.Qualification == nil {
		return v
	}
	for _, run := range c.Qualification.Runs {
		if run.Kind == eval.KindGold {
			continue
		}
		caught, passed := probeAgainst(run, rq.Tests)
		name := run.Name
		if run.Kind == eval.KindMinusHunk {
			name = "gold without " + run.Name
		}
		if caught && !slices.Contains(v.Caught, name) {
			v.Caught = append(v.Caught, name)
		}
		if run.Kind == eval.KindKnownBad && passed && violatesReq(c, run.Name, rq.ID) {
			v.Escaped = append(v.Escaped, run.Name)
		}
	}
	return v
}

// probeAgainst says whether any of tests refused the probe, and whether the
// probe resolved the task on every run.
func probeAgainst(run eval.PatchRun, tests []string) (caught, passed bool) {
	passed = len(run.Grades) > 0
	for _, g := range run.Grades {
		passed = passed && g.Resolved
		for _, t := range append(append([]string(nil), g.FailedF2P...), g.FailedP2P...) {
			caught = caught || slices.Contains(tests, t)
		}
	}
	return caught, passed
}

func violatesReq(c *eval.Case, probe, req string) bool {
	for _, kb := range c.KnownBad {
		if kb.Name == probe && kb.Violates == req {
			return true
		}
	}
	return false
}

var casesTmpl = template.Must(template.New("cases").Funcs(funcs).Funcs(template.FuncMap{
	"verdictChip": func(v string) template.HTML {
		cls := "warn"
		switch v {
		case eval.Qualified:
			cls = "good"
		case eval.Rejected:
			cls = "bad"
		}
		return template.HTML(`<span class="chip ` + cls + `">` + template.HTMLEscapeString(v) + `</span>`)
	},
	"when": func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") },
}).Parse(casesHTML))

// RenderCases writes the case review page as one self-contained document.
func RenderCases(w io.Writer, p *CasesPage) error { return casesTmpl.Execute(w, p) }

const casesHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>relay cases</title>
<style>` + pageCSS + `</style>
</head>
<body>
<main>
<h1>relay cases</h1>
<p class="goal secret">For evaluators only. This page shows gold patches and hidden tests: never put it where a solver can read it.</p>
<div class="cards">
  <div class="card"><div class="k">cases</div><div class="v">{{len .Cases}}</div></div>
  <div class="card"><div class="k">qualified</div><div class="v">{{index .Counts "qualified"}}</div></div>
  <div class="card"><div class="k">rejected</div><div class="v">{{index .Counts "rejected"}}</div></div>
  <div class="card"><div class="k">inconclusive</div><div class="v">{{index .Counts "inconclusive"}}</div></div>
  <div class="card"><div class="k">not qualified</div><div class="v">{{index .Counts "not qualified"}}</div></div>
</div>

<h2>Index</h2>
<table>
<tr><th>case</th><th>verdict</th><th>first reason</th><th class="num">attempts</th><th class="num">verdict disagreements</th></tr>
{{range .Cases}}
<tr><td><a href="#{{.In.InstanceID}}"><code>{{.In.InstanceID}}</code></a></td><td>{{verdictChip .Effective}}</td>
<td>{{with .Case}}{{with .Qualification}}{{range $i, $f := .Reasons}}{{if eq $i 0}}{{$f.Code}}: {{$f.Detail}}{{end}}{{end}}{{end}}{{end}}</td>
<td class="num">{{len .Attempts}}</td><td class="num">{{.Disagree}}</td></tr>
{{end}}
</table>

{{range .Cases}}
<section id="{{.In.InstanceID}}">
<h2><code>{{.In.InstanceID}}</code> {{verdictChip .Effective}}
{{with .Case}}{{with .Qualification}}<span class="note">qualification: {{.Verdict}}, <code>{{digest .Digest}}</code>, {{when .At}}</span>{{end}}{{end}}</h2>

<div class="verdict"><strong>Task text the solver saw:</strong> {{.In.ProblemStatement}}
<div class="note">base <code>{{short .In.BaseCommit}}</code>{{with .In.FixCommit}} · fix <code>{{short .}}</code>{{end}} · {{len .In.FailToPass}} FAIL_TO_PASS, {{len .In.PassToPass}} PASS_TO_PASS</div></div>

<h2>1. Requirements</h2>
{{if .Requirements}}
<table>
<tr><th>id</th><th>requirement</th><th>hidden tests</th><th>probes it caught</th></tr>
{{range .Requirements}}
<tr><td><strong>{{.ID}}</strong></td><td>{{.Text}}</td>
<td>{{range .Tests}}<div><code>{{.}}</code></div>{{else}}<span class="chip warn">no test</span>{{end}}</td>
<td>{{range .Caught}}<span class="chip good">{{.}}</span> {{end}}{{range .Escaped}}<span class="chip bad">{{.}} passed</span> {{end}}</td></tr>
{{end}}
</table>
{{else}}<div class="verdict note">No numbered requirements. Add them to the case file so relay can check each one is tested.</div>{{end}}

<h2>2. Gold fix and hidden tests</h2>
<details><summary>gold patch ({{len .In.Patch}} bytes)</summary><pre class="diff">{{.In.Patch}}</pre></details>
<details><summary>hidden test patch ({{len .In.TestPatch}} bytes)</summary><pre class="diff">{{.In.TestPatch}}</pre></details>

{{with .Case}}{{with .Qualification}}
<h2>3. What qualification graded</h2>
<table>
<tr><th>probe</th><th>name</th><th>results</th><th>tests that failed</th></tr>
{{range .Runs}}
<tr><td>{{.Kind}}</td><td><code>{{.Name}}</code></td>
<td>{{range .Grades}}{{if .Resolved}}<span class="chip good">resolved</span>{{else}}<span class="chip bad">{{.Status}}</span>{{end}} {{end}}</td>
<td>{{range .Grades}}{{range .FailedF2P}}<div><code>{{.}}</code></div>{{end}}{{range .FailedP2P}}<div><code>{{.}}</code> (was passing)</div>{{end}}{{end}}</td></tr>
{{end}}
</table>
{{if .Reasons}}<h2>Why it is {{.Verdict}}</h2><table>{{range .Reasons}}<tr><td><code>{{.Code}}</code></td><td>{{.Detail}}{{with .Requirement}} <span class="chip warn">{{.}}</span>{{end}}</td></tr>{{end}}</table>{{end}}
{{if .Warnings}}<h2>Warnings</h2><table>{{range .Warnings}}<tr><td><code>{{.Code}}</code></td><td>{{.Detail}}</td></tr>{{end}}</table>{{end}}
{{end}}
{{if or .KnownBad .Alternatives}}
<details><summary>probe patches: {{len .KnownBad}} known-bad, {{len .Alternatives}} accepted alternative(s)</summary>
{{range .KnownBad}}<p><strong>known-bad {{.Name}}</strong>{{with .Violates}} breaks {{.}}{{end}}{{with .Note}}: {{.}}{{end}}</p><pre class="diff">{{.Patch}}</pre>{{end}}
{{range .Alternatives}}<p><strong>alternative {{.Name}}</strong>{{with .Note}}: {{.}}{{end}}</p><pre class="diff">{{.Patch}}</pre>{{end}}
</details>{{end}}
{{end}}

<h2>4. Recorded attempts: relay's verdict against the hidden tests</h2>
{{if .Attempts}}
<table>
<tr><th>solver</th><th class="num">seed</th><th>hidden tests</th><th>relay's verdict</th><th>agreement</th></tr>
{{range .Attempts}}
<tr{{if .Disagreement}} style="background: var(--bad-bg)"{{end}}>
<td>{{.Rec.Solver}}</td><td class="num">{{.Rec.Seed}}</td>
<td>{{if .Rec.Resolved}}<span class="chip good">resolved</span>{{else}}<span class="chip bad">{{.Rec.Status}}</span>{{end}}
  <div class="note">f2p {{.Rec.F2PPassed}}/{{.Rec.F2PTotal}} · p2p {{.Rec.P2PPassed}}/{{.Rec.P2PTotal}}</div></td>
<td>{{with .Rec.Orchestration}}gates {{if .GatesPass}}pass{{else}}fail{{end}} · verifier {{if .VerdictPass}}pass{{else}}fail{{end}}{{with .VerifierEvidence}} · evidence {{.}}{{end}}
  {{if .VerifierRequirements}}<ul class="req">{{range .VerifierRequirements}}<li><strong>{{.ID}}</strong> {{.Status}}{{if .Claimed}} (said {{.Claimed}}){{end}}{{range .Evidence}} <code class="{{if .Valid}}ev-ok{{else}}ev-bad{{end}}">{{.Ref}}</code>{{end}}</li>{{end}}</ul>{{end}}
  {{else}}<span class="note">no verdict of its own</span>{{end}}</td>
<td>{{if .Label}}<strong>{{.Label}}</strong><div class="note">{{.Why}}</div>{{end}}</td>
</tr>
{{end}}
</table>
{{else}}<div class="verdict note">No graded attempts in the results file for this case.</div>{{end}}

<h2>5. Reviews</h2>
{{with .Case}}
{{if .Reviews}}<table><tr><th>when</th><th>reviewer</th><th>verdict</th><th>justification</th><th>confidence</th><th>reviewed</th></tr>
{{range .Reviews}}<tr><td>{{when .At}}</td><td>{{.Reviewer}}</td><td>{{if .Verdict}}{{verdictChip .Verdict}}{{else}}agrees{{end}}</td><td>{{.Note}}{{with .Link}} <a href="{{.}}" rel="noopener noreferrer">recording</a>{{end}}</td><td>{{.Confidence}}</td><td><code>{{digest .Reviewed}}</code></td></tr>{{end}}
</table>{{else}}<div class="verdict note">No reviews yet.</div>{{end}}
{{if .History}}<details><summary>{{len .History}} earlier qualification(s), kept unchanged</summary><table>
{{range .History}}<tr><td><code>{{digest .Digest}}</code></td><td>{{when .At}}</td><td>{{.Verdict}}</td><td>{{range .Reasons}}{{.Code}} {{end}}</td></tr>{{end}}
</table></details>{{end}}
{{end}}
<p class="note">Record a review: <code>relay review -cases {{$.CasesDir}} -case {{.In.InstanceID}} -verdict qualified|rejected|inconclusive -confidence high|medium|low -note "what you checked, citing the requirement and the line"</code>. Reviews are appended with who and when; they never rewrite a qualification or a result.</p>
</section>
{{end}}

<footer>Generated by relay cases at {{when .Generated}} from tasks, case files and results. Scores in relay report -cases count only qualified cases.</footer>
</main>
</body>
</html>
`
