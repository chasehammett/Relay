// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The harness: relay's own agent loop for models reached through an API
// (OpenAI-compatible servers, including vLLM and Ollama, and Bedrock).
//
// Each adapter only translates one model turn to and from its wire format
// (chatModel). Everything that makes a model a useful coding agent lives
// here, once, for every provider:
//
//	tools.go    list, read (ranged), write, edit, grep, find, run_command
//	repair.go   tool calls written as text, broken JSON, renamed tools and keys
//	context.go  keeping the conversation inside the model's context window
//	harness.go  the loop: turns, truncated replies, checks before finishing

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/clip"
)

// hMsg is one message of a provider-neutral conversation.
type hMsg struct {
	Role   string  // user, assistant, tool
	Text   string  // user and assistant text, or a tool's result
	Calls  []hCall // assistant tool calls
	CallID string  // tool: the call this answers
	Name   string  // tool: the tool's name
	IsErr  bool    // tool: the call failed
}

// hCall is one tool call. Args is the raw JSON the model sent.
type hCall struct {
	ID, Name, Args string
	renamed        bool // cleanCallNames changed Name; counts as a repair
}

// hTurn is what one model turn returned.
type hTurn struct {
	Text      string
	Calls     []hCall
	InTokens  int64 // the whole prompt, cached parts included
	OutTokens int64
	// CacheRead and CacheWrite are the parts of InTokens the provider read
	// from or wrote to its prompt cache.
	CacheRead, CacheWrite int64
	Truncated             bool // the reply hit the output token limit
}

// chatModel is one provider's turn: the conversation and tools in, the
// assistant's reply out. tools is nil for a plain completion (a summary).
type chatModel interface {
	turn(ctx context.Context, system string, msgs []hMsg, tools []toolSpec) (hTurn, error)
}

// HarnessStats says what the loop did; relay agent prints it and tests
// measure the harness with it.
type HarnessStats struct {
	Turns       int `json:"turns"`
	ToolCalls   int `json:"tool_calls"`
	ToolErrors  int `json:"tool_errors"`
	Repaired    int `json:"repaired"`    // tool calls recovered from text or broken JSON
	Truncated   int `json:"truncated"`   // replies cut off by the output limit
	Compactions int `json:"compactions"` // times the conversation was shrunk
	// Summaries and Drops count compactions that lost the conversation:
	// replaced by the model's notes, or (when the notes call failed) cut
	// to the newest exchanges. Rereads counts reads of a file already read
	// twice; WrapUps counts read-only calls asked for their answer after
	// losing their context too often.
	Summaries    int `json:"summaries,omitempty"`
	Drops        int `json:"drops,omitempty"`
	Rereads      int `json:"rereads,omitempty"`
	WrapUps      int `json:"wrap_ups,omitempty"`
	Edits        int `json:"edits"`  // successful write_file and edit_file calls
	Checks       int `json:"checks"` // check runs before finishing
	ChecksFailed int `json:"checks_failed"`
	Retries      int `json:"retries,omitempty"`  // turns retried in place after a transient error
	Required     int `json:"required,omitempty"` // follow-ups for an answer missing what the caller needs
	Unparsed     int `json:"unparsed,omitempty"` // replies that tried to call a tool but could not be read
	// NoEdits counts replies that said the work was done without a single
	// changed file, on a call that expected edits (see Request.ExpectEdits).
	NoEdits int `json:"no_edits,omitempty"`
	// EditFailures counts failed edit_file and write_file calls by reason
	// (see editFailure). It holds no paths or code, so it is safe to keep.
	EditFailures map[string]int `json:"edit_failures,omitempty"`
	// Repeats counts tool calls that repeated an earlier call exactly
	// (same tool, same arguments) after it had failed. The model is told
	// that repeating it will not help.
	Repeats int `json:"repeats,omitempty"`
	// Stuck counts calls ended early because their tool calls kept failing
	// (maxFailStreak in a row).
	Stuck int `json:"stuck,omitempty"`
	// OtherFailure is the first failed write or edit whose reason has no
	// name in EditFailures, so a new kind of failure can be read, not guessed.
	OtherFailure string `json:"other_failure,omitempty"`
	streak       int    // failed tool calls since the last one that worked

	failed    map[string]int  // failed calls by tool and arguments, this run
	contracts map[string]bool // CONTEXT.md files already shown this run
	reads     readLog         // read_file calls per file (rereads.go)
}

