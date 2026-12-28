// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package team

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Environment variables that put a CLI agent, or a command it runs, on a
// board. `relay team` reads them.
const (
	EnvBoard    = "RELAY_TEAM"
	EnvMember   = "RELAY_TEAM_MEMBER"
	EnvAdvisors = "RELAY_TEAM_ADVISORS"
	EnvMaxAsks  = "RELAY_TEAM_MAX_ASKS"
	EnvConfig   = "RELAY_CONFIG"
)

// AskFunc gets an advisor's answer to a question. The run supplies it: it
// calls the advisor agent read-only in the asker's checkout, through the
// run's retries, ledger and budget.
type AskFunc func(ctx context.Context, from, advisor, question string) (string, error)

// Member is one agent's seat on a board. It is safe for one agent call to
// use from several goroutines.
type Member struct {
	Board *Board
	Who   string
	// Advisors are the agents this member may ask and wait for an answer;
	// MaxAsks caps those questions per member (default 3).
	Advisors []string
	MaxAsks  int
	AskFn    AskFunc
	// ExtraEnv is added to Env, e.g. the config path `relay team ask` needs.
	ExtraEnv []string

	mu      sync.Mutex
	cursor  int
	asked   int
	claimed map[string]bool
}

// NewMember seats who on b, with a cursor at the board's current end when
// fresh is false (it has already seen the history in its prompt) or at the
// start when true.
func NewMember(b *Board, who string, fresh bool) (*Member, error) {
	m := &Member{Board: b, Who: who, claimed: map[string]bool{}}
	if !fresh {
		all, err := b.All()
		if err != nil {
			return nil, err
		}
		if len(all) > 0 {
			m.cursor = all[len(all)-1].ID
		}
	}
	return m, nil
}

// MarkRead moves the member's cursor to id, when that is further on: the
// messages up to id were shown to it some other way (its prompt).
func (m *Member) MarkRead(id int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id > m.cursor {
		m.cursor = id
	}
}

// Name is the member's name on the board.
func (m *Member) Name() string { return m.Who }

// Post sends a message from this member.
func (m *Member) Post(kind, to, text string, files []string) error {
	return m.Board.Post(Message{From: m.Who, To: to, Kind: kind, Text: text, Files: files})
}

// Unread returns, formatted, what others posted for this member or for
// everyone since it last looked, and moves its cursor past it.
func (m *Member) Unread() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msgs, err := m.Board.Since(m.cursor)
	if err != nil {
		return "", err
	}
	var mine []Message
	for _, msg := range msgs {
		m.cursor = msg.ID
		if msg.From != m.Who && msg.For(m.Who) {
			mine = append(mine, msg)
		}
	}
	return Format(mine), nil
}

// ErrNoAdvisor is returned for a question to someone who is not an advisor.
var ErrNoAdvisor = errors.New("not an advisor")

// Ask puts a question to an advisor and waits for the answer, or posts it to
// a teammate who will see it on their next turn.
func (m *Member) Ask(ctx context.Context, to, question string) (string, error) {
	to = strings.TrimSpace(to)
	question = strings.TrimSpace(question)
	if to == "" || question == "" {
		return "", errors.New("ask needs who to ask and a question")
	}
	if !slices.Contains(m.Advisors, to) || m.AskFn == nil {
		if err := m.Post(KindQuestion, to, question, nil); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s is not an advisor you can wait on, so the question is posted to the team for %s; "+
			"keep working and check team_read for the reply. Advisors: %s.", to, to, orNone(m.Advisors)), nil
	}
	m.mu.Lock()
	limit := m.MaxAsks
	if limit <= 0 {
		limit = 3
	}
	if m.asked >= limit {
		m.mu.Unlock()
		return "", fmt.Errorf("you have used all %d questions to advisors for this task; decide with what you know", limit)
	}
	m.asked++
	m.mu.Unlock()
	if err := m.Post(KindQuestion, to, question, nil); err != nil {
		return "", err
	}
	answer, err := m.AskFn(ctx, m.Who, to, question)
	if err != nil {
		return "", fmt.Errorf("%s could not answer: %w", to, err)
	}
	if err := m.Board.Post(Message{From: to, To: m.Who, Kind: KindAnswer, Text: answer}); err != nil {
		return "", err
	}
	return answer, nil
}

// Touch is called before this member changes path. It claims the file and
// returns "", or returns the teammate already holding it without claiming.
func (m *Member) Touch(path string) string {
	path = cleanFiles([]string{path})[0]
	m.mu.Lock()
	if m.claimed[path] {
		m.mu.Unlock()
		return ""
	}
	m.mu.Unlock()
	all, err := m.Board.All()
	if err != nil {
		return ""
	}
	if who := Claims(all)[path]; who != "" && who != m.Who {
		return who
	}
	if m.Post(KindClaim, "", "", []string{path}) == nil {
		m.mu.Lock()
		m.claimed[path] = true
		m.mu.Unlock()
	}
	return ""
}

// Done posts that the member finished, which releases its claims.
func (m *Member) Done(text string, files []string) error {
	m.mu.Lock()
	m.claimed = map[string]bool{}
	m.mu.Unlock()
	return m.Post(KindDone, "", text, files)
}

// Env puts a CLI agent, and commands it runs, on the board.
func (m *Member) Env() []string {
	limit := m.MaxAsks
	if limit <= 0 {
		limit = 3
	}
	env := []string{EnvBoard + "=" + m.Board.Path(), EnvMember + "=" + m.Who,
		EnvAdvisors + "=" + strings.Join(m.Advisors, ","), EnvMaxAsks + "=" + strconv.Itoa(limit)}
	return append(env, m.ExtraEnv...)
}

// AdvisorNames lists who the member may ask.
func (m *Member) AdvisorNames() []string { return m.Advisors }

func orNone(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}
