// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package factory runs work items through a blueprint of stations: the
// software factory on top of relay's pipeline.
//
// Files by job:
//
//	item.go          work items, their statuses and history
//	store.go         items on disk under .git/relay/factory, plus the event log
//	foreman.go       the line itself: configuration, starting and stopping, running until idle
//	dispatch.go      each pass of the scheduler: which queued items may move, and starting them
//	orchestrator.go  the Orchestrator: a brief reviewed as a plan without a model, then sent to the line
//	stages.go        what each station kind does (agent, relay, gate, human, publish)
//	relay.go         a build station: one relay run on the item
//	split.go         a split station: an epic into ordered stories
//	routing.go       a finished visit: record it, pass the item on, send it back or retry
//	decisions.go     approving, rejecting, cancelling and retrying items
//	schedules.go     recurring items and approvals that decide when nobody answers
//	publish.go       a publish station: pushing a branch and opening a pull or merge request
//	team.go          the floor's team channel: seats, names, advisors
//	proof.go         proof stations and the evidence an item keeps
//	test_proof.go    the required offline test proof: a receipt that a trusted test fails on base and
//	                 passes on the fix, checked again before approvals and publishing
//	lessons.go       what sent work back, for the stations that read it next
//	garden.go        the gardener: repeated mistakes into work that makes them checks
//	daily_budget.go  the line's spending cap per day
//	prompt_budget.go station prompts sized to the model's context window
//	playbook.go      station instructions, from a skills repo or built in
//	vault.go         the line as an Obsidian vault of notes
//	stats.go         pass rate, time and cost per station and per agent
//	default.go       the default blueprint
//	proc_*.go        stopping a station's process tree, per platform
package factory
