// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package pipeline runs relay: planner -> parallel workers -> verifier,
// looping on verifier findings until the change passes or rounds run out.
//
// Files by stage:
//
//	pipeline.go    Pipeline, Report, Run (the round loop and the pass decision)
//	planner.go     ask for a plan, validate it, retry once on bad output
//	plan.go        Task and Plan types, plan validation
//	waves.go       dependency layers that can run in parallel
//	workers.go     per-task worktree, attempt ladder, escalation, commit, merge
//	verifier.go    verdicts and turning findings into next-round tasks
//	routing.go     worker pool, rotation on retry, difficulty routes
//	resilience.go  retries with backoff, fallbacks, circuit breaker
//	tracing.go     OpenTelemetry spans for agent calls
//	prompts.go     the prompts each role receives
//	jsonreply.go   extracting JSON from free-form model replies
//	team.go        the run's team channel: names, the lead's plan, advisors
//	proof.go       the proof command after the gates (no proof, no merge)
//	state.go       the run's saved state, for resume
//	resume.go      continuing an interrupted run
//
// Relay reports a run as passed only when the gates pass, the verifier
// passes, every planned task landed, and the change is not empty.
package pipeline
