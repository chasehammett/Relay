// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package memory

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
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

// How long each credential lasts.
const (
	AccessTTL   = time.Hour
	RefreshTTL  = 90 * 24 * time.Hour
	PersonalTTL = 5 * 365 * 24 * time.Hour
	codeTTL     = 5 * time.Minute
	pendingTTL  = 15 * time.Minute
	maxClients  = 200
	pbkdfIter   = 600_000
)

// Token kinds.
const (
	kindAccess   = "access"
	kindRefresh  = "refresh"
	kindPersonal = "personal"
)

// Client is an app registered with the server (RFC 7591).
type Client struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	RedirectURIs []string  `json:"redirect_uris"`
	SecretHash   string    `json:"secret_hash,omitempty"` // empty: a public client, PKCE only
	Created      time.Time `json:"created"`
	LastUsed     time.Time `json:"last_used,omitzero"`
}

// grant is a stored token, keyed by the SHA-256 of its value; the value
// itself is never written down.
type grant struct {
	Kind     string    `json:"kind"`
	ClientID string    `json:"client_id,omitempty"`
	Name     string    `json:"name"` // the app, shown as a memory's source
	Expires  time.Time `json:"expires"`
}

type owner struct {
	Salt string `json:"salt"`
	Hash string `json:"hash"`
	Iter int    `json:"iter"`
}

type authFile struct {
	Owner   *owner            `json:"owner,omitempty"`
	Clients map[string]Client `json:"clients"`
	Tokens  map[string]grant  `json:"tokens"`
}

// Auth is the server's sign-in state: the owner's passphrase (hashed), the
// apps that registered, and their tokens (hashed). Like Store it rereads its
// file when another process changed it, so relay memory token works while
// the server runs.
type Auth struct {
	path string
	mu   sync.Mutex
	f    authFile
	mod  time.Time
	now  func() time.Time
	env  string // a passphrase from the environment, used instead of the file's
}

// OpenAuth reads dir/auth.json. passphrase, when not empty, is the owner's
// passphrase for this process (RELAY_MEMORY_PASSPHRASE in a container),
// taking the place of one set with SetPassphrase.
func OpenAuth(dir, passphrase string) (*Auth, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	a := &Auth{path: filepath.Join(dir, "auth.json"), now: time.Now, env: passphrase}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a, a.load()
}

func (a *Auth) load() error {
	st, err := os.Stat(a.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		a.f, a.mod = authFile{}, time.Time{}
		a.f.init()
		return nil
	case err != nil:
		return err
	case st.ModTime().Equal(a.mod):
		return nil
	}
	b, err := os.ReadFile(a.path)
	if err != nil {
		return err
	}
	var f authFile
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("%s: %w", a.path, err)
	}
	f.init()
	a.f, a.mod = f, st.ModTime()
	return nil
}

func (f *authFile) init() {
	if f.Clients == nil {
		f.Clients = map[string]Client{}
	}
	if f.Tokens == nil {
		f.Tokens = map[string]grant{}
	}
}

func (a *Auth) save() error {
	a.prune()
	if err := fileio.WriteJSON(a.path, a.f, 0o600); err != nil {
		return err
	}
	if st, err := os.Stat(a.path); err == nil {
		a.mod = st.ModTime()
	}
	return nil
}

func (a *Auth) lock() error {
	a.mu.Lock()
	if err := a.load(); err != nil {
		a.mu.Unlock()
		return err
	}
	return nil
}

// prune drops expired tokens, and when the client list is full, the oldest
// clients that hold no token (registration is open, so it must not grow
// without bound).
func (a *Auth) prune() {
	now := a.now()
	used := map[string]bool{}
	for k, g := range a.f.Tokens {
		if now.After(g.Expires) {
			delete(a.f.Tokens, k)
			continue
		}
		used[g.ClientID] = true
	}
	if len(a.f.Clients) <= maxClients {
		return
	}
	var idle []Client
	for _, c := range a.f.Clients {
		if !used[c.ID] {
			idle = append(idle, c)
		}
	}
	sort.Slice(idle, func(i, j int) bool { return idle[i].Created.Before(idle[j].Created) })
	for _, c := range idle {
		if len(a.f.Clients) <= maxClients {
			break
		}
		delete(a.f.Clients, c.ID)
	}
}

