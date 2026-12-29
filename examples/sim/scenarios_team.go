// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/workspace"
)

// Team scenarios: builders working at the same time on the team channel,
// against a control with the channel off; and checks run in a sandbox.

// teamScenarios: agents working at the same time coordinate like a dev team.
func teamScenarios() []Scenario {
	plan := `{"summary":"the api part and its registry entry","tasks":[
		{"id":"core","title":"own the registry","instructions":"create app/registry.go listing the app's parts","acceptance":"registry lists core and api","difficulty":"easy"},
		{"id":"api","title":"add the api part","instructions":"add app/api.go; the api must be listed in the registry too","acceptance":"api exists and is registered","difficulty":"easy"}]}`
	var out []Scenario
	out = append(out, Scenario{
		Name: "team-channel",
		Why: "two workers build at the same time and both need app/registry.go; core claims it, api sees the claim on the team channel, " +
			"asks an advisor which key to use, and asks core to add its entry instead of editing the file, so nothing conflicts",
		Personas: []*Persona{{Name: "lead", ToolStyle: "native", Plan: plan}, {Name: "dev", ToolStyle: "native", Team: true}, {Name: "senior", ToolStyle: "native"}},
		Config: func(u string) map[string]any {
			return obj{
				"agents":     obj{"lead": oa(u, "lead"), "dev": oa(u, "dev"), "senior": an(u, "senior")},
				"roles":      obj{"planner": "lead", "worker": "dev", "verifier": "lead"},
				"gates":      goGates,
				"parallel":   2,
				"resilience": fast,
				"team":       obj{"enabled": true, "advisors": []string{"senior"}, "max_asks": 2},
				"factory": obj{"stages": []obj{
					{"name": "build", "kind": "relay", "agent": "dev"},
					{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build"},
				}},
			}
		},
		Items:  1,
		Checks: teamChannelChecks,
	})
	// The control: the same plan and the same developers with the channel off.
	out = append(out, Scenario{
		Name:     "team-off-control",
		Why:      "the same two workers and plan with the team channel off: neither can see the other, both edit app/registry.go, and the merge conflicts",
		Personas: []*Persona{{Name: "lead", ToolStyle: "native", Plan: plan}, {Name: "dev", ToolStyle: "native", Team: true}},
		Config: func(u string) map[string]any {
			return obj{
				"agents":     obj{"lead": oa(u, "lead"), "dev": oa(u, "dev")},
				"roles":      obj{"planner": "lead", "worker": "dev", "verifier": "lead"},
				"gates":      goGates,
				"parallel":   2,
				"max_rounds": 1,
				"resilience": fast,
				"factory": obj{"stages": []obj{
					{"name": "build", "kind": "relay", "agent": "dev", "max_rework": 0},
				}},
			}
		},
		Items: 1,
		Checks: func(r *Run) []Check {
			conflicts := mergeConflicts(r.Repo)
			_, err := os.Stat(filepath.Join(workspace.StateDir(r.Repo), "factory", "team.jsonl"))
			return []Check{
				expect("without the channel, both edited the registry and a merge conflicted", conflicts >= 1, "%d conflicts", conflicts),
				expect("no team channel was opened", os.IsNotExist(err), "%v", err),
			}
		},
	})
	return out
}

// sandboxScenarios: the line's checks run in bubblewrap. Skipped where
// bubblewrap cannot start (no binary, or user namespaces disabled).
func sandboxScenarios() []Scenario {
	if exec.Command("bwrap", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-net", "true").Run() != nil {
		return nil
	}
	secret := filepath.Join(os.TempDir(), fmt.Sprintf("relay-sim-secret-%d", os.Getpid()))
	// The check fails if it can read the secret, write outside the checkout,
	// or reach the network; it passes only inside the sandbox.
	confined := fmt.Sprintf(`! cat %q 2>/dev/null && ! touch /etc/relay-sim 2>/dev/null && test "$(grep -c : /proc/net/dev)" -le 1 && %s`, secret, gate)
	return []Scenario{{
		Name:     "sandboxed-checks",
		Why:      "the qa check runs in bubblewrap: it must build and test the code while unable to read a secret file, write outside the checkout or reach the network",
		Personas: []*Persona{{Name: "dev", ToolStyle: "native", Review: "pass"}},
		Setup: func(string) {
			_ = os.WriteFile(secret, []byte("SECRET"), 0o600)
		},
		Config: func(u string) map[string]any {
			return obj{
				"agents":     obj{"dev": oa(u, "dev")},
				"roles":      obj{"planner": "dev", "worker": "dev", "verifier": "dev"},
				"gates":      goGates,
				"resilience": fast,
				"sandbox":    obj{"kind": "bwrap", "hide": []string{secret}},
				"factory": obj{"stages": []obj{
					{"name": "build", "kind": "relay", "agent": "dev"},
					{"name": "qa", "kind": "gate", "run": confined, "on_fail": "build"},
				}},
			}
		},
		Items: 2,
		Checks: func(r *Run) []Check {
			_ = os.Remove(secret)
			return []Check{
				allDone(r, 2),
				perItem(r, "qa", 1),
			}
		},
	}}
}

// teamChannelChecks reads the team-channel scenario's board and branch.
func teamChannelChecks(r *Run) []Check {
	var reg string
	if len(r.Items) == 1 {
		reg, _ = sh(r.Repo, time.Minute, "git", "show", r.Items[0].Branch+":app/registry.go")
	}
	conflicts := mergeConflicts(r.Repo)
	b := readBoard(r.Repo)
	advice := r.Personas["senior"].Verdicts["advice"]
	return []Check{
		expect("every agent on the channel has its own name", b.uniqueNames(), "%v", b.seat),
		allDone(r, 1),
		expect("both workers ran at the same time", r.Personas["dev"].MaxInflight >= 2, "max in flight %d", r.Personas["dev"].MaxInflight),
		expect("the registry lists core then api, written by core alone", strings.Contains(reg, `{"core", "api"}`), "%q", strings.TrimSpace(reg)),
		expect("no merge conflicted, so no task was redone", conflicts == 0, "%d conflicts", conflicts),
		expect("core's claim on the registry went out on the channel", b.did("core", "claim", "app/registry.go"), "%v", b.seat),
		expect("api asked core over the channel instead of editing the file", b.did("api", "question", "app/registry.go") && !b.did("api", "claim", "app/registry.go"), ""),
		expect("the advisor answered api's question once", advice == 1 && b.has("answer"), "advice %d", advice),
		expect("the lead posted the plan and both workers posted done", b.did("lead", "plan", "") && b.did("core", "done", "") && b.did("api", "done", ""), ""),
	}
}

// mergeConflicts counts the merge conflicts in every run's log.
func mergeConflicts(repo string) int {
	logs, _ := filepath.Glob(filepath.Join(workspace.StateDir(repo), "runs", "*", "relay.log"))
	n := 0
	for _, l := range logs {
		b, _ := os.ReadFile(l)
		n += strings.Count(string(b), "merge conflict")
	}
	return n
}

// board is the factory floor's team channel as the driver reads it: each
// agent has a unique name, and its join message says which task it works.
type board struct {
	msgs []boardMsg
	seat map[string]string // name -> task
}

type boardMsg struct {
	From, To, Kind, Text, Seat string
	Files                      []string
}

func readBoard(repo string) board {
	data, _ := os.ReadFile(filepath.Join(workspace.StateDir(repo), "factory", "team.jsonl"))
	b := board{seat: map[string]string{}}
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var m boardMsg
		if json.Unmarshal([]byte(l), &m) != nil {
			continue
		}
		b.msgs = append(b.msgs, m)
		if m.Kind == "join" {
			b.seat[m.From] = m.Seat[strings.LastIndex(m.Seat, "/")+1:]
		}
	}
	return b
}

// did reports whether the agent working task posted a message of kind,
// about file when file is given.
func (b board) did(task, kind, file string) bool {
	for _, m := range b.msgs {
		if b.seat[m.From] == task && m.Kind == kind && (file == "" || len(m.Files) > 0 && m.Files[0] == file) {
			return true
		}
	}
	return false
}

func (b board) has(kind string) bool {
	for _, m := range b.msgs {
		if m.Kind == kind {
			return true
		}
	}
	return false
}

// uniqueNames reports whether at least three agents joined, each under its
// own name and each on its own task.
func (b board) uniqueNames() bool {
	tasks := map[string]bool{}
	for _, t := range b.seat {
		tasks[t] = true
	}
	return len(b.seat) >= 3 && len(tasks) == len(b.seat)
}
