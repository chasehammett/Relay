// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package team is the channel agents working at the same time use to
// coordinate, the way a dev team uses a chat room and a board.
//
// A Board is an append-only log of messages in one JSON-lines file. Every
// agent on a run (the lead, each worker, the verifier, any advisor) is a
// Member with its own read cursor. Members post notes, questions, answers,
// blockers and claims on the files they are changing; each one sees what the
// others posted since it last looked. The file works across processes, so a
// CLI agent such as Claude Code or Codex joins the same conversation by
// running `relay team read` and `relay team post` from its shell.
//
// Message IDs are line numbers, assigned on read. Writers only append, each
// message in a single write, so concurrent writers never interleave a line
// and never fight over an ID.
package team

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Kinds of message. Claim, release and done move file ownership; the
// others are conversation.
const (
	KindNote     = "note"     // a status update or a heads-up
	KindPlan     = "plan"     // the lead's split of the work
	KindQuestion = "question" // asks someone something
	KindAnswer   = "answer"   // answers a question
	KindBlocker  = "blocker"  // stuck: needs someone else's change first
	KindClaim    = "claim"    // starts changing these files
	KindRelease  = "release"  // stops changing these files
	KindDone     = "done"     // finished; releases every claim
	KindProof    = "proof"    // evidence that the change works
	KindRule     = "rule"     // a mistake turned into a check
	KindJoin     = "join"     // a new teammate's name, seat and role
)

var kinds = map[string]bool{KindNote: true, KindPlan: true, KindQuestion: true, KindAnswer: true, KindBlocker: true,
	KindClaim: true, KindRelease: true, KindDone: true, KindProof: true, KindRule: true, KindJoin: true}

// ValidKind reports whether k is a kind of message.
func ValidKind(k string) bool { return kinds[k] }

// Everyone is the To of a message for the whole team.
const Everyone = "all"

// MaxText is the longest message text kept; longer text is cut. A channel
// is for coordination, not for pasting files.
const MaxText = 2000

// Message is one post on the board.
type Message struct {
	ID    int       `json:"-"` // line number, from 1
	At    time.Time `json:"at"`
	From  string    `json:"from"`
	To    string    `json:"to,omitempty"` // a member, or empty / "all" for everyone
	Kind  string    `json:"kind"`
	Text  string    `json:"text,omitempty"`
	Files []string  `json:"files,omitempty"`
	// Seat is what a join message names: the task or station the new
	// teammate works ("f-12/t2", "review#f-12").
	Seat string `json:"seat,omitempty"`
	// Cost is what producing this message cost, for answers from an
	// advisor run in another process; the run adds it to its spend.
	Cost float64 `json:"cost_usd,omitempty"`
}

// For reports whether m is addressed to member name (directly or to everyone).
func (m Message) For(name string) bool {
	return m.To == "" || strings.EqualFold(m.To, Everyone) || strings.EqualFold(m.To, name)
}

// Board is one team's channel, backed by a file.
type Board struct {
	path   string
	mu     sync.Mutex // serializes this process's writers; O_APPEND covers others
	joinMu sync.Mutex // one name handed out at a time
	now    func() time.Time
}

// Open opens or creates the board at path.
func Open(path string) (*Board, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return &Board{path: path, now: time.Now}, nil
}

// Path is the board's file.
func (b *Board) Path() string { return b.path }

