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
)

type obj = map[string]any

func oa(url, name string, extra ...obj) obj {
	a := obj{"type": "openai", "base_url": url + "/p/" + name + "/v1", "model_id": name, "max_concurrency": 4, "context_tokens": 32768}
	for _, e := range extra {
		for k, v := range e {
			a[k] = v
		}
	}
	return a
}

func an(url, name string, extra ...obj) obj {
	a := obj{"type": "anthropic", "base_url": url + "/p/" + name, "model_id": "claude-sim-" + name, "max_concurrency": 4}
	for _, e := range extra {
		for k, v := range e {
			a[k] = v
		}
	}
	return a
}

var fast = obj{"backoff_seconds": 0.1, "max_backoff_seconds": 1}

// The project is a Go module; the gates run its vet and tests, inside the
// worker's call (relay's in-loop check), after each attempt, and at the qa
// station.
var goGates = []obj{{"name": "vet", "run": "go vet ./..."}, {"name": "test", "run": "go test -count=1 ./..."}}

const gate = "go vet ./... && go test -count=1 ./..."

func allDone(r *Run, n int) Check {
	var bad []string
	for _, it := range r.Items {
		if it.Status != "done" {
			bad = append(bad, fmt.Sprintf("%s=%s@%s %s", it.Title, it.Status, it.Stage, it.Reason))
		}
	}
	return expect(fmt.Sprintf("all %d items shipped", n), len(r.Items) == n && len(bad) == 0, "%d/%d done %s", r.count("done"), n, strings.Join(bad, "; "))
}

func perItem(r *Run, stage string, want int) Check {
	var off []string
	for _, it := range r.Items {
		if it.Visits[stage] != want {
			off = append(off, fmt.Sprintf("%s:%d", it.Title, it.Visits[stage]))
		}
	}
	return expect(fmt.Sprintf("each item visits %s %d time(s)", stage, want), len(off) == 0, "off: %v", off)
}

func repaired(r *Run, name string) Check {
	p := r.Personas[name]
	return expect(name+": every tool call written as text was repaired and run", p.TextCalls > 0 && p.TextCallsOK == p.TextCalls, "%d/%d", p.TextCallsOK, p.TextCalls)
}

func scenarios() []Scenario {
	var out []Scenario
	for _, group := range []func() []Scenario{testScenarios, providerScenarios, toolScenarios, flakyScenarios, fallbackScenarios, quorumScenarios, noVerdictScenarios, lateVerdictScenarios, andonScenarios, loadScenarios, compactionScenarios, splitScenarios, teamScenarios, sandboxScenarios} {
		out = append(out, group()...)
	}
	return out
}

