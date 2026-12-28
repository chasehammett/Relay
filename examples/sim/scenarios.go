// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strings"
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
