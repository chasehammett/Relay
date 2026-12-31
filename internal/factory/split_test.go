// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/config"
)

func splitLine() config.Factory {
	return config.Factory{Stages: []config.Stage{
		{Name: "split", Kind: config.StageSplit, Agent: "planner"},
		{Name: "build", Kind: config.StageRelay},
	}}
}

const threeStories = "This is three slices.\n```json\n" + `{"items": [
  {"id": "api", "title": "Add the export endpoint", "description": "GET /export returns CSV.", "after": []},
  {"id": "ui", "title": "Add the export button", "description": "A button that calls /export.", "after": ["api"]},
  {"id": "docs", "title": "Document exports", "description": "A README section.", "after": []}
]}` + "\n```"

// An epic is split into stories. Each is an ordinary item at the next
// station; one that waits on another starts only after it ships, and starts
// from its code. The epic itself ends at the split.
func TestSplitMakesItemsThatShipInOrder(t *testing.T) {
	r := newRig(t, splitLine(), map[string]*scripted{"planner": answers(threeStories)})
	epic, err := r.f.Add("CSV export", "Let users export their data as CSV.")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(epic.ID)
	if got.Status != Done || len(got.Children) != 3 || got.History[len(got.History)-1].Result != split {
		t.Fatalf("epic: %s, children %v, history %+v", got.Status, got.Children, got.History)
	}
	if len(r.relay.jobs) != 3 {
		t.Fatalf("the epic itself must not be built; builds: %d", len(r.relay.jobs))
	}
	if st := Compute(r.f.Store.List(), []string{"split", "build"}); st.Stages[0].Passed != 1 || st.Stages[0].PassRate != 1 {
		t.Errorf("a split is a successful visit: %+v", st.Stages[0])
	}
	kids := map[string]*Item{}
	for _, id := range got.Children {
		c, _ := r.f.Store.Get(id)
		kids[c.Title] = c
		if c.Parent != epic.ID || c.Status != Done {
			t.Errorf("%s: parent %q status %s (%s)", c.Title, c.Parent, c.Status, c.Reason)
		}
		if c.History[0].Stage != "build" {
			t.Errorf("%s started at %s, want the station after the split", c.Title, c.History[0].Stage)
		}
	}
	api, ui := kids["Add the export endpoint"], kids["Add the export button"]
	if len(ui.After) != 1 || ui.After[0] != api.ID {
		t.Fatalf("ui waits on %v, want [%s]", ui.After, api.ID)
	}
	if !strings.Contains(ui.Description, `part 2 of 3 of "CSV export"`) || !strings.Contains(ui.Description, "export their data as CSV") {
		t.Errorf("a story should carry the whole item's goal:\n%s", ui.Description)
	}
	// The button's build came after the endpoint's, and started from it.
	var apiJob, uiJob = -1, -1
	for i, j := range r.relay.jobs {
		switch j.Item.ID {
		case api.ID:
			apiJob = i
		case ui.ID:
			uiJob = i
		}
	}
	if apiJob < 0 || uiJob < apiJob {
		t.Fatalf("build order: api %d, ui %d", apiJob, uiJob)
	}
	// The vault links the epic and its stories both ways, and every link
	// resolves, so Obsidian's graph shows the split.
	r.f.refreshVault()
	note, _ := os.ReadFile(filepath.Join(r.f.VaultDir(), "items", epic.ID, epic.ID+".md"))
	story, _ := os.ReadFile(filepath.Join(r.f.VaultDir(), "items", ui.ID, ui.ID+".md"))
	if !strings.Contains(string(note), "Split into [[items/") || !strings.Contains(string(story), "Part of [[items/"+epic.ID) || !strings.Contains(string(story), "Starts after [[items/"+api.ID) {
		t.Errorf("vault notes:\n%s\n---\n%s", note, story)
	}
	checkVaultLinks(t, r.f.VaultDir())
	apiFile := r.relay.jobs[apiJob].RunID + ".txt"
	if out := run(t, r.repo, "git", "show", r.relay.jobs[uiJob].From+":"+apiFile); !strings.Contains(out, "export endpoint") {
		t.Errorf("the button's build did not start from the endpoint's code: %q", out)
	}
}