// HasPassphrase reports whether the owner can sign in.
func (a *Auth) HasPassphrase() bool {
	if a.env != "" {
		return true
	}
	if a.lock() != nil {
		return false
	}
	defer a.mu.Unlock()
	return a.f.Owner != nil
}

// SetPassphrase stores the owner's passphrase, hashed with PBKDF2-SHA256.
func (a *Auth) SetPassphrase(p string) error {
	if len([]rune(p)) < 12 {
		return errors.New("use a passphrase of at least 12 characters")
	}
	salt := randomBytes(16)
	h, err := pbkdf2.Key(sha256.New, p, salt, pbkdfIter, 32)
	if err != nil {
		return err
	}
	if err := a.lock(); err != nil {
		return err
	}
	defer a.mu.Unlock()
	a.f.Owner = &owner{Salt: hex.EncodeToString(salt), Hash: hex.EncodeToString(h), Iter: pbkdfIter}
	return a.save()
}

// CheckPassphrase reports whether p is the owner's passphrase.
func (a *Auth) CheckPassphrase(p string) bool {
	if a.env != "" {
		return subtle.ConstantTimeCompare(sha(p), sha(a.env)) == 1
	}
	if a.lock() != nil {
		return false
	}
	o := a.f.Owner
	a.mu.Unlock()
	if o == nil {
		return false
	}
	salt, err1 := hex.DecodeString(o.Salt)
	want, err2 := hex.DecodeString(o.Hash)
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, p, salt, o.Iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// Register adds a client. secret is returned once, for a confidential
// client; a public client ("none") proves itself with PKCE alone.
func (a *Auth) Register(name string, redirects []string, public bool) (Client, string, error) {
	if err := a.lock(); err != nil {
		return Client{}, "", err
	}
	defer a.mu.Unlock()
	c := Client{ID: "c_" + token(12), Name: name, RedirectURIs: redirects, Created: a.now().UTC()}
	var secret string
	if !public {
		secret = token(24)
		c.SecretHash = hex.EncodeToString(sha(secret))
	}
	a.f.Clients[c.ID] = c
	return c, secret, a.save()
}

// Client returns a registered client.
func (a *Auth) Client(id string) (Client, bool) {
	if a.lock() != nil {
		return Client{}, false
	}
	defer a.mu.Unlock()
	c, ok := a.f.Clients[id]
	return c, ok
}

// ClientSecretOK reports whether a client presented its secret, or needs none.
func (c Client) ClientSecretOK(secret string) bool {
	if c.SecretHash == "" {
		return true
	}
	want, err := hex.DecodeString(c.SecretHash)
	return err == nil && subtle.ConstantTimeCompare(sha(secret), want) == 1
}

// Issued is a new access token and, for an app, its refresh token.
type Issued struct {
	Access  string
	Refresh string
	Expires time.Duration
}

// Issue gives a client a new access and refresh token.
func (a *Auth) Issue(c Client) (Issued, error) {
	if err := a.lock(); err != nil {
		return Issued{}, err
	}
	defer a.mu.Unlock()
	now := a.now()
	out := Issued{Access: "rma_" + token(32), Refresh: "rmr_" + token(32), Expires: AccessTTL}
	a.f.Tokens[hashKey(out.Access)] = grant{Kind: kindAccess, ClientID: c.ID, Name: c.Name, Expires: now.Add(AccessTTL)}
	a.f.Tokens[hashKey(out.Refresh)] = grant{Kind: kindRefresh, ClientID: c.ID, Name: c.Name, Expires: now.Add(RefreshTTL)}
	c.LastUsed = now.UTC()
	a.f.Clients[c.ID] = c
	return out, a.save()
}

// Refresh trades a refresh token for new tokens; the old refresh token stops
// working (rotation), so a copied one is good for one use at most.
func (a *Auth) Refresh(refresh string, c Client) (Issued, error) {
	if err := a.lock(); err != nil {
		return Issued{}, err
	}
	k := hashKey(refresh)
	g, ok := a.f.Tokens[k]
	if !ok || g.Kind != kindRefresh || g.ClientID != c.ID || a.now().After(g.Expires) {
		a.mu.Unlock()
		return Issued{}, errors.New("refresh token is not valid")
	}
	delete(a.f.Tokens, k)
	a.mu.Unlock()
	return a.Issue(c)
}

// Personal issues a long-lived token for a CLI (Codex, Claude Code, curl)
// that cannot do the OAuth sign-in. It is printed once and stored hashed.
func (a *Auth) Personal(name string) (string, error) {
	if err := a.lock(); err != nil {
		return "", err
	}
	defer a.mu.Unlock()
	t := "rmp_" + token(32)
	a.f.Tokens[hashKey(t)] = grant{Kind: kindPersonal, Name: name, Expires: a.now().Add(PersonalTTL)}
	return t, a.save()
}

// Verify returns the app a bearer token belongs to and when it expires.
func (a *Auth) Verify(tok string) (name string, expires time.Time, ok bool) {
	if a.lock() != nil {
		return "", time.Time{}, false
	}
	defer a.mu.Unlock()
	g, found := a.f.Tokens[hashKey(tok)]
	if !found || g.Kind == kindRefresh || a.now().After(g.Expires) {
		return "", time.Time{}, false
	}
	return g.Name, g.Expires, true
}

// Session is one app that can reach the memory.
type Session struct {
	Name    string    `json:"name"`
	Kind    string    `json:"kind"` // "app" (signed in with OAuth) or "personal" (a token)
	Expires time.Time `json:"expires"`
}

// Sessions lists the apps with a live token, longest-lived first.
func (a *Auth) Sessions() []Session {
	if a.lock() != nil {
		return nil
	}
	defer a.mu.Unlock()
	best := map[string]Session{}
	now := a.now()
	for _, g := range a.f.Tokens {
		if now.After(g.Expires) || g.Kind == kindAccess {
			continue
		}
		kind, key := "app", "c:"+g.ClientID
		if g.Kind == kindPersonal {
			kind, key = "personal", "p:"+g.Name+g.Expires.String()
		}
		if s, ok := best[key]; !ok || g.Expires.After(s.Expires) {
			best[key] = Session{Name: g.Name, Kind: kind, Expires: g.Expires}
		}
	}
	out := make([]Session, 0, len(best))
	for _, s := range best {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Expires.After(out[j].Expires) })
	return out
}

// SignOutAll revokes every token and forgets every client: each app must
// sign in again, and personal tokens stop working.
func (a *Auth) SignOutAll() (int, error) {
	if err := a.lock(); err != nil {
		return 0, err
	}
	defer a.mu.Unlock()
	n := len(a.f.Tokens)
	a.f.Tokens, a.f.Clients = map[string]grant{}, map[string]Client{}
	return n, a.save()
}

// NewPassphrase makes a random passphrase: six groups of four letters and
// digits, about 120 bits.
func NewPassphrase() string {
	s := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randomBytes(15)))
	var g []string
	for i := 0; i+4 <= len(s); i += 4 {
		g = append(g, s[i:i+4])
	}
	return strings.Join(g, "-")
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// token is n random bytes, URL-safe.
func token(n int) string {
	return strings.TrimRight(base32.StdEncoding.EncodeToString(randomBytes(n)), "=")
}

func sha(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

func hashKey(tok string) string { return hex.EncodeToString(sha(tok)) }
