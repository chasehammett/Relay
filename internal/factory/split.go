// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

// The split station: an epic becomes a set of smaller items, each small
// enough for one relay build, with an order between them. This is BMAD's
// story sharding and Gas Town's convoys, on relay's line: the stories are
// ordinary items, so every later station, the cascade, panels, lessons and
// the andon apply to each one.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/clip"
	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/pipeline"
	"github.com/chasehammett/relay/internal/workspace"
)

// split is the result of a split station that made new items.
const split = "split"

// story is one item a split station asks for.
type story struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	After       []string `json:"after,omitempty"`
}

type splitAnswer struct {
	Items []story `json:"items"`
}

// splitPlaybook is the split station's built-in method. The answer format
// (splitFormat) is added to every split prompt, whatever the playbook.
const splitPlaybook = `# Split

Decide whether this work item is small enough for one build: one focused change a reviewer can read in one sitting, that leaves the tests passing. If it is, do not split it.

If it is not, break it into stories:
- Each story is a vertical slice that leaves the build green and can be checked on its own. Avoid "write the models" then "write the handlers": each story should deliver something a test can see.
- Give each story what a builder needs without the others: the goal, the acceptance criteria, and the files it touches.
- When two stories change the same code, chain them with "after" so the second builds on the first.
- Fewer, larger stories beat many tiny ones.`

// splitFormat is how a split station answers.
const splitFormat = "End your answer with the stories as JSON, exactly this shape:\n\n```json\n" +
	`{"items": [
  {"id": "a", "title": "Short imperative title", "description": "Goal, acceptance criteria, files.", "after": []},
  {"id": "b", "title": "...", "description": "...", "after": ["a"]}
]}` + "\n```\n\n\"after\" lists the ids of stories that must ship before this one starts. Answer {\"items\": []} to build the item as it is.\n"

func init() { builtinPlaybooks["split"] = splitPlaybook }

// runSplitStage asks the agent for stories. Two or more make new items; none
// or one passes the item on as it is.
func (f *Foreman) runSplitStage(ctx context.Context, it *Item, st config.Stage, visit int, ag agent.Agent) outcome {
	if st.Playbook == "" {
		st.Playbook = "split"
	}
	limit := st.SplitLimit()
	o := f.agentCallWith(ctx, it, st, visit, ag, "", func(answer string) string {
		if _, err := parseStories(answer, limit); err != nil {
			return "Your answer must end with the stories as JSON: {\"items\": [{\"id\", \"title\", \"description\", \"after\"}]}, or {\"items\": []} to build the item whole. The problem: " + err.Error()
		}
		return ""
	})
	if o.result == "error" {
		return o
	}
	stories, err := parseStories(o.answer, limit)
	switch {
	case err != nil:
		o.result, o.summary = "error", "the split station gave no usable stories: "+err.Error()
	case len(stories) < 2:
		o.result, o.summary = "pass", "small enough to build as one item"
	default:
		o.result, o.stories = split, stories
		titles := make([]string, len(stories))
		for i, s := range stories {
			titles[i] = s.Title
		}
		o.summary = fmt.Sprintf("split into %d items: %s", len(stories), strings.Join(titles, "; "))
	}
	return o
}

// parseStories reads and checks a split answer, and returns the stories in
// an order where each comes after everything it waits on.
func parseStories(answer string, limit int) ([]story, error) {
	var a splitAnswer
	if err := pipeline.DecodeJSON(answer, &a); err != nil {
		return nil, err
	}
	if a.Items == nil && !strings.Contains(answer, `"items"`) {
		return nil, errors.New(`no "items" list in the answer`)
	}
	if len(a.Items) > limit {
		return nil, fmt.Errorf("%d stories is more than this station's limit of %d; merge some", len(a.Items), limit)
	}
	byID := map[string]story{}
	for _, s := range a.Items {
		switch {
		case strings.TrimSpace(s.ID) == "":
			return nil, errors.New("every story needs an id")
		case byID[s.ID].ID != "":
			return nil, fmt.Errorf("two stories have the id %q", s.ID)
		case strings.TrimSpace(s.Title) == "":
			return nil, fmt.Errorf("story %s has no title", s.ID)
		}
		byID[s.ID] = s
	}
	for _, s := range a.Items {
		for _, d := range s.After {
			if _, ok := byID[d]; !ok || d == s.ID {
				return nil, fmt.Errorf("story %s comes after %q, which is not another story", s.ID, d)
			}
		}
	}
	return order(a.Items)
}

// order sorts stories so each follows everything in its after list, keeping
// the agent's order where it can, and rejects a cycle.
func order(list []story) ([]story, error) {
	done := map[string]bool{}
	var out []story
	for len(out) < len(list) {
		progress := false
		for _, s := range list {
			if done[s.ID] || !allDone(s.After, done) {
				continue
			}
			done[s.ID], progress = true, true
			out = append(out, s)
		}
		if !progress {
			return nil, errors.New("the stories wait on each other in a circle")
		}
	}
	return out, nil
}