// An item small enough for one build passes the split station whole.
func TestSplitPassesASmallItemOn(t *testing.T) {
	r := newRig(t, splitLine(), map[string]*scripted{"planner": answers("One change.\n{\"items\": []}")})
	it, _ := r.f.Add("Fix a typo", "In the README.")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(it.ID)
	if got.Status != Done || len(got.Children) != 0 || len(r.relay.jobs) != 1 || r.relay.jobs[0].Item.ID != it.ID {
		t.Fatalf("status %s, children %v, builds %d", got.Status, got.Children, len(r.relay.jobs))
	}
}

// A story whose dependency fails can never start. It fails with the reason,
// and that does not count toward the andon: one broken story should not
// stop the line twice.
func TestStoryFailsWhenWhatItWaitsOnFails(t *testing.T) {
	bp := splitLine()
	bp.StopAfterFailures = 2
	r := newRig(t, bp, map[string]*scripted{"planner": answers(threeStories)})
	inner := r.relay.run
	r.f.Relay = func(ctx context.Context, job RelayJob) (RelayResult, error) {
		res, err := inner(ctx, job)
		if strings.Contains(job.Goal, "GET /export") {
			res.Passed = false
		}
		return res, err
	}
	epic, _ := r.f.Add("CSV export", "")
	if err := r.idle(t); err != nil {
		t.Fatalf("the line stopped: %v", err)
	}
	got, _ := r.f.Store.Get(epic.ID)
	status := map[string]string{}
	for _, id := range got.Children {
		c, _ := r.f.Store.Get(id)
		status[c.Title] = c.Status + ": " + c.Reason
	}
	if !strings.HasPrefix(status["Add the export endpoint"], Failed) ||
		!strings.Contains(status["Add the export button"], "which did not ship") ||
		!strings.HasPrefix(status["Document exports"], Done) {
		t.Fatalf("statuses: %v", status)
	}
	if stopped, why := r.f.Line(); stopped {
		t.Errorf("a blocked story counted toward the andon: %s", why)
	}
}

// An unusable answer gets one follow-up in the same visit (a CLI planner
// cannot be asked inside its call); the next answer splits.
func TestSplitRetriesAnUnusableAnswer(t *testing.T) {
	planner := answers("I think three stories.", threeStories)
	r := newRig(t, splitLine(), map[string]*scripted{"planner": planner})
	epic, _ := r.f.Add("CSV export", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(epic.ID)
	if len(got.History) != 1 || got.History[0].Result != split || len(got.Children) != 3 || len(planner.prompts) != 2 {
		t.Fatalf("history %+v children %v calls %d", got.History, got.Children, len(planner.prompts))
	}
	if !strings.Contains(planner.last(), "I think three stories.") {
		t.Error("the follow-up carries the unusable answer")
	}
}

// Two unusable answers in a row are a station error, retried on the next visit.
func TestSplitErrorsAfterTwoUnusableAnswers(t *testing.T) {
	r := newRig(t, splitLine(), map[string]*scripted{"planner": answers("I think three stories.", "Still thinking.", threeStories)})
	epic, _ := r.f.Add("CSV export", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ := r.f.Store.Get(epic.ID)
	if len(got.History) != 2 || got.History[0].Result != "error" || got.History[1].Result != split {
		t.Fatalf("history %+v", got.History)
	}
}

// The split prompt always carries the answer format, even with a custom
// playbook, and the harness asks again for an answer that lacks it.
func TestSplitPromptAndFollowUp(t *testing.T) {
	var follow func(string) string
	var prompt string
	p := &scripted{answer: func(_ int, req agent.Request) (string, error) {
		follow, prompt = req.Require, req.Prompt
		return threeStories, nil
	}}
	bp := splitLine()
	bp.Stages[0].Playbook = "custom/splitting.md"
	r := newRig(t, bp, map[string]*scripted{"planner": p})
	os.MkdirAll(filepath.Join(r.repo, "custom"), 0o755)
	os.WriteFile(filepath.Join(r.repo, "custom", "splitting.md"), []byte("Split by screen."), 0o644)
	r.f.Add("CSV export", "")
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Split by screen.") || !strings.Contains(prompt, `{"items": [`) {
		t.Errorf("prompt lacks the playbook or the format:\n%s", prompt)
	}
	if follow == nil || follow("three stories, trust me") == "" || follow(threeStories) != "" {
		t.Error("the follow-up should ask again only when the stories are missing")
	}
}

func TestParseStoriesRejectsBadShapes(t *testing.T) {
	cases := map[string]string{
		`{"items":[{"id":"a","title":"A","after":["b"]},{"id":"b","title":"B","after":["a"]}]}`: "circle",
		`{"items":[{"id":"a","title":"A","after":["zz"]}]}`:                                     "not another story",
		`{"items":[{"id":"a","title":"A","after":["a"]}]}`:                                      "not another story",
		`{"items":[{"id":"a","title":"A"},{"id":"a","title":"B"}]}`:                             "two stories",
		`{"items":[{"id":"a","title":""}]}`:                                                     "no title",
		`{"items":[{"id":"","title":"A"}]}`:                                                     "needs an id",
		`{"items":[{"id":"a","title":"A"},{"id":"b","title":"B"},{"id":"c","title":"C"}]}`:      "limit of 2",
		`no json here`: "no JSON",
	}
	for in, want := range cases {
		if _, err := parseStories(in, 2); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", in, want, err)
		}
	}
	got, err := parseStories(`{"items":[{"id":"b","title":"B","after":["a"]},{"id":"a","title":"A"}]}`, 8)
	if err != nil || got[0].ID != "a" || got[1].ID != "b" {
		t.Errorf("order: %+v %v", got, err)
	}
}

