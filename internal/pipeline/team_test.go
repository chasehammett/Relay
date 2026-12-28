// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/team"
)

// Two workers run at the same time and coordinate like a dev team: the
// second waits, live, for the first to announce the function it is adding,
// asks an advisor a question, and builds on the answer. The verifier then
// reads the whole conversation.
func TestTeamWorkersCoordinateLive(t *testing.T) {
	plan := `{"summary":"a sum library and its CLI","tasks":[
		{"id":"t1","title":"add Sum","instructions":"write sum.txt","acceptance":"sum.txt"},
		{"id":"t2","title":"add the CLI","instructions":"write cli.txt using t1's function","acceptance":"cli.txt"}]}`
	var mu sync.Mutex
	running := 0
	peak := 0
	enter := func() func() {
		mu.Lock()
		running++
		if running > peak {
			peak = running
		}
		mu.Unlock()
		return func() { mu.Lock(); running--; mu.Unlock() }
	}
	wk := agent.Func{ID: "cheap", F: func(ctx context.Context, r agent.Request) (agent.Result, error) {
		defer enter()()
		if r.Team == nil {
			return agent.Result{}, errors.New("worker was not seated on the team")
		}
		if !strings.Contains(r.Prompt, "TEAM: you are") || !strings.Contains(r.Prompt, "[plan]") || !strings.Contains(r.Prompt, "Who is who:") {
			return agent.Result{}, errors.New("worker prompt lacks the team section and the lead's plan")
		}
		switch taskID(r.Prompt) {
		case "t1":
			time.Sleep(50 * time.Millisecond) // t2 is running and waiting by now
			if err := r.Team.Post("note", "", "the function is SumAll(xs []int) int", []string{"sum.txt"}); err != nil {
				return agent.Result{}, err
			}
			return agent.Result{Output: "added SumAll"}, writeFile(r.Dir, "sum.txt", "SumAll\n")
		case "t2":
			deadline := time.Now().Add(5 * time.Second)
			var heard string
			if strings.Contains(r.Prompt, "SumAll") { // t1 may have spoken before t2 started
				heard = "SumAll"
			}
			for heard == "" && time.Now().Before(deadline) {
				news, err := r.Team.Unread()
				if err != nil {
					return agent.Result{}, err
				}
				if i := strings.Index(news, "SumAll"); i >= 0 {
					heard = "SumAll"
				}
				time.Sleep(10 * time.Millisecond)
			}
			if heard == "" {
				return agent.Result{}, errors.New("t2 never heard from t1")
			}
			advice, err := r.Team.Ask(ctx, "advisor", "should the CLI print a trailing newline?")
			if err != nil {
				return agent.Result{}, err
			}
			return agent.Result{Output: "built on " + heard}, writeFile(r.Dir, "cli.txt", "calls "+heard+"; "+advice+"\n")
		}
		return agent.Result{}, errors.New("unexpected task")
	}}
	var verifierSaw string
	verifier := agent.Func{ID: "verifier", F: func(_ context.Context, r agent.Request) (agent.Result, error) {
		verifierSaw = r.Prompt
		return agent.Result{Output: pass}, nil
	}}
	advisor := agent.Func{ID: "advisor", F: func(_ context.Context, r agent.Request) (agent.Result, error) {
		if !r.ReadOnly || !strings.Contains(r.Prompt, "QUESTION FROM Finch") {
			return agent.Result{}, errors.New("advisor must be read-only and see the question")
		}
		return agent.Result{Output: "yes, end with a newline", CostUSD: 0.02}, nil
	}}
	cfg := &config.Config{Parallel: 2, Team: config.Team{Enabled: true, Advisors: []string{"advisor"}}}
	f := setup(t, cfg, static("planner", plan), wk, nil, verifier)
	f.p.Advisors = map[string]agent.Agent{"advisor": advisor}

	rep, err := f.p.Run(context.Background(), "sum library with a CLI")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Passed {
		t.Fatalf("run did not pass: %+v", rep.Outcomes)
	}
	if peak != 2 {
		t.Fatalf("the two workers should run at the same time; peak concurrency %d", peak)
	}
	if got := branchFile(t, f.repoDir, rep.Integration, "cli.txt"); got != "calls SumAll; yes, end with a newline\n" {
		t.Fatalf("t2 should build on t1's announcement and the advisor's answer: %q", got)
	}
	// Names are handed out in plan order: t1 is Wren, t2 is Finch, the lead is Heron.
	for _, want := range []string{"TEAM CHANNEL", "Heron [plan]", "- Wren, t1: add Sum", "Wren [note] (sum.txt): the function is SumAll", "Finch -> advisor [question]", "advisor -> Finch [answer]", "Wren [done]: merged: add Sum"} {
		if !strings.Contains(verifierSaw, want) {
			t.Errorf("verifier prompt lacks %q", want)
		}
	}
	if rep.Team == nil || rep.Team.ByKind["plan"] != 1 || rep.Team.ByKind["done"] != 2 || rep.Team.ByKind["answer"] != 1 {
		t.Fatalf("team stats: %+v", rep.Team)
	}
	var advisorCost float64
	for _, e := range f.p.Ledger.Entries() {
		if e.Role == "advisor" {
			advisorCost += e.CostUSD
		}
	}
	if advisorCost != 0.02 {
		t.Fatalf("the advisor's answer is metered in the ledger: %v", advisorCost)
	}
}