// HarnessEvent is one step of the loop, for live display (relay agent).
type HarnessEvent struct {
	Kind   string // turn, tool, repair, compact, check, truncated
	Tool   string
	Detail string
	Err    bool
}

// harness is the loop's configuration, shared by every API adapter.
type harness struct {
	name          string
	maxTurns      int
	contextTokens int // the model's context window; 0 means 32768
	maxChecks     int // check runs allowed before finishing; 0 means 2, negative none
	toolsCfg      toolConfig
	price         func(usage) float64
}

// Turn retries: a transient error on one turn (a 429, a 5xx, a dropped
// connection) is retried in place, so the conversation so far is kept
// instead of the whole task starting over. A server's Retry-After is
// honoured up to turnMaxWait. Only after these does the call fail and the
// resilience layer (whole-call retries, fallbacks, the breaker) take over.
var (
	turnRetries = 3
	turnBackoff = time.Second
	turnMaxWait = 30 * time.Second
)

// turnRetrying is one model turn with in-place retries of transient errors.
func (h harness) turnRetrying(ctx context.Context, m chatModel, system string, msgs []hMsg, tools []toolSpec, st *HarnessStats, emit func(HarnessEvent)) (hTurn, error) {
	wait := turnBackoff
	for attempt := 0; ; attempt++ {
		t, err := m.turn(ctx, system, msgs, tools)
		// On the first turn there is nothing to keep: fail fast and let the
		// resilience layer retry or fall back, so a dead endpoint costs no
		// extra waiting here.
		if err == nil || attempt >= turnRetries || len(msgs) < 2 || !Transport(err) || ctx.Err() != nil {
			return t, err
		}
		d := wait
		if ra := RetryAfter(err); ra > 0 {
			d = ra
		}
		d = min(d, turnMaxWait)
		st.Retries++
		emit(HarnessEvent{Kind: "retry", Detail: fmt.Sprintf("turn failed (%v); retrying in %s, attempt %d of %d", clip.Line(err.Error(), 120), d, attempt+1, turnRetries), Err: true})
		select {
		case <-ctx.Done():
			return t, err
		case <-time.After(d):
		}
		wait *= 2
	}
}

const harnessSystem = `You are a coding agent working inside a git checkout. Paths are relative to the checkout root.

How to work:
- Find code with grep and find_files, then read_file the parts you need (use offset and limit for long files).
- Change existing files with edit_file: old must match the file exactly, including indentation, and be unique. Use write_file only for new files or complete rewrites of small files.
- If run_command is available, run the tests or build after changing code.
- Make the smallest correct change. Do not stop to ask questions: decide and proceed.
- When the task is done, reply with a short summary of what you changed and call no tools.
If the task asks for a JSON answer, reply with only that JSON.`