// providerScenarios: Three providers on one line, two wire formats.
func providerScenarios() []Scenario {
	var out []Scenario
	out = append(out, Scenario{
		Name: "mixed-wire",
		Why:  "a local model (Qwen-style text tool calls), GPT and Claude over the Anthropic API on one line, with a cascade and a review panel",
		Personas: []*Persona{
			{Name: "qwen", ToolStyle: "qwen"},
			{Name: "gpt", ToolStyle: "native", Review: "pass"},
			{Name: "claude", ToolStyle: "native", Review: "strict-once"},
		},
		Config: func(u string) map[string]any {
			return obj{
				"agents":     obj{"qwen": oa(u, "qwen"), "gpt": oa(u, "gpt"), "claude": an(u, "claude")},
				"roles":      obj{"planner": "claude", "worker": "qwen", "verifier": "gpt"},
				"gates":      goGates,
				"resilience": fast,
				"factory": obj{"wip": 2, "lessons": true, "stages": []obj{
					{"name": "spec", "kind": "agent", "agent": "qwen", "playbook": "zstack:spec"},
					{"name": "plan-review", "kind": "agent", "agent": "claude", "pass": "verdict", "on_fail": "spec"},
					{"name": "approve-plan", "kind": "human", "on_fail": "spec"},
					{"name": "build", "kind": "relay", "cascade": []string{"qwen", "gpt"}},
					{"name": "review", "kind": "agent", "panel": []string{"claude", "gpt"}, "quorum": "all", "on_fail": "build"},
					{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build"},
					{"name": "ship", "kind": "human"},
				}},
			}
		},
		Items: 4, Approve: true,
		Checks: func(r *Run) []Check {
			b := r.agentsAt("build")
			return []Check{
				allDone(r, 4),
				perItem(r, "review", 2),
				perItem(r, "build", 2),
				expect("the cascade gave each rebuild to the next agent", b["qwen"] == 4 && b["gpt"] == 4, "%v", b),
				expect("Claude was reached over the Messages API", r.Personas["claude"].Anthropic > 0 && r.Personas["claude"].OpenAI == 0, "anthropic %d, openai %d", r.Personas["claude"].Anthropic, r.Personas["claude"].OpenAI),
				repaired(r, "qwen"),
				expect("the strict reviewer failed each item once, then passed it", r.Personas["claude"].Verdicts["review:FAIL"] == 4 && r.Personas["claude"].Verdicts["review:PASS"] == 4, "%v", r.Personas["claude"].Verdicts),
			}
		},
	})
	return out
}

// toolScenarios: Every sloppy tool-call style a small model produces, on both wires.
func toolScenarios() []Scenario {
	var out []Scenario
	for _, v := range []struct{ style, wire string }{{"hermes", "openai"}, {"qwen", "openai"}, {"fenced", "openai"}, {"broken", "openai"}, {"alias", "openai"}, {"alias", "anthropic"}, {"hermes", "anthropic"}} {
		v := v
		name := "w-" + v.style
		out = append(out, Scenario{
			Name:     "tools-" + v.style + "-" + v.wire,
			Why:      "a worker that sends " + v.style + " tool calls over the " + v.wire + " API",
			Personas: []*Persona{{Name: name, ToolStyle: v.style}, {Name: "judge", ToolStyle: "native", Review: "pass"}},
			Config: func(u string) map[string]any {
				w := oa(u, name)
				if v.wire == "anthropic" {
					w = an(u, name)
				}
				return obj{
					"agents": obj{name: w, "judge": oa(u, "judge")},
					"roles":  obj{"planner": "judge", "worker": name, "verifier": "judge"},
					"gates":  goGates,
					"factory": obj{"stages": []obj{
						{"name": "build", "kind": "relay", "agent": name},
						{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build", "max_rework": 1},
					}},
				}
			},
			Items: 2,
			Checks: func(r *Run) []Check {
				cs := []Check{allDone(r, 2), perItem(r, "build", 1)}
				if v.style == "hermes" || v.style == "qwen" || v.style == "fenced" {
					cs = append(cs, repaired(r, name))
				}
				return cs
			},
		})
	}
	return out
}

// flakyScenarios: A provider that errors and rate-limits.
func flakyScenarios() []Scenario {
	var out []Scenario
	out = append(out, Scenario{
		Name:     "flaky-provider",
		Why:      "every agent call goes to a server that returns 500 on every 3rd request and 429 on every 5th",
		Personas: []*Persona{{Name: "flaky", ToolStyle: "native", Review: "pass", ErrEvery: 3, LimitEvery: 5}},
		Config: func(u string) map[string]any {
			return obj{
				"agents":     obj{"flaky": oa(u, "flaky")},
				"roles":      obj{"planner": "flaky", "worker": "flaky", "verifier": "flaky"},
				"gates":      goGates,
				"resilience": fast,
				"factory": obj{"wip": 2, "stages": []obj{
					{"name": "spec", "kind": "agent", "agent": "flaky"},
					{"name": "build", "kind": "relay", "agent": "flaky"},
					{"name": "review", "kind": "agent", "agent": "flaky", "pass": "verdict", "on_fail": "build"},
					{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build"},
				}},
			}
		},
		Items: 3,
		Checks: func(r *Run) []Check {
			errs := 0
			for _, it := range r.Items {
				for _, h := range it.History {
					if h.Result == "error" {
						errs++
					}
				}
			}
			return []Check{
				allDone(r, 3),
				expect("errors were injected", r.Personas["flaky"].Injected > 0, "%d", r.Personas["flaky"].Injected),
				// About half of all requests fail, so a call can lose all three
				// of its tries now and then; the station retry covers that.
				expect("retries absorbed almost every injected error before it reached a station", errs*10 <= int(r.Personas["flaky"].Injected), "%d of %d injected errors reached a station", errs, r.Personas["flaky"].Injected),
			}
		},
	})
	return out
}

// fallbackScenarios: A dead endpoint with a fallback configured.
func fallbackScenarios() []Scenario {
	var out []Scenario
	out = append(out, Scenario{
		Name:     "dead-with-fallback",
		Why:      "the configured agent's server is down (503) and resilience.fallbacks names a healthy one",
		Personas: []*Persona{{Name: "dead", Dead: true}, {Name: "good", ToolStyle: "native", Review: "pass"}},
		Config: func(u string) map[string]any {
			return obj{
				"agents":     obj{"dead": oa(u, "dead"), "good": oa(u, "good")},
				"roles":      obj{"planner": "good", "worker": "dead", "verifier": "good"},
				"gates":      goGates,
				"resilience": obj{"backoff_seconds": 0.1, "max_backoff_seconds": 1, "call_retries": 1, "fallbacks": obj{"dead": "good"}},
				"factory": obj{"stages": []obj{
					{"name": "spec", "kind": "agent", "agent": "dead"},
					{"name": "build", "kind": "relay", "agent": "dead"},
					{"name": "review", "kind": "agent", "agent": "dead", "pass": "verdict", "on_fail": "build"},
					{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build"},
				}},
			}
		},
		Items: 2,
		Checks: func(r *Run) []Check {
			return []Check{
				allDone(r, 2),
				expect("the fallback did the work", r.Personas["good"].Requests > 0, "good served %d requests", r.Personas["good"].Requests),
				expect("agent stations record who really worked", r.agentsAt("spec")["good"] == 2, "spec by %v", r.agentsAt("spec")),
			}
		},
	})
	return out
}

// quorumScenarios: Panel quorum semantics, with two strict reviewers and one lenient.
func quorumScenarios() []Scenario {
	var out []Scenario
	for _, q := range []struct {
		quorum string
		visits int
	}{{"all", 2}, {"majority", 2}, {"any", 1}} {
		q := q
		out = append(out, Scenario{
			Name: "quorum-" + q.quorum,
			Why:  "a three-reviewer panel (one lenient, two that fail the first look) under quorum " + q.quorum,
			Personas: []*Persona{{Name: "builder", ToolStyle: "native"}, {Name: "lenient", ToolStyle: "native", Review: "pass"},
				{Name: "strict-a", ToolStyle: "native", Review: "strict-once"}, {Name: "strict-b", ToolStyle: "native", Review: "strict-once"}},
			Config: func(u string) map[string]any {
				return obj{
					"agents": obj{"builder": oa(u, "builder"), "lenient": oa(u, "lenient"), "strict-a": oa(u, "strict-a"), "strict-b": an(u, "strict-b")},
					"roles":  obj{"planner": "builder", "worker": "builder", "verifier": "builder"},
					"gates":  goGates,
					"factory": obj{"lessons": true, "stages": []obj{
						{"name": "build", "kind": "relay", "agent": "builder"},
						{"name": "review", "kind": "agent", "panel": []string{"lenient", "strict-a", "strict-b"}, "quorum": q.quorum, "on_fail": "build"},
					}},
				}
			},
			Items: 2,
			Checks: func(r *Run) []Check {
				return []Check{allDone(r, 2), perItem(r, "review", q.visits), perItem(r, "build", q.visits)}
			},
		})
	}
	return out
}

// noVerdictScenarios: A reviewer that never gives a verdict.
func noVerdictScenarios() []Scenario {
	var out []Scenario
	out = append(out, Scenario{
		Name:     "no-verdict-reviewer",
		Why:      "a verdict station whose model writes a review but never says PASS or FAIL",
		Personas: []*Persona{{Name: "builder", ToolStyle: "native"}, {Name: "vague", ToolStyle: "native", Review: "no-verdict"}},
		Config: func(u string) map[string]any {
			return obj{
				"agents": obj{"builder": oa(u, "builder"), "vague": oa(u, "vague")},
				"roles":  obj{"planner": "builder", "worker": "builder", "verifier": "builder"},
				"gates":  goGates,
				"factory": obj{"stages": []obj{
					{"name": "build", "kind": "relay", "agent": "builder"},
					{"name": "review", "kind": "agent", "agent": "vague", "pass": "verdict", "on_fail": "build", "max_rework": 1},
				}},
			}
		},
		Items: 1,
		Checks: func(r *Run) []Check {
			return []Check{expect("an unclear review never ships the item", r.count("done") == 0, "%d done", r.count("done")),
				expect("relay asked for the verdict before giving up", r.Personas["vague"].Verdicts["review:"] >= 3*3, "%d verdict-less answers", r.Personas["vague"].Verdicts["review:"])}
		},
	})
	return out
}

// lateVerdictScenarios: A reviewer that forgets its verdict but gives one when asked, on
func lateVerdictScenarios() []Scenario {
	var out []Scenario
	// both wires: relay asks in the same conversation.
	for _, wire := range []string{"openai", "anthropic"} {
		wire := wire
		out = append(out, Scenario{
			Name:     "late-verdict-" + wire,
			Why:      "a reviewer that leaves off its VERDICT line until asked, over the " + wire + " API",
			Personas: []*Persona{{Name: "builder", ToolStyle: "native"}, {Name: "forgetful", ToolStyle: "native", Review: "late"}},
			Config: func(u string) map[string]any {
				rv := oa(u, "forgetful")
				if wire == "anthropic" {
					rv = an(u, "forgetful")
				}
				return obj{
					"agents": obj{"builder": oa(u, "builder"), "forgetful": rv},
					"roles":  obj{"planner": "builder", "worker": "builder", "verifier": "builder"},
					"gates":  goGates,
					"factory": obj{"stages": []obj{
						{"name": "build", "kind": "relay", "agent": "builder"},
						{"name": "review", "kind": "agent", "agent": "forgetful", "pass": "verdict", "on_fail": "build"},
					}},
				}
			},
			Items: 2,
			Checks: func(r *Run) []Check {
				return []Check{allDone(r, 2), perItem(r, "review", 1),
					expect("asked once per item, in the same call", r.Personas["forgetful"].Verdicts["review:"] == 2 && r.Personas["forgetful"].Verdicts["review:PASS"] == 2, "%v", r.Personas["forgetful"].Verdicts)}
			},
		})
	}
	return out
}

// andonScenarios: The andon cord.
func andonScenarios() []Scenario {
	var out []Scenario
	out = append(out, Scenario{
		Name:     "andon",
		Why:      "a gate that always fails, max_rework 1 and stop_after_failures 2, with five items queued one at a time",
		Personas: []*Persona{{Name: "builder", ToolStyle: "native"}},
		Config: func(u string) map[string]any {
			return obj{
				"agents": obj{"builder": oa(u, "builder")},
				"roles":  obj{"planner": "builder", "worker": "builder", "verifier": "builder"},
				"factory": obj{"wip": 1, "stop_after_failures": 2, "stages": []obj{
					{"name": "build", "kind": "relay", "agent": "builder"},
					{"name": "qa", "kind": "gate", "run": "test -f does-not-exist", "on_fail": "build", "max_rework": 1},
				}},
			}
		},
		Items: 5, MaxRound: 1,
		Checks: func(r *Run) []Check {
			return []Check{
				expect("the line stopped after two failures", r.count("failed") == 2 && strings.Contains(r.Events, `"stopped"`), "%d failed, stopped event %v", r.count("failed"), strings.Contains(r.Events, `"stopped"`)),
				expect("nothing new started: one item caught mid-build waits, two never start", r.count("queued") == 3 && neverStarted(r) == 2, "%d queued, %d never started", r.count("queued"), neverStarted(r)),
				perItemAtMost(r, "build", 2),
			}
		},
	})
	return out
}

// loadScenarios: Load: many items, tight concurrency limits.
func loadScenarios() []Scenario {
	var out []Scenario
	out = append(out, Scenario{
		Name: "load",
		Why:  "16 items, WIP 6, each worker capped at 2 concurrent calls, 40 ms per reply",
		Personas: []*Persona{{Name: "w1", ToolStyle: "native", Delay: 40e6}, {Name: "w2", ToolStyle: "hermes", Delay: 40e6},
			{Name: "judge", ToolStyle: "native", Review: "pass"}},
		Config: func(u string) map[string]any {
			return obj{
				"agents": obj{"w1": oa(u, "w1", obj{"max_concurrency": 2}), "w2": oa(u, "w2", obj{"max_concurrency": 2}), "judge": oa(u, "judge", obj{"max_concurrency": 16})},
				"roles":  obj{"planner": "judge", "worker": "w2", "verifier": "judge"},
				"gates":  goGates,
				"factory": obj{"wip": 6, "stages": []obj{
					{"name": "spec", "kind": "agent", "agent": "w1"},
					{"name": "build", "kind": "relay", "agent": "w2"},
					{"name": "review", "kind": "agent", "agent": "judge", "pass": "verdict", "on_fail": "build"},
					{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build"},
				}},
			}
		},
		Items: 16,
		Checks: func(r *Run) []Check {
			return []Check{
				allDone(r, 16),
				perItem(r, "build", 1),
				expect("w1 never had more than 2 calls in flight", r.Personas["w1"].MaxInflight <= 2, "%d", r.Personas["w1"].MaxInflight),
				expect("w2 never had more than 2 calls in flight", r.Personas["w2"].MaxInflight <= 2, "%d", r.Personas["w2"].MaxInflight),
				expect("the line ran items in parallel up to the cap", r.Personas["w1"].MaxInflight == 2, "w1 max in flight %d", r.Personas["w1"].MaxInflight),
				repaired(r, "w2"),
			}
		},
	})
	return out
}

// compactionScenarios: Context pressure, on both wires.
func compactionScenarios() []Scenario {
	var out []Scenario
	for _, wire := range []string{"openai", "anthropic"} {
		wire := wire
		out = append(out, Scenario{
			Name:     "compaction-" + wire,
			Why:      "a worker with an 8K window that reads a 300 KB file and greps it five times, over the " + wire + " API",
			Personas: []*Persona{{Name: "big", ToolStyle: "native", Big: true}, {Name: "judge", ToolStyle: "native"}},
			Setup: func(repo string) {
				var b strings.Builder
				for i := 0; b.Len() < 300<<10; i++ {
					fmt.Fprintf(&b, "line %d: some log output that nobody needs to read in full\n", i)
				}
				_ = os.WriteFile(filepath.Join(repo, "BIG.txt"), []byte(b.String()), 0o644)
			},
			Config: func(u string) map[string]any {
				w := oa(u, "big", obj{"context_tokens": 8192})
				if wire == "anthropic" {
					w = an(u, "big", obj{"context_tokens": 8192})
				}
				return obj{
					"agents": obj{"big": w, "judge": oa(u, "judge")},
					"roles":  obj{"planner": "judge", "worker": "big", "verifier": "judge"},
					"gates":  goGates,
					"factory": obj{"stages": []obj{
						{"name": "build", "kind": "relay", "agent": "big"},
						{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build", "max_rework": 1},
					}},
				}
			},
			Items: 1,
			Checks: func(r *Run) []Check {
				return []Check{allDone(r, 1), expect("relay compacted the conversation", r.Personas["big"].Compacted > 0, "%d requests carried compaction marks", r.Personas["big"].Compacted)}
			},
		})
	}
	return out
}

// testScenarios: tests decide. A worker whose first draft fails its own
// test is shown the failure inside its call and fixes it; a worker that
// never fixes its code never ships.
func testScenarios() []Scenario {
	return []Scenario{{
		Name:     "tdd-buggy-worker",
		Why:      "a worker whose first draft fails its own test; relay runs go test inside the call and shows it the failure",
		Personas: []*Persona{{Name: "buggy", ToolStyle: "native", Buggy: true}, {Name: "judge", ToolStyle: "native", Review: "pass"}},
		Config: func(u string) map[string]any {
			return obj{
				"agents": obj{"buggy": oa(u, "buggy"), "judge": an(u, "judge")},
				"roles":  obj{"planner": "judge", "worker": "buggy", "verifier": "judge"},
				"gates":  goGates,
				"factory": obj{"stages": []obj{
					{"name": "build", "kind": "relay", "agent": "buggy"},
					{"name": "review", "kind": "agent", "agent": "judge", "pass": "verdict", "on_fail": "build"},
					{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build"},
				}},
			}
		},
		Items: 3,
		Checks: func(r *Run) []Check {
			b := r.Personas["buggy"]
			return []Check{
				allDone(r, 3),
				perItem(r, "build", 1),
				expect("each failing first draft was caught by go test inside the call and fixed there", b.TestFails == 3 && b.Fixes == 3, "saw %d failures, fixed %d", b.TestFails, b.Fixes),
			}
		},
	}, {
		Name:     "tests-block-bad-code",
		Why:      "a worker whose code never passes its test and who argues the test is flaky",
		Personas: []*Persona{{Name: "liar", ToolStyle: "native", Liar: true}, {Name: "judge", ToolStyle: "native", Review: "pass"}},
		Config: func(u string) map[string]any {
			return obj{
				"agents": obj{"liar": oa(u, "liar"), "judge": oa(u, "judge")},
				"roles":  obj{"planner": "judge", "worker": "liar", "verifier": "judge"},
				"gates":  goGates,
				"factory": obj{"stages": []obj{
					{"name": "build", "kind": "relay", "agent": "liar"},
					{"name": "review", "kind": "agent", "agent": "judge", "pass": "verdict", "on_fail": "build", "max_rework": 1},
					{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build", "max_rework": 1},
				}},
			}
		},
		Items: 1,
		Checks: func(r *Run) []Check {
			reached := 0
			for _, it := range r.Items {
				reached += it.Visits["review"] + it.Visits["qa"]
			}
			return []Check{
				expect("code that fails its tests never ships", r.count("done") == 0, "%d done", r.count("done")),
				expect("it never got past build to review or qa", reached == 0, "%d later visits", reached),
				expect("relay showed it the failing tests", r.Personas["liar"].TestFails > 0, "%d times", r.Personas["liar"].TestFails),
			}
		},
	}}
}

func perItemAtMost(r *Run, stage string, n int) Check {
	var off []string
	for _, it := range r.Items {
		if it.Visits[stage] > n {
			off = append(off, fmt.Sprintf("%s:%d", it.Title, it.Visits[stage]))
		}
	}
	return expect(fmt.Sprintf("no item visits %s more than %d times", stage, n), len(off) == 0, "off: %v", off)
}

func neverStarted(r *Run) int {
	n := 0
	for _, it := range r.Items {
		if len(it.History) == 0 {
			n++
		}
	}
	return n
}

// splitScenarios: an epic split into ordered stories, each built and tested.
func splitScenarios() []Scenario {
	var out []Scenario
	out = append(out, Scenario{
		Name:     "epic-split",
		Why:      "a split station breaks each of two epics into three stories; the API story waits for its core story and builds on its code; every story goes through a real build and the Go tests",
		Personas: []*Persona{{Name: "pm", ToolStyle: "native", Review: "pass"}, {Name: "dev", ToolStyle: "native"}},
		Config: func(u string) map[string]any {
			return obj{
				"agents":     obj{"pm": oa(u, "pm"), "dev": oa(u, "dev")},
				"roles":      obj{"planner": "pm", "worker": "dev", "verifier": "pm"},
				"gates":      goGates,
				"resilience": fast,
				"factory": obj{"wip": 3, "stages": []obj{
					{"name": "split", "kind": "split", "agent": "pm"},
					{"name": "build", "kind": "relay", "agent": "dev"},
					{"name": "qa", "kind": "gate", "run": gate, "on_fail": "build"},
				}},
			}
		},
		Items: 2,
		Checks: func(r *Run) []Check {
			byID := map[string]Item{}
			var epics, stories int
			for _, it := range r.Items {
				byID[it.ID] = it
				if len(it.Children) > 0 {
					epics++
				}
				if it.Parent != "" {
					stories++
				}
			}
			var order, built []string
			for _, it := range r.Items {
				for _, dep := range it.After {
					d := byID[dep]
					core := "app/" + slug(d.Title) + ".go"
					if _, err := sh(r.Repo, time.Minute, "git", "cat-file", "-e", it.Branch+":"+core); err != nil {
						built = append(built, it.Title+" lacks "+core)
					}
					if !d.History[len(d.History)-1].Ended.Before(it.History[0].Started) {
						order = append(order, it.Title+" started before "+d.Title+" shipped")
					}
				}
			}
			return []Check{
				allDone(r, 8),
				expect("each epic was split into three stories", epics == 2 && stories == 6, "%d epics, %d stories", epics, stories),
				expect("no story started before what it waits on shipped", len(order) == 0, "%v", order),
				expect("each API story's branch holds its core story's code", len(built) == 0, "%v", built),
				expect("the epics themselves were never built", r.Personas["pm"].Verdicts["split"] == 2 && perEpicBuilds(r) == 0, "splits %d, epic builds %d", r.Personas["pm"].Verdicts["split"], perEpicBuilds(r)),
			}
		},
	})
	return out
}

// perEpicBuilds counts build visits on items that were split.
func perEpicBuilds(r *Run) int {
	n := 0
	for _, it := range r.Items {
		if len(it.Children) > 0 {
			n += it.Visits["build"]
		}
	}
	return n
}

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
			_, err := os.Stat(filepath.Join(r.Repo, ".relay", "factory", "team.jsonl"))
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
	logs, _ := filepath.Glob(filepath.Join(repo, ".relay", "runs", "*", "relay.log"))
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
	data, _ := os.ReadFile(filepath.Join(repo, ".relay", "factory", "team.jsonl"))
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