func timedLine(decision string) config.Factory {
	return config.Factory{Stages: []config.Stage{
		{Name: "approve-plan", Kind: config.StageHuman, TimeoutMinutes: 60, OnTimeout: decision},
		{Name: "build", Kind: config.StageRelay},
	}}
}

// A human stage with on_timeout decides for a person who has not answered,
// and records that it did.
func TestHumanStageDecidesAfterItsTimeout(t *testing.T) {
	r := newRig(t, timedLine(config.OnTimeoutApprove), map[string]*scripted{})
	it, _ := r.f.Add("Add a flag", "")
	r.f.tick(context.Background())
	got, _ := r.f.Store.Get(it.ID)
	if got.Status != Waiting {
		t.Fatalf("status %s", got.Status)
	}
	r.f.expireHumans(time.Now().Add(59 * time.Minute))
	if got, _ = r.f.Store.Get(it.ID); got.Status != Waiting {
		t.Fatalf("decided before the timeout: %s", got.Status)
	}
	r.f.expireHumans(time.Now().Add(61 * time.Minute))
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	got, _ = r.f.Store.Get(it.ID)
	if got.Status != Done || got.History[0].Result != "approved" || !strings.Contains(got.History[0].Summary, "approves by default") {
		t.Fatalf("status %s, first visit %+v", got.Status, got.History[0])
	}

	r2 := newRig(t, timedLine(config.OnTimeoutReject), map[string]*scripted{})
	it2, _ := r2.f.Add("Add a flag", "")
	r2.f.tick(context.Background())
	r2.f.expireHumans(time.Now().Add(2 * time.Hour))
	got, _ = r2.f.Store.Get(it2.ID)
	if got.Status != Failed || !strings.Contains(got.Reason, "rejects by default") {
		t.Fatalf("status %s reason %q", got.Status, got.Reason)
	}
}

// A human stage without on_timeout waits for a person however long it takes.
func TestHumanStageWithoutTimeoutWaits(t *testing.T) {
	bp := timedLine("")
	bp.Stages[0].TimeoutMinutes = 0
	r := newRig(t, bp, map[string]*scripted{})
	it, _ := r.f.Add("Add a flag", "")
	r.f.tick(context.Background())
	r.f.expireHumans(time.Now().Add(1000 * time.Hour))
	if got, _ := r.f.Store.Get(it.ID); got.Status != Waiting {
		t.Fatalf("status %s", got.Status)
	}
}

