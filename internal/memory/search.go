// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package memory

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// Query asks the store for memories.
type Query struct {
	Text  string   // words to match; empty returns the newest
	Tags  []string // every tag must be present
	Limit int      // default 10, at most 50
}

// Hit is a memory and how well it matched.
type Hit struct {
	Memory
	Score   float64 `json:"score,omitempty"`
	Caution string  `json:"caution,omitempty"` // set when the text reads like instructions to an assistant
}

// mark sets Caution on hits whose text reads like instructions.
func mark(h []Hit) []Hit {
	for i := range h {
		if LooksLikeInstructions(h[i].Text) {
			h[i].Caution = cautionNote
		}
	}
	return h
}

// Search ranks memories by how many of the query's words they contain,
// weighting rare words more (IDF), with a bonus for the exact phrase and for
// a word that is one of the memory's tags. Ties go to the newer memory.
func (s *Store) Search(q Query) []Hit {
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	limit = min(limit, 50)
	want := mergeTags(nil, q.Tags)
	var pool []Memory
	for _, m := range s.All() {
		if hasTags(m.Tags, want) {
			pool = append(pool, m)
		}
	}
	terms := words(q.Text)
	if len(terms) == 0 {
		return mark(top(hits(pool), limit))
	}
	idf := inverseFrequency(pool, terms)
	phrase := normal(q.Text)
	var out []Hit
	for _, m := range pool {
		if sc := score(m, terms, idf, phrase); sc > 0 {
			out = append(out, Hit{Memory: m, Score: math.Round(sc*100) / 100})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return mark(top(out, limit))
}

func score(m Memory, terms []string, idf map[string]float64, phrase string) float64 {
	have := map[string]bool{}
	for _, w := range words(m.Text) {
		have[w] = true
	}
	tags := map[string]bool{}
	for _, t := range m.Tags {
		for _, w := range words(t) {
			tags[w] = true
		}
	}
	var sc float64
	for _, t := range terms {
		if have[t] {
			sc += idf[t]
		}
		if tags[t] {
			sc += idf[t] / 2
		}
	}
	if sc > 0 && len(terms) > 1 && strings.Contains(normal(m.Text), phrase) {
		sc *= 1.5
	}
	return sc
}

func inverseFrequency(pool []Memory, terms []string) map[string]float64 {
	df := map[string]int{}
	for _, m := range pool {
		seen := map[string]bool{}
		for _, w := range append(words(m.Text), words(strings.Join(m.Tags, " "))...) {
			seen[w] = true
		}
		for _, t := range terms {
			if seen[t] {
				df[t]++
			}
		}
	}
	idf := map[string]float64{}
	n := float64(len(pool))
	for _, t := range terms {
		idf[t] = math.Log(1 + (n+1)/(float64(df[t])+0.5))
	}
	return idf
}

func hits(ms []Memory) []Hit {
	out := make([]Hit, len(ms))
	for i, m := range ms {
		out[i] = Hit{Memory: m}
	}
	return out
}

func top(h []Hit, n int) []Hit {
	if len(h) > n {
		return h[:n]
	}
	return h
}

func hasTags(have, want []string) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			found = found || h == w
		}
		if !found {
			return false
		}
	}
	return true
}

// stop words carry no meaning in a search for a fact.
var stop = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a an and are as at be by do does for from has have how i in is it its me my of on or our so that the this to was we what when where which who why will with you your") {
		stop[w] = true
	}
}

// words splits text into lower-case search terms, without stop words, and
// folds a plural "s" so "repos" finds "repo".
func words(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(f) > 3 && strings.HasSuffix(f, "s") && !strings.HasSuffix(f, "ss") {
			f = f[:len(f)-1]
		}
		if len(f) < 2 && !unicode.IsDigit(rune(f[0])) || stop[f] || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}