// run is the agent loop.
func (h harness) run(ctx context.Context, m chatModel, req Request) (Result, error) {
	start := time.Now()
	var res Result
	st := &HarnessStats{}
	res.Harness = st
	finish := func(err error) (Result, error) {
		res.Duration = time.Since(start)
		res.CostUSD = h.price(res.usage())
		return res, err
	}
	emit := func(e HarnessEvent) {
		if req.Trace != nil {
			req.Trace(e)
		}
	}
	maxTurns := h.maxTurns
	if maxTurns <= 0 {
		maxTurns = 60
	}
	maxChecks := h.maxChecks
	if maxChecks == 0 {
		maxChecks = 2
	}
	cw := newContextWindow(h.contextTokens)
	system := systemFor(req.Dir)
	tools, prompt := h.toolsFor(req)
	msgs := []hMsg{{Role: "user", Text: prompt}}
	resultCap := cw.resultCap()

	partial := "" // a final answer cut off at the output limit, waiting for its continuation
	for turn := 0; turn < maxTurns; turn++ {
		var turnTools []toolSpec
		msgs, turnTools = h.shrink(ctx, m, req, msgs, cw, st, &res, tools, emit)
		t, err := h.turnRetrying(ctx, m, system, msgs, turnTools, st, emit)
		if err != nil {
			if !askAgainAfterRejection(err, st, turn+1 < maxTurns, emit) {
				return finish(fmt.Errorf("agent %s: %w", h.name, err))
			}
			msgs = append(msgs, hMsg{Role: "user", Text: unparsedCall})
			continue
		}
		st.Turns++
		res.add(t)
		cw.observe(t.InTokens, msgs)
		if req.Spend != nil {
			if err := req.Spend(h.price(res.usage())); err != nil {
				return finish(fmt.Errorf("agent %s: stopped after turn %d: %w", h.name, turn+1, err))
			}
		}
		emit(HarnessEvent{Kind: "turn", Detail: fmt.Sprintf("%d", turn+1)})
		if len(t.Calls) == 0 && !recoverCalls(&t, tools, st, emit) {
			// A broken call is not an answer: say so and let it try again.
			msgs = append(msgs, hMsg{Role: "assistant", Text: t.Text}, hMsg{Role: "user", Text: unparsedCall})
			continue
		}
		cleanCallNames(t.Calls)
		msgs = append(msgs, hMsg{Role: "assistant", Text: t.Text, Calls: t.Calls})
		if len(t.Calls) > 0 {
			partial = "" // text cut off before more tool calls was not the answer
			msgs = append(msgs, h.runCalls(ctx, req, t, tools, st, resultCap, emit)...)
			if st.streak >= maxFailStreak {
				st.Stuck++
				emit(HarnessEvent{Kind: "stuck", Detail: fmt.Sprintf("%d tool calls in a row failed", st.streak), Err: true})
				return finish(stuckError{agent: h.name, n: st.streak})
			}
			continue
		}
		if next, again := h.notDone(ctx, req, t, st, maxChecks, emit); again {
			msgs = append(msgs, hMsg{Role: "user", Text: next})
			partial = carry(partial, t)
			continue
		}
		res.Output = partial + t.Text
		return finish(nil)
	}
	return finish(fmt.Errorf("agent %s: %w (%d)", h.name, ErrTurnLimit, maxTurns))
}

// shrink compacts the conversation when it is over the window, and returns
// it with the tools for the next turn: none when a read-only call that
// keeps losing its context is asked for its answer (rereads.go).
func (h harness) shrink(ctx context.Context, m chatModel, req Request, msgs []hMsg, cw *contextWindow, st *HarnessStats, res *Result, tools []toolSpec, emit func(HarnessEvent)) ([]hMsg, []toolSpec) {
	if !cw.over(msgs) {
		return msgs, tools
	}
	lost := st.lostContext()
	msgs = h.compact(ctx, m, msgs, cw, st, res, emit)
	if !req.ReadOnly || st.lostContext() == lost || st.lostContext() < maxLostContext {
		return msgs, tools
	}
	return wrapUp(msgs, tools, st, emit)
}

// carry keeps an answer cut off at the output limit, so the reply that
// continues it is joined on; any other reply ends what was carried.
func carry(partial string, t hTurn) string {
	if t.Truncated {
		return partial + t.Text
	}
	return ""
}

// askAgainAfterRejection decides whether a provider's rejection of a
// model reply (malformed tool arguments it could not repair) gets one
// correction inside the turn limit, and counts that turn.
func askAgainAfterRejection(err error, st *HarnessStats, turnsLeft bool, emit func(HarnessEvent)) bool {
	if !errors.Is(err, ErrToolArguments) || st.Unparsed != 0 || !turnsLeft {
		return false
	}
	st.Turns++
	st.Unparsed++
	emit(HarnessEvent{Kind: "repair", Detail: "provider rejected tool arguments; asked again", Err: true})
	return true
}

// recoverCalls looks at a reply with no tool calls. Calls written as text
// become real calls. It returns false when the reply tried to call a tool
// but the call could not be read, so the model should be asked again.
func recoverCalls(t *hTurn, tools []toolSpec, st *HarnessStats, emit func(HarnessEvent)) bool {
	if calls, rest := callsFromText(t.Text, tools); len(calls) > 0 {
		t.Calls, t.Text = calls, rest
		st.Repaired += len(calls)
		emit(HarnessEvent{Kind: "repair", Detail: fmt.Sprintf("%d tool call(s) written as text", len(calls))})
		return true
	}
	if st.Unparsed < maxUnparsed && looksLikeCall(t.Text, tools) {
		st.Unparsed++
		emit(HarnessEvent{Kind: "repair", Detail: "a tool call could not be read; asked again", Err: true})
		return false
	}
	return true
}

