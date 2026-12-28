// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

var taskIDRE = regexp.MustCompile(`TASK (\S+):`)

// teamWorker is two developers who both need one shared file, working at
// the same time. "core" owns app/registry.go: it writes it first (relay
// claims the file for it), then waits on the team channel. "api" writes its
// own file, sees core's claim on the registry, and asks core over the
// channel to add its entry (after asking an advisor which key to use)
// instead of editing the file too. Core adds it. Nobody's merge conflicts.
// With the channel off, each just edits the registry, as a lone developer
// would, and the merge conflicts.
func (p *Persona) teamWorker(c convo) turn {
	d := devState{c: c, onTeam: strings.Contains(c.first, "TEAM: you are"), joined: strings.Join(c.calls, "\n")}
	for _, x := range c.calls {
		if strings.HasPrefix(x, "team_read") {
			d.polls++
		}
	}
	if !d.onTeam {
		d.polls = 1 << 20 // no channel to wait on
	}
	if m := taskIDRE.FindStringSubmatch(c.first); m != nil && m[1] == "api" {
		return p.apiDev(d)
	}
	return p.coreDev(d)
}

// devState is what a team developer has done so far in its conversation.
type devState struct {
	c      convo
	onTeam bool
	joined string // every call it made, one per line
	polls  int
}

func (d devState) did(prefix string) bool {
	for _, x := range d.c.calls {
		if strings.HasPrefix(x, prefix) {
			return true
		}
	}
	return false
}

func (p *Persona) waitOnTeam() turn {
	time.Sleep(40 * time.Millisecond)
	return p.styled("team_read", map[string]any{})
}

func (p *Persona) writeRegistry(keys ...string) turn {
	quoted := make([]string, len(keys))
	for i, k := range keys {
		quoted[i] = fmt.Sprintf("%q", k)
	}
	return p.styled("write_file", map[string]any{"path": "app/registry.go",
		"content": "package app\n\n// Registry lists the app's parts, in order.\nvar Registry = []string{" + strings.Join(quoted, ", ") + "}\n"})
}

func (p *Persona) coreDev(d devState) turn {
	asked := strings.Contains(d.c.seen, "please add api")
	switch {
	case !d.did("write_file"):
		return p.writeRegistry("core")
	case !d.onTeam:
		return turn{text: "Wrote app/registry.go."}
	case asked && !strings.Contains(d.joined, `\"api\"`):
		return p.writeRegistry("core", "api")
	case asked && !d.did("team_post"):
		return p.styled("team_post", map[string]any{"to": "", "text": "core: added api to app/registry.go, after core"})
	case asked && !strings.Contains(d.joined, "registry_test.go"):
		p.mu.Lock()
		p.Stats.TestFiles++
		p.mu.Unlock()
		return p.styled("write_file", map[string]any{"path": "app/registry_test.go", "content": "package app\n\nimport \"testing\"\n\nfunc TestRegistry(t *testing.T) {\n\tif len(Registry) != 2 || Registry[0] != \"core\" || Registry[1] != \"api\" {\n\t\tt.Fatalf(\"Registry = %v\", Registry)\n\t}\n}\n"})
	case !asked && d.polls < 60:
		return p.waitOnTeam()
	}
	return turn{text: "Wrote app/registry.go with core and api; told the team."}
}

func (p *Persona) apiDev(d devState) turn {
	claimed := strings.Contains(d.c.seen, "[claim] (app/registry.go)") || strings.Contains(d.c.first, "app/registry.go: held by")
	switch {
	case !d.did("write_file"):
		return p.styled("write_file", map[string]any{"path": "app/api.go", "content": "package app\n\n// API names the api part.\nfunc API() string { return \"api\" }\n"})
	case claimed && !d.did("ask_teammate"):
		return p.styled("ask_teammate", map[string]any{"to": "senior", "question": "core owns app/registry.go; which key should the api use there?"})
	case claimed && !d.did("team_post"):
		return p.styled("team_post", map[string]any{"to": "", "kind": "question", "text": "core: please add api to app/registry.go (key \"api\", after core); I will not edit it", "files": []any{"app/registry.go"}})
	case !claimed && d.polls < 60:
		return p.waitOnTeam()
	case !claimed && !strings.Contains(d.joined, "app/registry.go"):
		return p.writeRegistry("api") // nobody holds it: a lone developer just edits it
	}
	return turn{text: "Wrote app/api.go; core is adding the registry entry."}
}