// Post appends a message. From and Kind are required; Text is cut to
// MaxText and file paths are cleaned.
func (b *Board) Post(m Message) error {
	if strings.TrimSpace(m.From) == "" {
		return errors.New("team: a message needs a sender")
	}
	if !ValidKind(m.Kind) {
		return fmt.Errorf("team: unknown kind %q", m.Kind)
	}
	if m.To == Everyone {
		m.To = ""
	}
	m.Text = strings.TrimSpace(m.Text)
	if len(m.Text) > MaxText {
		m.Text = m.Text[:MaxText] + " [cut]"
	}
	m.Files = cleanFiles(m.Files)
	if m.At.IsZero() {
		m.At = b.now().UTC()
	}
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	b.mu.Lock()
	defer b.mu.Unlock()
	f, err := os.OpenFile(b.path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// All returns every message in order. A line that cannot be read (a
// write cut off by a crash) is skipped, but still takes its ID.
func (b *Board) All() ([]Message, error) {
	data, err := os.ReadFile(b.path)
	if err != nil {
		return nil, err
	}
	var out []Message
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		var m Message
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.From == "" {
			continue
		}
		m.ID = n
		out = append(out, m)
	}
	return out, sc.Err()
}

// Since returns the messages after ID last.
func (b *Board) Since(last int) ([]Message, error) {
	all, err := b.All()
	if err != nil {
		return nil, err
	}
	i := sort.Search(len(all), func(i int) bool { return all[i].ID > last })
	return all[i:], nil
}

// Claims maps each claimed file to the member holding it. A member's claim
// lasts until it releases the file, posts done, or someone else claims it
// after a release.
func Claims(msgs []Message) map[string]string {
	held := map[string]string{}
	for _, m := range msgs {
		switch m.Kind {
		case KindClaim:
			for _, f := range m.Files {
				if _, taken := held[f]; !taken {
					held[f] = m.From
				}
			}
		case KindRelease:
			for _, f := range m.Files {
				if held[f] == m.From {
					delete(held, f)
				}
			}
		case KindDone:
			for f, who := range held {
				if who == m.From {
					delete(held, f)
				}
			}
		}
	}
	return held
}

// Format renders messages for a model or a terminal, one per line, oldest
// first, with an ID a reply can point at.
func Format(msgs []Message) string {
	var b strings.Builder
	for _, m := range msgs {
		to := ""
		if m.To != "" {
			to = " -> " + m.To
		}
		fmt.Fprintf(&b, "#%d %s%s [%s]", m.ID, m.From, to, m.Kind)
		if len(m.Files) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(m.Files, ", "))
		}
		if m.Text != "" {
			b.WriteString(": " + strings.ReplaceAll(m.Text, "\n", "\n    "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Spent is what answers produced in other processes cost.
func Spent(msgs []Message) float64 {
	var total float64
	for _, m := range msgs {
		total += m.Cost
	}
	return total
}

func cleanFiles(files []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		f = filepath.ToSlash(filepath.Clean(f))
		f = strings.TrimPrefix(f, "./")
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// FormatClaims lists who holds which file right now, one per line, for a
// prompt: an agent joining mid-run must know what its teammates are editing
// even though the claims came before it started.
func FormatClaims(msgs []Message, except string) string {
	held := Claims(msgs)
	files := make([]string, 0, len(held))
	for f, who := range held {
		if who != except {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	var b strings.Builder
	for _, f := range files {
		fmt.Fprintf(&b, "- %s: held by %s\n", f, held[f])
	}
	return b.String()
}

// Names is the pool teammates are named from, in order, unless the config
// gives its own. Short, easy to tell apart, and easy to address.
var Names = []string{"Wren", "Finch", "Heron", "Kestrel", "Osprey", "Robin", "Swift", "Tern", "Lark", "Merlin",
	"Egret", "Ibis", "Kite", "Linnet", "Plover", "Raven", "Starling", "Thrush", "Avocet", "Bunting",
	"Curlew", "Dunlin", "Eider", "Godwit", "Harrier", "Jay", "Knot", "Lapwing", "Martin", "Nightjar",
	"Oriole", "Petrel", "Quail", "Redstart", "Shrike", "Teal", "Vireo", "Warbler", "Yellowlegs", "Zebrafinch"}

// Seat is one teammate on the roster.
type Seat struct {
	Name string `json:"name"`
	Seat string `json:"seat"`
	Role string `json:"role"`
}

// Roster lists every teammate who joined, in order.
func Roster(msgs []Message) []Seat {
	var out []Seat
	for _, m := range msgs {
		if m.Kind == KindJoin {
			out = append(out, Seat{Name: m.From, Seat: m.Seat, Role: m.Text})
		}
	}
	return out
}

// Join names the teammate for seat: the name it already has on this board,
// or the next name from pool that nobody here has used. The join is posted,
// so every reader of the board, the panel included, knows who is who.
func (b *Board) Join(seat, role string, pool []string) (string, error) {
	if len(pool) == 0 {
		pool = Names
	}
	b.joinMu.Lock()
	defer b.joinMu.Unlock()
	all, err := b.All()
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, m := range all {
		if m.Kind == KindJoin && m.Seat == seat {
			return m.From, nil
		}
		taken[strings.ToLower(m.From)] = true
	}
	name := ""
	for round := 1; name == ""; round++ {
		for _, n := range pool {
			cand := n
			if round > 1 {
				cand = fmt.Sprintf("%s-%d", n, round)
			}
			if !taken[strings.ToLower(cand)] {
				name = cand
				break
			}
		}
	}
	return name, b.Post(Message{From: name, Kind: KindJoin, Seat: seat, Text: role})
}

// FormatRoster lists who is on the team, for a prompt.
func FormatRoster(seats []Seat, except string) string {
	var b strings.Builder
	for _, s := range seats {
		if s.Name != except {
			fmt.Fprintf(&b, "- %s: %s\n", s.Name, s.Role)
		}
	}
	return b.String()
}

// Pool is the names to hand out: custom, or Names, less any that would be
// mistaken for an advisor, which is addressed by its agent name.
func Pool(custom, advisors []string) []string {
	src := custom
	if len(src) == 0 {
		src = Names
	}
	var out []string
	for _, n := range src {
		clash := false
		for _, a := range advisors {
			if strings.EqualFold(a, n) {
				clash = true
			}
		}
		if !clash {
			out = append(out, n)
		}
	}
	return out
}
