// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package memory is one memory that every assistant can share. It keeps
// short facts a person wants remembered, serves them over MCP to Claude,
// ChatGPT, Grok, Gemini and any other MCP client, and signs those clients in
// with OAuth so only the owner's apps can read or write.
package memory

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chasehammett/relay/internal/fileio"
)

// Limits keep one memory a fact, not a document, and the store small enough
// to search by reading it whole.
const (
	MaxText     = 2000
	MaxTags     = 8
	MaxTagLen   = 40
	MaxMemories = 20000
)

// Memory is one remembered fact.
type Memory struct {
	ID      string    `json:"id"`
	Text    string    `json:"text"`
	Tags    []string  `json:"tags,omitempty"`
	Source  string    `json:"source,omitempty"` // the app that saved it: "Claude", "ChatGPT", "cli"
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// ErrNotFound is returned for an ID the store does not hold.
var ErrNotFound = errors.New("no memory with that id")

// Store holds the memories in one JSON file, written atomically.
type Store struct {
	path string
	mu   sync.Mutex
	mems []Memory
	mod  time.Time // the file's modification time when last read or written
	now  func() time.Time
}

// Open reads the store in dir (memories.json), creating dir if needed.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "memories.json"), now: time.Now}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// load rereads the file when another process (relay memory add while the
// server runs) changed it since this store last read or wrote it.
func (s *Store) load() error {
	st, err := os.Stat(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.mems, s.mod = nil, time.Time{}
		return nil
	case err != nil:
		return err
	case st.ModTime().Equal(s.mod):
		return nil
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	var mems []Memory
	if err := json.Unmarshal(b, &mems); err != nil {
		return fmt.Errorf("%s: %w", s.path, err)
	}
	s.mems, s.mod = mems, st.ModTime()
	return nil
}

func (s *Store) save() error {
	if err := fileio.WriteJSON(s.path, s.mems, 0o600); err != nil {
		return err
	}
	if st, err := os.Stat(s.path); err == nil {
		s.mod = st.ModTime()
	}
	return nil
}

// lock takes the store's lock with the file's latest contents loaded.
func (s *Store) lock() error {
	s.mu.Lock()
	if err := s.load(); err != nil {
		s.mu.Unlock()
		return err
	}
	return nil
}

// Add saves a new memory. A memory whose text matches an existing one
// (ignoring case and spacing) is not added twice: the existing one is
// returned, with any new tags merged in.
func (s *Store) Add(text string, tags []string, source string) (Memory, bool, error) {
	text, tags, err := clean(text, tags)
	if err != nil {
		return Memory{}, false, err
	}
	if err := s.lock(); err != nil {
		return Memory{}, false, err
	}
	defer s.mu.Unlock()
	key := normal(text)
	for i := range s.mems {
		if normal(s.mems[i].Text) == key {
			s.mems[i].Tags = mergeTags(s.mems[i].Tags, tags)
			s.mems[i].Updated = s.now().UTC()
			return s.mems[i], false, s.save()
		}
	}
	if len(s.mems) >= MaxMemories {
		return Memory{}, false, fmt.Errorf("memory is full (%d memories): forget some first", MaxMemories)
	}
	now := s.now().UTC()
	m := Memory{ID: newID(), Text: text, Tags: tags, Source: source, Created: now, Updated: now}
	s.mems = append(s.mems, m)
	return m, true, s.save()
}

// Update replaces a memory's text, and its tags when tags is not nil.
func (s *Store) Update(id, text string, tags []string) (Memory, error) {
	text, cleaned, err := clean(text, tags)
	if err != nil {
		return Memory{}, err
	}
	if err := s.lock(); err != nil {
		return Memory{}, err
	}
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return Memory{}, ErrNotFound
	}
	s.mems[i].Text = text
	if tags != nil {
		s.mems[i].Tags = cleaned
	}
	s.mems[i].Updated = s.now().UTC()
	return s.mems[i], s.save()
}

// Forget deletes a memory for good.
func (s *Store) Forget(id string) (Memory, error) {
	if err := s.lock(); err != nil {
		return Memory{}, err
	}
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return Memory{}, ErrNotFound
	}
	m := s.mems[i]
	s.mems = append(s.mems[:i], s.mems[i+1:]...)
	return m, s.save()
}

// Get returns one memory.
func (s *Store) Get(id string) (Memory, error) {
	if err := s.lock(); err != nil {
		return Memory{}, err
	}
	defer s.mu.Unlock()
	if i := s.find(id); i >= 0 {
		return s.mems[i], nil
	}
	return Memory{}, ErrNotFound
}

// All returns every memory, newest change first. A file that cannot be
// reread leaves the memories last read in place.
func (s *Store) All() []Memory {
	s.mu.Lock()
	_ = s.load()
	out := append([]Memory(nil), s.mems...)
	s.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}

// Len is how many memories the store holds.
func (s *Store) Len() int {
	s.mu.Lock()
	_ = s.load()
	defer s.mu.Unlock()
	return len(s.mems)
}

func (s *Store) find(id string) int {
	id = strings.TrimSpace(id)
	for i := range s.mems {
		if s.mems[i].ID == id {
			return i
		}
	}
	return -1
}

func clean(text string, tags []string) (string, []string, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", nil, errors.New("text is empty")
	case len([]rune(text)) > MaxText:
		return "", nil, fmt.Errorf("text is over %d characters: save one fact per memory", MaxText)
	}
	return text, mergeTags(nil, tags), nil
}

// mergeTags adds tags to have: lower case, no '#', no duplicates, at most
// MaxTags, each at most MaxTagLen characters.
func mergeTags(have, add []string) []string {
	out := append([]string(nil), have...)
	seen := map[string]bool{}
	for _, t := range out {
		seen[t] = true
	}
	for _, t := range add {
		t = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#")))
		t = strings.Join(strings.Fields(t), "-")
		if r := []rune(t); len(r) > MaxTagLen {
			t = string(r[:MaxTagLen])
		}
		if t == "" || seen[t] || len(out) >= MaxTags {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func normal(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "m_" + hex.EncodeToString(b)
}