func allDone(ids []string, done map[string]bool) bool {
	for _, id := range ids {
		if !done[id] {
			return false
		}
	}
	return true
}

// makeChildren queues a split item's stories at the station after the
// split. Each starts from the parent's code and carries the parent's goal
// and documents, because it skips the stations the parent already passed.
func (f *Foreman) makeChildren(parent *Item, st config.Stage, stories []story) ([]string, error) {
	bp := f.config().Factory
	i := bp.Index(st.Name)
	if i < 0 || i+1 >= len(bp.Stages) {
		return nil, errors.New("the split station has no station after it")
	}
	next := bp.Stages[i+1].Name
	base := parent.Base
	if c, err := workspace.Resolve(context.Background(), f.Repo, codeRef(parent)); err == nil {
		base = c
	}
	whole := parentContext(parent, f.docs(parent))
	ids := map[string]string{}
	var made []string
	for n, s := range stories {
		desc := strings.TrimSpace(s.Description) + fmt.Sprintf("\n\n---\n\nThis is part %d of %d of %q (%s).%s", n+1, len(stories), parent.Title, parent.ID, whole)
		child, err := f.Store.Add(s.Title, desc, next)
		if err != nil {
			return made, err
		}
		var after []string
		for _, d := range s.After {
			after = append(after, ids[d])
		}
		child, err = f.Store.Update(child.ID, func(x *Item) error {
			x.Base, x.Parent, x.After = base, parent.ID, after
			return nil
		})
		if err != nil {
			return made, err
		}
		ids[s.ID] = child.ID
		made = append(made, child.ID)
		f.vaultItem(child)
	}
	return made, nil
}

// parentContext is the parent's goal and accepted documents, shortened, for
// a story's description.
func parentContext(parent *Item, docs []doc) string {
	var b strings.Builder
	if parent.Description != "" {
		fmt.Fprintf(&b, "\n\nThe whole item:\n\n%s", clip.Marked(parent.Description, 4000))
	}
	for _, d := range docs {
		fmt.Fprintf(&b, "\n\n## From the %s station, for the whole item\n\n%s", d.stage, clip.Marked(d.text, 4000))
	}
	return b.String()
}

// blocked reports why a queued item cannot start yet because of what it
// waits on: wait is true while a dependency is still on the line, and dead
// names a dependency that failed or was canceled, so this item never can.
func blocked(it *Item, byID map[string]*Item) (wait bool, dead string) {
	for _, id := range it.After {
		dep, ok := byID[id]
		switch {
		case !ok:
			continue // deleted by hand: nothing left to wait for
		case dep.Status == Failed || dep.Status == Canceled:
			return false, dep.ID
		case dep.Status != Done:
			wait = true
		}
	}
	return wait, ""
}

// release moves a story's starting point to the code of what it waited on,
// once, before its first station: the latest finished dependency's branch.
func (f *Foreman) release(it *Item, byID map[string]*Item) {
	if len(it.After) == 0 || len(it.Visits) > 0 || it.Branch != "" {
		return
	}
	var from *Item
	for _, id := range it.After {
		if dep, ok := byID[id]; ok && dep.Branch != "" && (from == nil || dep.Updated.After(from.Updated)) {
			from = dep
		}
	}
	if from == nil {
		return
	}
	c, err := workspace.Resolve(context.Background(), f.Repo, from.Branch)
	if err != nil || c == it.Base {
		return
	}
	if _, err := f.Store.Update(it.ID, func(x *Item) error { x.Base = c; return nil }); err == nil {
		f.Store.Log(it.ID, Activity{Stage: it.Stage, Source: "foreman", Text: "starting from " + from.ID + "'s build"})
	}
}

// failBlocked ends an item whose dependency will never ship. It is not the
// item's own failure, so it does not count toward the andon.
func (f *Foreman) failBlocked(id, dep string) {
	it, err := f.Store.Update(id, func(x *Item) error {
		if x.Status != Queued {
			return errSkip
		}
		x.Status, x.Reason = Failed, fmt.Sprintf("it waits on %s, which did not ship", dep)
		return nil
	})
	if err == nil {
		f.vaultItem(it)
	}
}

// splitOff makes a split visit's new items before the visit is recorded, so
// the parent never ends as split without its children. If they cannot all
// be made, the visit becomes a station error and is retried.
func (f *Foreman) splitOff(id string, st config.Stage, o *outcome) []string {
	if o.result != split {
		return nil
	}
	parent, err := f.Store.Get(id)
	if err == nil {
		var ids []string
		if ids, err = f.makeChildren(parent, st, o.stories); err == nil {
			return ids
		}
		f.dropChildren(ids, "the split could not finish")
	}
	o.result, o.summary = "error", "could not queue the stories: "+err.Error()
	return nil
}

// dropChildren cancels items a split made when the split itself did not
// stand.
func (f *Foreman) dropChildren(ids []string, why string) {
	for _, id := range ids {
		if it, err := f.Store.Update(id, func(x *Item) error {
			x.Status, x.Reason = Canceled, why
			return nil
		}); err == nil {
			f.vaultItem(it)
		}
	}
}
