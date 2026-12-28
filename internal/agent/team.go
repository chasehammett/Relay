// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Team tools: how an agent working at the same time as others coordinates
// with them through the run's shared channel (package team).

package agent

import (
	"context"
	"fmt"
	"strings"
)

// Team is an agent's seat on the channel it shares with the other agents
// of a run. relay's harness offers the model team tools and delivers new
// messages after every turn; CLI agents get Env and use `relay team`.
type Team interface {
	Name() string
	Post(kind, to, text string, files []string) error
	// Unread is what teammates posted for this agent since it last looked.
	Unread() (string, error)
	// Ask waits for an advisor's answer, or posts the question to a teammate.
	Ask(ctx context.Context, to, question string) (string, error)
	// Touch claims a file before it is changed, or names the teammate who
	// already holds it.
	Touch(path string) string
	AdvisorNames() []string
	Env() []string
}

// teamTools are offered when a request has a Team. They change no code,
// so read-only calls (a planner, a verifier) get them too.
func teamTools() []toolSpec {
	str := map[string]any{"type": "string"}
	arr := map[string]any{"type": "array", "items": str}
	obj := func(props map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": props, "required": required}
	}
	return []toolSpec{
		{"team_post", "Post to the team channel the other agents working right now read: a status note, a heads-up about an " +
			"interface you are changing, a blocker, or a reply. kind is one of note, question, answer, blocker, release. " +
			"to is a teammate's name, or empty for everyone. files names the files it is about.",
			obj(map[string]any{"kind": str, "to": str, "text": str, "files": arr}, "text")},
		{"team_read", "Read what teammates posted for you since you last looked: notes, questions, answers and file claims.", obj(map[string]any{})},
		{"ask_teammate", "Ask someone a question. An advisor answers right away (and the question costs money, so ask only " +
			"when it saves real work); a teammate gets it on their next turn and replies on the channel.",
			obj(map[string]any{"to": str, "question": str}, "to", "question")},
	}
}

var teamToolNames = map[string]bool{"team_post": true, "team_read": true, "ask_teammate": true}

// runTeamTool runs one team tool call.
func runTeamTool(ctx context.Context, t Team, name string, in map[string]any) (string, error) {
	arg := func(k string) string { s, _ := in[k].(string); return strings.TrimSpace(s) }
	switch name {
	case "team_post":
		kind := arg("kind")
		if kind == "" {
			kind = "note"
		}
		if kind == "claim" || kind == "done" {
			return "", fmt.Errorf("%s is posted for you: files are claimed when you edit them and released when you finish", kind)
		}
		var files []string
		if fs, ok := in["files"].([]any); ok {
			for _, f := range fs {
				if s, ok := f.(string); ok {
					files = append(files, s)
				}
			}
		}
		if err := t.Post(kind, arg("to"), arg("text"), files); err != nil {
			return "", err
		}
		return "posted", nil
	case "team_read":
		msgs, err := t.Unread()
		if err != nil {
			return "", err
		}
		if msgs == "" {
			return "nothing new from the team", nil
		}
		return msgs, nil
	case "ask_teammate":
		return t.Ask(ctx, arg("to"), arg("question"))
	}
	return "", fmt.Errorf("unknown team tool %q", name)
}

// teamPrompt tells the model it is on a team and how to use it.
func teamPrompt(t Team) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n\nYou are %q on a team of agents working on this goal at the same time. Coordinate like a dev team: "+
		"files you edit are claimed for you, and if a teammate already holds a file you will be told who, so agree on the change "+
		"with team_post before touching it. Post a short note when you change something others depend on (a function signature, "+
		"a shared type, a config key), and a blocker if you need someone else's change first. New messages for you arrive after your tool calls.", t.Name())
	if a := t.AdvisorNames(); len(a) > 0 {
		fmt.Fprintf(&b, " You can ask an advisor for help when you are stuck: %s.", strings.Join(a, ", "))
	}
	return b.String()
}

// teamClaim claims the file a change is about to touch and returns a
// warning when a teammate holds it.
func teamClaim(t Team, name string, in map[string]any) string {
	if t == nil || (name != "write_file" && name != "edit_file") {
		return ""
	}
	path, _ := in["path"].(string)
	if path == "" {
		return ""
	}
	if holder := t.Touch(path); holder != "" {
		return fmt.Sprintf("\nnote: %s is also changing %s right now. Tell them what you changed with team_post so your work merges cleanly.", holder, path)
	}
	return ""
}

// teamUpdate is new messages for the agent, to deliver after a turn.
func teamUpdate(t Team) string {
	if t == nil {
		return ""
	}
	msgs, err := t.Unread()
	if err != nil || msgs == "" {
		return ""
	}
	return "\n\n[team channel, new since your last turn]\n" + msgs
}
