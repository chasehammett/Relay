// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

// Prompt budgets: a station's prompt sized to the model that reads it.
//
// The fixed caps (a 24 KB playbook, 12 KB per earlier document, a 60 KB diff,
// 8 KB of feedback) suit a frontier model's window. On a 32K-token local
// model they could add up to more than the whole window before the model read
// a file. A budget scales them to the agent's context_tokens, leaving half the
// window for the conversation, the tools and the answer.

import (
	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

// budget is the most characters each part of a station prompt may take.
type budget struct {
	playbook, docs, diff, feedback int
}

// fullBudget is for models whose window relay does not know (CLI agents,
// which manage their own) and for large windows.
var fullBudget = budget{playbook: maxSkill, docs: 48000, diff: 60000, feedback: 8000}

// charsPerToken is a conservative guess for code and Markdown.
const charsPerToken = 3

// budgetFor sizes a prompt to an agent's context window.
func budgetFor(spec config.AgentSpec, known bool) budget {
	window := spec.ContextTokens
	if window <= 0 && known && (spec.Harness == "" || spec.Harness == config.HarnessRelay) {
		switch spec.Type {
		case "openai":
			window = 32768
		case "anthropic":
			window = 200000
		case "bedrock":
			window = 128000
		}
	}
	if window <= 0 {
		return fullBudget
	}
	chars := window * charsPerToken / 2 // half the window for the prompt
	b := budget{playbook: chars / 5, docs: chars / 4, diff: chars * 2 / 5, feedback: chars / 10}
	return budget{playbook: min(b.playbook, fullBudget.playbook), docs: min(b.docs, fullBudget.docs),
		diff: min(b.diff, fullBudget.diff), feedback: min(b.feedback, fullBudget.feedback)}
}

// stationBudget is the budget for whichever agent works a visit.
func (f *Foreman) stationBudget(ag agent.Agent) budget {
	if ag == nil {
		return fullBudget
	}
	spec, ok := f.config().Agents[ag.Name()]
	return budgetFor(spec, ok)
}

// perDoc splits the documents' budget evenly, at most 12 KB each.
func (b budget) perDoc(n int) int {
	if n == 0 {
		return 0
	}
	return min(max(b.docs/n, 1500), 12000)
}