// Off by default: no board, no team section, no team in the request.
func TestTeamIsOffByDefault(t *testing.T) {
	plan := `{"summary":"one","tasks":[{"id":"t1","title":"add a","instructions":"write a.txt","acceptance":"A"}]}`
	wk := agent.Func{ID: "w", F: func(_ context.Context, r agent.Request) (agent.Result, error) {
		if r.Team != nil || strings.Contains(r.Prompt, "TEAM:") {
			return agent.Result{}, errors.New("team mode leaked into a run without it")
		}
		return agent.Result{Output: "ok"}, writeFile(r.Dir, "a.txt", "A\n")
	}}
	f := setup(t, &config.Config{}, static("planner", plan), wk, nil, static("verifier", pass))
	rep, err := f.p.Run(context.Background(), "a")
	if err != nil || !rep.Passed || rep.Team != nil {
		t.Fatalf("run: %v %+v", err, rep.Team)
	}
	if _, err := os.Stat(filepath.Join(f.p.Repo.RunDir(), "team.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("no board without the team: %v", err)
	}
}

// A CLI agent is told the shell commands and gets the board in its env.
func TestTeamSectionForCLIAgents(t *testing.T) {
	cfg := &config.Config{Team: config.Team{Enabled: true, Advisors: []string{"opus"}}}
	f := setup(t, cfg, static("planner", "{}"), static("w", ""), nil, static("v", pass))
	if err := f.p.openTeam(); err != nil {
		t.Fatal(err)
	}
	cli := &agent.CLI{ID: "claude", Command: []string{"claude", "-p", agent.PromptPlaceholder}}
	s := f.p.teamSection(cli, f.p.seat("t3", "t3", ""))
	for _, want := range []string{`you are Wren`, "relay team read", "relay team claim", "relay team ask -to NAME", "advisors: opus"} {
		if !strings.Contains(s, want) {
			t.Errorf("CLI team section lacks %q:\n%s", want, s)
		}
	}
	env := strings.Join(f.p.member("t3", "t3", "").Env(), " ")
	if !strings.Contains(env, team.EnvBoard+"="+filepath.Join(f.p.Repo.RunDir(), "team.jsonl")) || !strings.Contains(env, team.EnvMember+"=Wren") {
		t.Fatalf("env: %s", env)
	}
}

// No proof, no merge: a required proof command that leaves no evidence
// fails the round, whatever the verifier says; once the workers make the
// app produce evidence, the run passes and the verifier saw it.
func TestRequiredProof(t *testing.T) {
	plan := `{"summary":"one","tasks":[{"id":"t1","title":"add the page","instructions":"write page.html","acceptance":"page"}]}`
	wk := agent.Func{ID: "w", F: func(_ context.Context, r agent.Request) (agent.Result, error) {
		if strings.Contains(r.Prompt, "Prove the change works") {
			// the fix round: make the screenshot script work
			return agent.Result{Output: "ok"}, writeFile(r.Dir, "shot.sh", "printf PNG > \"$RELAY_PROOF_DIR/home.png\"\n")
		}
		return agent.Result{Output: "ok"}, writeFile(r.Dir, "page.html", "<h1>hi</h1>\n")
	}}
	var prompts []string
	verifier := agent.Func{ID: "v", F: func(_ context.Context, r agent.Request) (agent.Result, error) {
		prompts = append(prompts, r.Prompt)
		return agent.Result{Output: pass}, nil
	}}
	cfg := &config.Config{MaxRounds: 3, Proof: &config.ProofSpec{Run: "test ! -f shot.sh || sh shot.sh", Required: true}}
	f := setup(t, cfg, static("planner", plan), wk, nil, verifier)
	rep, err := f.p.Run(context.Background(), "a page")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Passed || rep.Rounds != 2 {
		t.Fatalf("want a pass in round 2 after the proof fix, got passed=%v rounds=%d verdict=%+v", rep.Passed, rep.Rounds, rep.Verdict)
	}
	if !strings.Contains(prompts[0], "evidence files: none") || !strings.Contains(prompts[1], "evidence files: home.png") {
		t.Fatalf("the verifier sees the proof each round:\n%s\n---\n%s", prompts[0], prompts[1])
	}
	if rep.Proof == nil || len(rep.Proof.Images()) != 1 {
		t.Fatalf("report proof: %+v", rep.Proof)
	}
	if _, err := os.Stat(filepath.Join(rep.Proof.Dir, "home.png")); err != nil {
		t.Fatalf("evidence is kept with the run: %v", err)
	}
}

// A teammate who starts after a file was claimed is still told who holds
// it: its cursor moves past the claim, so the prompt must carry it (found
// by the team-channel simulation, 1 run in 12).
func TestLateTeammateSeesEarlierClaims(t *testing.T) {
	f := setup(t, &config.Config{Team: config.Team{Enabled: true}}, static("planner", "{}"), static("w", ""), nil, static("v", pass))
	if err := f.p.openTeam(); err != nil {
		t.Fatal(err)
	}
	core := f.p.seat("core", "core", "")
	if who := core.Touch("app/registry.go"); who != "" {
		t.Fatal(who)
	}
	api := f.p.seat("api", "api", "")
	s := f.p.teamSection(static("w", ""), api)
	if !strings.Contains(s, "app/registry.go: held by Wren") || !strings.Contains(s, "- Wren: builder on core") {
		t.Fatalf("the late teammate's prompt must name the claim:\n%s", s)
	}
	if got, _ := api.Unread(); got != "" {
		t.Fatalf("nothing is delivered twice: %q", got)
	}
	if own := f.p.teamSection(static("w", ""), core); strings.Contains(own, "held by Wren") {
		t.Fatalf("a teammate is not told about its own claims:\n%s", own)
	}
}

// The planner says the goal back in its own words, and every worker builds
// from that reading as well as the goal.
func TestPlannerRestatesTheGoal(t *testing.T) {
	plan := `{"understanding":"they want a.txt saying A, and nothing else changed","summary":"one","tasks":[{"id":"t1","title":"add a","instructions":"write a.txt","acceptance":"A"}]}`
	var saw string
	wk := agent.Func{ID: "w", F: func(_ context.Context, r agent.Request) (agent.Result, error) {
		saw = r.Prompt
		return agent.Result{Output: "ok"}, writeFile(r.Dir, "a.txt", "A\n")
	}}
	f := setup(t, &config.Config{Team: config.Team{Enabled: true}}, static("planner", plan), wk, nil, static("v", pass))
	rep, err := f.p.Run(context.Background(), "a file")
	if err != nil || !rep.Passed {
		t.Fatalf("run: %v", err)
	}
	if rep.Plan.Understanding == "" || !strings.Contains(saw, "THE PLANNER'S READING OF IT:\nthey want a.txt saying A") {
		t.Fatalf("worker prompt:\n%s", saw)
	}
	if !strings.Contains(saw, "The goal, as I understand it: they want a.txt") {
		t.Fatalf("the lead's plan on the channel carries its reading:\n%s", saw)
	}
}
