// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The gardener: a mistake the line keeps sending work back for becomes a
// check, so nobody has to say it a third time. It groups the lessons
// (review feedback that sent items back) into patterns, and when a pattern
// has hit enough different items, queues a work item to make it impossible:
// a lint rule, a test or a gate, not another comment.

package factory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/chasehammett/relay/internal/team"
)

// Pattern is a mistake seen on several items.
type Pattern struct {
	Key      string   `json:"key"`
	Example  string   `json:"example"`
	Items    []string `json:"items"`    // distinct items it sent back
	Stations []string `json:"stations"` // "review -> build"
	Samples  []string `json:"samples"`  // how reviewers put it, up to 5
	Gardened string   `json:"gardened,omitempty"`
}

// DefaultRepeats is how many different items a mistake must send back
// before the gardener acts on it.
const DefaultRepeats = 3

// Patterns groups the line's lessons into mistakes, most frequent first.
// Only patterns that hit at least min different items are returned.
func (f *Foreman) Patterns(min int) []Pattern {
	if min <= 0 {
		min = DefaultRepeats
	}
	type cluster struct {
		seed  map[string]bool
		p     Pattern
		items map[string]bool
		st    map[string]bool
	}
	var cs []*cluster
	for _, l := range f.Store.AllLessons() {
		for _, pt := range l.Points {
			words := keywords(pt)
			if len(words) == 0 {
				continue
			}
			var c *cluster
			for _, x := range cs {
				if similar(words, x.seed) {
					c = x
					break
				}
			}
			if c == nil {
				c = &cluster{seed: words, p: Pattern{Key: keyOf(words), Example: pt}, items: map[string]bool{}, st: map[string]bool{}}
				cs = append(cs, c)
			}
			c.items[l.Item] = true
			c.st[l.From+" -> "+l.To] = true
			if len(c.p.Samples) < 5 && !contains(c.p.Samples, pt) {
				c.p.Samples = append(c.p.Samples, pt)
			}
		}
	}
	done := f.gardened()
	var out []Pattern
	for _, c := range cs {
		if len(c.items) < min {
			continue
		}
		c.p.Items, c.p.Stations = sortedSet(c.items), sortedSet(c.st)
		for key, id := range done {
			if key == c.p.Key || similar(c.seed, wordSet(key)) {
				c.p.Gardened = id
				break
			}
		}
		out = append(out, c.p)
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Items) > len(out[j].Items) })
	return out
}

// Garden queues a work item for every pattern that has hit min items and
// has none yet, and returns the patterns it queued.
func (f *Foreman) Garden(min int) ([]Pattern, error) {
	f.gardenMu.Lock()
	defer f.gardenMu.Unlock()
	var added []Pattern
	for _, p := range f.Patterns(min) {
		if p.Gardened != "" {
			continue
		}
		it, err := f.Add("Make this mistake impossible: "+clip(p.Example, 70), gardenBrief(p))
		if err != nil {
			return added, err
		}
		p.Gardened = it.ID
		if err := f.markGardened(p.Key, it.ID); err != nil {
			return added, err
		}
		if b := f.floorBoard(); b != nil {
			cfg := f.config()
			who, err := b.Join("gardener", "the gardener: turns mistakes the line keeps making into checks", team.Pool(cfg.Team.Names, cfg.Team.Advisors))
			if err != nil {
				who = "gardener"
			}
			_ = b.Post(team.Message{From: who, Kind: team.KindRule,
				Text: fmt.Sprintf("%d items were sent back for: %s. Queued %s to turn it into a check.", len(p.Items), p.Example, it.ID)})
		}
		f.logf("gardener: %d items were sent back for %q; queued %s", len(p.Items), clip(p.Example, 60), it.ID)
		added = append(added, p)
	}
	return added, nil
}

// gardenAfter runs the gardener after a lesson was learned, when the
// blueprint turns it on.
func (f *Foreman) gardenAfter(l *Lesson) {
	bp := f.config().Factory
	if l == nil || bp == nil || !bp.Lessons || bp.Garden == nil {
		return
	}
	if _, err := f.Garden(bp.Garden.MinRepeats); err != nil {
		f.logf("gardener: %v", err)
	}
}

func gardenBrief(p Pattern) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The line keeps sending work back for the same mistake: %d items (%s) were returned by %s for it.\n\n",
		len(p.Items), strings.Join(p.Items, ", "), strings.Join(p.Stations, ", "))
	b.WriteString("How reviewers put it:\n")
	for _, s := range p.Samples {
		fmt.Fprintf(&b, "- %s\n", s)
	}
	b.WriteString("\nMake this mistake impossible to repeat instead of fixing it again: add a check that fails when it happens, " +
		"such as a lint rule, a test, a type, or a script. If the check is a command, add it to the gates in relay.json so every " +
		"task runs it. Do not fix the individual items, and do not add a comment or a doc line in place of a check.\n")
	return b.String()
}

// gardened maps each gardened pattern's key to the item that took it.
func (f *Foreman) gardened() map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(filepath.Join(f.Store.Dir, "garden.json"))
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func (f *Foreman) markGardened(key, item string) error {
	all := f.gardened()
	all[key] = item
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(f.Store.Dir, "garden.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var stopwords = map[string]bool{"the": true, "and": true, "for": true, "that": true, "this": true, "with": true, "not": true,
	"are": true, "was": true, "but": true, "you": true, "your": true, "has": true, "have": true, "from": true, "into": true,
	"when": true, "its": true, "it's": true, "should": true, "must": true, "does": true, "doesn't": true,
	"there": true, "which": true, "what": true, "also": true, "been": true, "will": true, "can": true, "all": true, "any": true,
	"use": true, "uses": true, "used": true, "one": true, "out": true, "add": true, "still": true, "only": true,
	"before": true, "after": true, "without": true, "instead": true, "new": true, "now": true, "again": true}

// keywords is the set of meaningful words in a lesson, lightly stemmed.
func keywords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' }) {
		if len(w) < 3 || stopwords[w] {
			continue
		}
		out[stem(w)] = true
	}
	return out
}

func keyOf(words map[string]bool) string { return strings.Join(sortedSet(words), " ") }

func wordSet(key string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(key) {
		out[w] = true
	}
	return out
}

// similar reports whether two lessons are about the same mistake: they share
// at least two keywords, and most of the shorter one's.
func similar(a, b map[string]bool) bool {
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return n >= 2 && float64(n) >= 0.6*float64(min(len(a), len(b)))
}

// stem folds the endings reviewers vary ("validate", "validation",
// "validated"; "save", "saving") so the same mistake matches itself.
func stem(w string) string {
	for _, suf := range []string{"ations", "ation", "ions", "ion", "ings", "ing", "ed", "es", "s", "e"} {
		if strings.HasSuffix(w, suf) && len(w)-len(suf) >= 3 {
			w = strings.TrimSuffix(w, suf)
			break
		}
	}
	if len(w) > 5 {
		w = w[:5]
	}
	return w
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func contains(s []string, x string) bool {
	for _, v := range s {
		if v == x {
			return true
		}
	}
	return false
}