// toolsFor is the tool list and opening prompt for a request: every tool,
// or only those that read when the call is read-only.
func (h harness) toolsFor(req Request) ([]toolSpec, string) {
	tools, prompt := toolSpecs(h.toolsCfg.allowShell), req.Prompt
	if req.ReadOnly {
		tools, prompt = readOnly(tools), prompt+"\n\nThis call is read-only: you can list, search and read the code, but not change it."
	}
	if req.Team != nil {
		tools, prompt = append(tools, teamTools()...), prompt+teamPrompt(req.Team)
	}
	return tools, prompt
}

// runCalls runs a turn's tool calls and returns their result messages.
func (h harness) runCalls(ctx context.Context, req Request, t hTurn, tools []toolSpec, st *HarnessStats, resultCap int, emit func(HarnessEvent)) []hMsg {
	var out []hMsg
	for _, c := range t.Calls {
		text, isErr, repaired := h.call(ctx, req, c, tools)
		n := canonicalTool(c.Name)
		if isErr {
			text = st.callFailed(c, n, text, t.Truncated)
		} else {
			st.callWorked(n)
			text += st.contractNote(req.Dir, n, c.Args)
			text += st.noteRead(n, c.Args)
		}
		st.ToolCalls++
		if repaired {
			st.Repaired++
		}
		detail := argSummary(c.Args)
		if isErr {
			detail += ": " + clip.Line(strings.TrimPrefix(text, "error: "), 200)
		}
		emit(HarnessEvent{Kind: "tool", Tool: n, Detail: detail, Err: isErr})
		out = append(out, hMsg{Role: "tool", CallID: c.ID, Name: c.Name, Text: capResult(text, resultCap), IsErr: isErr})
	}
	if t.Truncated {
		st.Truncated++
	}
	// Teammates' new messages ride on the last result, so the model sees
	// them before its next step without an extra turn.
	if news := teamUpdate(req.Team); news != "" && len(out) > 0 {
		out[len(out)-1].Text += news
		emit(HarnessEvent{Kind: "team", Detail: clip.Line(strings.TrimSpace(news), 120)})
	}
	return out
}

// notDone decides whether a reply with no tool calls really ends the work:
// a reply cut off by the token limit is continued, and a change that fails
// the checks goes back. It returns the message to send next.
func (h harness) notDone(ctx context.Context, req Request, t hTurn, st *HarnessStats, maxChecks int, emit func(HarnessEvent)) (string, bool) {
	if t.Truncated {
		st.Truncated++
		emit(HarnessEvent{Kind: "truncated"})
		if req.ReadOnly || !req.ExpectEdits {
			return truncatedAnswer, true
		}
		return "Your reply was cut off at the output token limit. Continue from where it stopped, in smaller steps: use edit_file for changes instead of rewriting whole files.", true
	}
	if next, again := h.check(ctx, req, st, maxChecks, emit); again {
		return next, true
	}
	if req.ExpectEdits && st.Edits == 0 && st.NoEdits == 0 {
		st.NoEdits++
		emit(HarnessEvent{Kind: "require", Detail: "said done without changing a file; asked again", Err: true})
		return noEdits, true
	}
	if req.Require != nil && st.Required < maxRequire {
		if next := req.Require(t.Text); next != "" {
			st.Required++
			emit(HarnessEvent{Kind: "require", Detail: clip.Line(next, 120), Err: true})
			return next, true
		}
	}
	return "", false
}

// callFailed counts a failed tool call and returns its result text with what
// the model should know: that the call was cut off at the output limit,
// that it repeats an earlier failure, or that its calls keep failing.
func (st *HarnessStats) callFailed(c hCall, tool, text string, truncated bool) string {
	if truncated && strings.Contains(text, "not valid JSON") {
		text += "\n\n" + truncatedCall
	}
	text = st.noteRepeat(c, text)
	if st.streak++; st.streak == maxFailStreak/2 {
		text += "\n\n" + failingStreak
	}
	st.ToolErrors++
	if tool == "write_file" || tool == "edit_file" {
		reason := editFailure(text)
		st.countEditFailure(reason)
		if reason == "other" && st.OtherFailure == "" {
			st.OtherFailure = clip.Line(tool+" "+argSummary(c.Args)+": "+text, 300)
		}
	}
	return text
}

// callWorked counts a tool call that worked, which ends a failure streak.
func (st *HarnessStats) callWorked(tool string) {
	st.streak = 0
	if tool == "write_file" || tool == "edit_file" {
		st.Edits++
	}
}

