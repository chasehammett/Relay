// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package survey

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for p, body := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(body), 0o644)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func kinds(s *Survey) map[string]int {
	k := map[string]int{}
	for _, f := range s.Findings {
		k[f.Kind]++
	}
	return k
}

// Every source at once, ranked: a failing check first, then plan items
// (newest first), instructions, then markers grouped by file.
func TestScan(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	dir := repo(t, map[string]string{
		"go.mod":            "module x\n",
		"a.go":              "package x\n// TODO: handle empty input\nfunc A() {}\n// FIXME: leaks a file\n",
		"b.go":              "package x\n// XXX remove before launch\n",
		"README.md":         "# x\n\n## Done things\n\nAll finished here.\n\n```\nTODO: in a code fence, not a plan\n```\n",
		"docs/plan.md":      "# Plan\n\n## Payments, " + today + "\n\nRefunds are not yet implemented. They need a ledger entry.\n\n## Old, 2020-01-01\n\nOpen: rename the CLI.\n",
		"docs/status.md":    "# Status\n\n- [ ] export to CSV\n",
		"AGENTS.md":         "# x\n",
		"notes/inside.md":   "Not a plan doc: TODO ignored.\n",
		"package-lock.json": `{"TODO": 1}`,
	})
	s, err := Scan(context.Background(), Options{Root: dir, Checks: []config.Gate{
		{Name: "ok", Run: "echo fine"},
		{Name: "unit", Run: "echo '--- FAIL: TestRefund'; echo 'refund_test.go:12: expected 5, got 0'; exit 1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	k := kinds(s)
	if k[KindCheck] != 1 || k[KindMarker] != 2 || k[KindPlan] != 3 {
		t.Fatalf("kinds: %v\n%s", k, s.Markdown(0))
	}
	if s.Findings[0].Kind != KindCheck || !strings.Contains(s.Findings[0].Detail, "expected 5, got 0") || len(s.Checks[1].Failing) != 1 {
		t.Errorf("the failing check comes first with its digest: %+v", s.Findings[0])
	}
	if s.Findings[1].Kind != KindPlan || !strings.Contains(s.Findings[1].Title, "Payments") || !strings.Contains(s.Findings[1].Detail, "need a ledger entry") {
		t.Errorf("the newest plan item next, with the sentence after its cue: %+v", s.Findings[1])
	}
	for _, f := range s.Findings {
		if strings.Contains(f.Title, "inside.md") || strings.Contains(f.Title, "Done things") || strings.Contains(f.Title, "lock") {
			t.Errorf("should not be a finding: %+v", f)
		}
		if f.Kind == KindMarker && strings.Contains(f.Title, "a.go") && !strings.Contains(f.Detail, "2: TODO handle empty input") {
			t.Errorf("marker detail: %q", f.Detail)
		}
		if !strings.HasPrefix(f.ID, "f-") {
			t.Errorf("id: %q", f.ID)
		}
	}
	again, _ := Scan(context.Background(), Options{Root: dir, SkipChecks: true})
	if again.Findings[0].ID != s.Findings[1].ID {
		t.Error("finding ids are stable across surveys")
	}
	md := s.Markdown(3)
	for _, want := range []string{"## Checks", "unit: FAIL, 1 test(s)", "## Findings", "more in SURVEY.md"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

func TestDocWeight(t *testing.T) {
	if docWeight("MEMORY.md") >= 0 || docWeight("CHANGELOG.md") >= 0 || docWeight("docs/product-plan.md") <= 0 || docWeight("docs/arch.md") != 0 {
		t.Error("docWeight")
	}
}

func TestScanOutsideACheckout(t *testing.T) {
	if _, err := Scan(context.Background(), Options{Root: t.TempDir()}); err == nil {
		t.Error("surveyed a folder that is not a checkout")
	}
}

// A check that runs out of time is reported as the survey's limit, not as
// broken code.
func TestTimedOutCheck(t *testing.T) {
	dir := repo(t, map[string]string{"x.txt": "x"})
	s := &Survey{}
	s.runChecks(context.Background(), dir, []config.Gate{{Name: "slow", Run: "sleep 5"}, {Name: "bad", Run: "echo boom; exit 1"}}, 300*time.Millisecond)
	if !s.Checks[0].TimedOut || s.Checks[1].TimedOut || len(s.Findings) != 2 {
		t.Fatalf("checks: %+v findings: %+v", s.Checks, s.Findings)
	}
	if s.Findings[0].Kind != KindEnvironment || s.Findings[0].Weight >= s.Findings[1].Weight || !strings.Contains(s.Findings[1].Detail, "boom") {
		t.Errorf("findings: %+v", s.Findings)
	}
	env := &Survey{}
	env.runChecks(context.Background(), dir, []config.Gate{{Name: "smoke", Run: "echo \"browserType.launch: Executable doesn't exist at /root/.cache/ms-playwright\"; exit 1"}}, time.Minute)
	if len(env.Findings) != 1 || env.Findings[0].Kind != KindEnvironment || !strings.Contains(env.Findings[0].Title, "Executable doesn't exist") {
		t.Errorf("a missing browser is the environment: %+v", env.Findings)
	}
	if md := s.Markdown(0); !strings.Contains(md, "slow: did not finish") {
		t.Errorf("markdown: %s", md)
	}
}

func TestChecksChoice(t *testing.T) {
	chain := repo(t, map[string]string{"package.json": `{"scripts":{"test":"npm run lint && npm run build && npm run test:unit","lint":"eslint .","build":"next build","test:unit":"node --test"}}`})
	got := Checks(chain)
	if len(got) != 3 || got[0].Name != "lint" || got[1].Name != "build" || got[2].Run != "npm run test:unit" {
		t.Errorf("chain steps in order, build kept: %+v", got)
	}
	plain := repo(t, map[string]string{"package.json": `{"scripts":{"test":"vitest run"},"devDependencies":{"vitest":"1"}}`})
	if got := Checks(plain); len(got) == 0 || got[0].Name != "test" {
		t.Errorf("a plain test script: %+v", got)
	}
	cfg := repo(t, map[string]string{"relay.json": `{"gates":[{"name":"mine","run":"make check"}]}`, "package.json": `{"scripts":{"test":"npm run lint"},"lint":"x"}`})
	if got := Checks(cfg); len(got) != 1 || got[0].Name != "mine" {
		t.Errorf("relay.json gates win: %+v", got)
	}
}

type reply struct{ out string }

func (r reply) Name() string { return "planner" }
func (r reply) Run(_ context.Context, req agent.Request) (agent.Result, error) {
	if !req.ReadOnly || req.Role != "planner" {
		return agent.Result{}, os.ErrPermission
	}
	if req.Spend != nil {
		if err := req.Spend(0.5); err != nil {
			return agent.Result{CostUSD: 0.5}, err
		}
	}
	return agent.Result{Output: r.out, CostUSD: 0.01}, nil
}

func TestPlanGoals(t *testing.T) {
	dir := repo(t, map[string]string{"docs/plan.md": "# P\n\n## Refunds\n\nRefunds are not yet implemented.\n", "AGENTS.md": "# Project\nUse pnpm.\n"})
	s, _ := Scan(context.Background(), Options{Root: dir, SkipChecks: true})
	id := s.Findings[0].ID
	out := `{"goals": [
		{"title": "Add refunds", "goal": "Refunds.\nR1: a refund creates a ledger entry\nR2 [regression]: payments still post", "check": "npm test", "route": "whatever", "size": "m", "findings": ["` + id + `", "f-bogus"]},
		{"title": "No requirements", "goal": "just do it"},
		{"title": "Second", "goal": "R1: x", "route": "team"},
		{"title": "Third", "goal": "R1: y"}],
		"needs_a_person": ["apply the firewall rule with the owner's token"]}`
	if err := s.PlanGoals(context.Background(), reply{out}, GoalOptions{Max: 2, Focus: "refunds"}); err != nil {
		t.Fatal(err)
	}
	if len(s.Goals) != 2 || s.Goals[0].Route != "solo" || s.Goals[1].Route != "team" || len(s.Goals[0].Findings) != 1 || len(s.Human) != 1 || s.CostUSD != 0.01 {
		t.Fatalf("goals: %+v human=%v cost=%v", s.Goals, s.Human, s.CostUSD)
	}
	if txt := s.Goals[0].Text(); !strings.Contains(txt, "Add refunds\n\nRefunds.\nR1:") || !strings.Contains(txt, "Done when this passes: npm test") {
		t.Errorf("text: %q", txt)
	}
	p := s.goalPrompt(GoalOptions{Max: 2, Focus: "refunds"})
	for _, want := range []string{"Use pnpm.", "refunds", id, "needs_a_person", "at most 2 goals"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if md := s.Markdown(0); !strings.Contains(md, "## Goals") || !strings.Contains(md, "## Needs a person") {
		t.Errorf("markdown: %s", md)
	}
	for name, o := range map[string]string{"not json": "no", "nothing usable": `{"goals":[{"title":"x","goal":"no reqs"}]}`} {
		if err := s.PlanGoals(context.Background(), reply{o}, GoalOptions{}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := s.PlanGoals(context.Background(), reply{out}, GoalOptions{BudgetUSD: 0.10}); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Errorf("the budget stops the call: %v", err)
	}
	empty := &Survey{}
	if err := empty.PlanGoals(context.Background(), reply{out}, GoalOptions{}); err != nil || empty.Goals != nil {
		t.Error("no findings, no call")
	}
}

// A status entry that points at a plan section carries that section's text.
func TestLinkedPlanText(t *testing.T) {
	dir := repo(t, map[string]string{
		"docs/status.md": "# Status\n\n## Payouts\n\nNot yet implemented; see the [payout amendment](plan.md#2026-12-10-payouts-amendment) and [the intro](#status).\n",
		"docs/plan.md":   "# Plan\n\n## 2026-12-10 payouts amendment\n\nSellers get a weekly payout. A payout lists every settled invoice.\n\n## Other\n\nx\n",
	})
	s, _ := Scan(context.Background(), Options{Root: dir, SkipChecks: true})
	var f *Finding
	for i := range s.Findings {
		if strings.Contains(s.Findings[i].Title, "Payouts") {
			f = &s.Findings[i]
		}
	}
	if f == nil || !strings.Contains(f.Detail, "Linked plan text: docs/plan.md#2026-12-10-payouts-amendment: Sellers get a weekly payout.") {
		t.Fatalf("finding: %+v", f)
	}
	if slug("2026-12-10 General wholesale, deterministic outcomes") != "2026-12-10-general-wholesale-deterministic-outcomes" {
		t.Error("slug")
	}
	if linkedSections(dir, "docs/status.md", "[x](../outside.md#a) [y](none.md#b)", 100) != "" {
		t.Error("links outside the repository or to missing files")
	}
}

// The planner is told an environment failure is not a goal, and a large
// goal goes to the team.
func TestPlannerSeesEnvironmentAndSize(t *testing.T) {
	s := &Survey{Root: t.TempDir(), Findings: []Finding{{ID: "f-1", Kind: KindPlan, Title: "x"}},
		Checks: []Check{{Name: "smoke", Environment: "Executable doesn't exist"}, {Name: "ui", TimedOut: true}}}
	p := s.goalPrompt(GoalOptions{})
	if !strings.Contains(p, "smoke (): fails here for want of a tool or service (Executable doesn't exist): not a code problem, never a goal") ||
		!strings.Contains(p, "did not finish in the survey's time limit") {
		t.Errorf("prompt: %s", p)
	}
	got := s.keep([]Goal{{Title: "big", Goal: "R1: x", Route: "solo", Size: "l"}}, 5)
	if got[0].Route != "team" {
		t.Errorf("a large goal: %+v", got[0])
	}
}

func TestRunnableCheck(t *testing.T) {
	s := &Survey{Checks: []Check{{Name: "lint", Command: "npm run lint", Passed: true}, {Name: "smoke", Command: "npm run test:smoke", Environment: "x"}, {Name: "unit", Command: "npm run test:unit", Passed: true}}}
	if got := s.runnableCheck("npm test"); got != "npm run lint && npm run test:unit" {
		t.Errorf("whole suite with a broken step: %q", got)
	}
	if got := s.runnableCheck("npx vitest run tests/a.test.ts"); got != "npx vitest run tests/a.test.ts" {
		t.Errorf("a narrowed check stays: %q", got)
	}
	if got := (&Survey{}).runnableCheck("npm test"); got != "npm test" {
		t.Errorf("no checks ran: %q", got)
	}
}

func TestRunCommand(t *testing.T) {
	s := &Survey{Goals: []Goal{{Route: "solo"}, {Route: "team"}}}
	if got := s.RunCommand(1); got != "relay run -route team -goal-file goal-2.md" {
		t.Errorf("bare: %s", got)
	}
	s.Config, s.Dir = "/home/me/.relay/app.json", "/repo/.git/relay/survey/1"
	if got := s.RunCommand(0); got != "relay run -c /home/me/.relay/app.json -route solo -goal-file /repo/.git/relay/survey/1/goal-1.md" {
		t.Errorf("full: %s", got)
	}
}
