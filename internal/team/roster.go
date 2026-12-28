// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package team

import (
	"fmt"
	"strings"
)

// The roster: every teammate's unique name, the seat it works (a task or a
// station) and its role, recorded as join messages on the board.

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