// maxFailStreak is how many tool calls in a row may fail before the call
// is ended: past it, a model is looping, and every further turn re-sends
// the whole conversation for nothing (one benchmark attempt spent most of
// its $0.17 on two dozen failing writes).
const maxFailStreak = 8

// truncatedAnswer continues a written answer (a station's deliverable)
// that hit the output limit.
const truncatedAnswer = "Your answer was cut off at the output token limit. Continue it exactly where it stopped, without repeating anything already written. Do not read more files; finish the answer, and keep the rest short."

const truncatedCall = "Your reply was cut off at the output token limit, so this call's arguments were incomplete. Do not send the whole file again: write it in parts (create it with the first part, then add the rest with edit_file), or split it into smaller files."

const failingStreak = "Your last several tool calls all failed. Stop and read the errors above: read the file as it is now, or take a different approach. If they keep failing, this call will be ended."

// maxUnparsed is how many unreadable tool calls a call answers with a
// correction before the reply is taken as it is.
const maxUnparsed = 2

const unparsedCall = "Your last reply tried to call a tool, but the call could not be read: the arguments must be valid JSON. Escape every double quote inside a string as \\\" and every line break as \\n, or use your tool-calling format. For a change to part of a file, use edit_file with old text copied exactly from read_file. Send the call again."

const noEdits = "You have not changed any file yet, and this task needs a code change. Find the code with grep or read_file, make the change with edit_file, then reply with a short summary. If you are sure no change is needed, reply again and say why."

// maxRequire is how many times a Require follow-up is sent in one call.
const maxRequire = 2

// call runs one tool call, repairing what it can. It returns the result
// text, whether it is an error, and whether the call needed repair.
func (h harness) call(ctx context.Context, req Request, c hCall, tools []toolSpec) (string, bool, bool) {
	dir := req.Dir
	name := canonicalTool(c.Name)
	if !knownTool(name, tools) {
		return fmt.Sprintf("error: there is no tool %q. The tools are: %s.", c.Name, toolNames(tools)), true, false
	}
	in, repaired, err := parseArgs(c.Args)
	if err != nil {
		return fmt.Sprintf("error: the arguments for %s are not valid JSON (%v). Call it again with one JSON object: %s",
			name, err, schemaHint(name, tools)), true, false
	}
	if !teamToolNames[name] { // aliases are for file tools; "text" means content there, not here
		in = canonicalArgs(name, in)
	}
	repaired = repaired || name != c.Name || c.renamed
	if why := preToolHook(ctx, h.toolsCfg, dir, name, in); why != "" {
		return "error: the pre_tool hook blocked this call: " + why, true, repaired
	}
	if teamToolNames[name] && req.Team != nil {
		out, err := runTeamTool(ctx, req.Team, name, in)
		if err != nil {
			return "error: " + err.Error(), true, repaired
		}
		return out, false, repaired
	}
	note := teamClaim(req.Team, name, in)
	out, err := execTool(ctx, dir, name, in, h.toolsCfg)
	if err != nil {
		return "error: " + err.Error() + note, true, repaired
	}
	return out + note, false, repaired
}

// check runs the request's checks when the model says it is done and it
// changed files. A failure goes back to the model, up to maxChecks times.
func (h harness) check(ctx context.Context, req Request, st *HarnessStats, maxChecks int, emit func(HarnessEvent)) (string, bool) {
	if req.Check == nil || st.Edits == 0 || maxChecks < 0 || st.Checks >= maxChecks {
		return "", false
	}
	st.Checks++
	out, ok := req.Check(ctx)
	emit(HarnessEvent{Kind: "check", Detail: clip.Line(out, 120), Err: !ok})
	if ok {
		return "", false
	}
	st.ChecksFailed++
	return "Before you finish: the project's checks failed on your change.\n\n" + Tail(out, 6000) +
		"\n\nFix the cause, then reply again with your summary when the work is done.", true
}

// argSummary is a short, safe description of a call for live display.
func argSummary(args string) string {
	in, _, err := parseArgs(args)
	if err != nil {
		return ""
	}
	for _, k := range []string{"path", "file_path", "pattern", "command", "cmd", "query"} {
		if v, ok := in[k].(string); ok && v != "" {
			if len(v) > 100 {
				v = v[:100] + "..."
			}
			return v
		}
	}
	return ""
}