func scheduledLine() config.Factory {
	return config.Factory{
		Schedules: []config.Schedule{{Name: "deps", Title: "Update dependencies", Description: "Bump what is safe.", EveryHours: 24}},
		Stages:    []config.Stage{{Name: "build", Kind: config.StageRelay}},
	}
}

// A schedule starts its clock when first seen, adds an item when due, skips
// a turn while its last item is still on the line, and keeps its timetable
// across a restart.
func TestScheduleAddsItemsOnItsTimetable(t *testing.T) {
	r := newRig(t, scheduledLine(), map[string]*scripted{})
	t0 := time.Now()
	r.f.runSchedules(t0)
	r.f.runSchedules(t0.Add(23 * time.Hour))
	if n := len(r.f.Store.List()); n != 0 {
		t.Fatalf("%d items before the first turn", n)
	}
	r.f.runSchedules(t0.Add(25 * time.Hour))
	items := r.f.Store.List()
	if len(items) != 1 || items[0].Schedule != "deps" || items[0].Title != "Update dependencies" {
		t.Fatalf("items: %+v", items)
	}
	r.f.runSchedules(t0.Add(50 * time.Hour))
	if n := len(r.f.Store.List()); n != 1 {
		t.Fatalf("a schedule piled up a second item while the first was open: %d", n)
	}
	if err := r.idle(t); err != nil {
		t.Fatal(err)
	}
	// Restart: the timetable comes back from disk.
	dir := r.f.Store.Dir
	r.f.Store.Close()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	r.f.Store = store
	if last := store.ScheduleRuns()["deps"]; !last.Equal(t0.Add(50*time.Hour)) && last.Sub(t0.Add(50*time.Hour)).Abs() > time.Second {
		t.Fatalf("timetable after restart: %v", last)
	}
	r.f.runSchedules(t0.Add(73 * time.Hour))
	if n := len(store.List()); n != 1 {
		t.Fatalf("fired before its turn after the restart: %d", n)
	}
	r.f.runSchedules(t0.Add(75 * time.Hour))
	if n := len(store.List()); n != 2 {
		t.Fatalf("items after the next turn: %d", n)
	}
}

func TestNextDue(t *testing.T) {
	loc := time.Local
	at := config.Schedule{At: "03:00"}
	cases := []struct{ last, want time.Time }{
		{time.Date(2026, 12, 27, 2, 0, 0, 0, loc), time.Date(2026, 12, 27, 3, 0, 0, 0, loc)},
		{time.Date(2026, 12, 27, 3, 0, 0, 0, loc), time.Date(2026, 12, 28, 3, 0, 0, 0, loc)},
		{time.Date(2026, 12, 27, 10, 0, 0, 0, loc), time.Date(2026, 12, 28, 3, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		if got := NextDue(at, c.last); !got.Equal(c.want) {
			t.Errorf("after %v: %v, want %v", c.last, got, c.want)
		}
	}
	every := config.Schedule{EveryHours: 1.5}
	last := time.Date(2026, 12, 27, 10, 0, 0, 0, loc)
	if got := NextDue(every, last); !got.Equal(last.Add(90 * time.Minute)) {
		t.Errorf("every 1.5h: %v", got)
	}
}

// A second relay that finds the factory open learns where its panel is, so
// it can send the command there instead of guessing the default port.
func TestLockNamesThePanelAddress(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Advertise("http://127.0.0.1:7091"); err != nil {
		t.Fatal(err)
	}
	_, err = OpenStore(dir)
	var locked *LockedError
	if !errors.As(err, &locked) || locked.URL != "http://127.0.0.1:7091" || !strings.Contains(err.Error(), "relay serve at http://127.0.0.1:7091") {
		t.Fatalf("got %v", err)
	}
}

// While only timed approvals are left, the line says what it waits for.
func TestIdleStateNamesTimedApprovals(t *testing.T) {
	r := newRig(t, timedLine(config.OnTimeoutApprove), map[string]*scripted{})
	r.f.Add("Add a flag", "")
	r.f.tick(context.Background())
	busy, msg := r.f.idleState()
	if !busy || !strings.Contains(msg, "1 item(s) at timed approvals") || !strings.Contains(msg, "relay factory approve") {
		t.Fatalf("busy %v, %q", busy, msg)
	}
}
