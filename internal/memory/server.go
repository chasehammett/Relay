// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package memory

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server serves the memory over MCP at /mcp, with the OAuth endpoints the
// apps use to sign in. Base is the address the apps reach it at, such as
// https://memory.example.com; every URL the server hands out is built from it.
type Server struct {
	Base    string
	Store   *Store
	Auth    *Auth
	Version string
	Log     *slog.Logger

	mu      sync.Mutex
	pending map[string]pendingAuth // consent pages shown, by id
	codes   map[string]authCode    // codes issued, not yet traded
	fails   []time.Time            // wrong passphrases in the last window
	now     func() time.Time
}

type pendingAuth struct {
	Client    Client
	Redirect  string
	State     string
	Challenge string
	Expires   time.Time
}

type authCode struct {
	ClientID  string
	Redirect  string
	Challenge string
	Expires   time.Time
}

// Wrong passphrases allowed in failWindow before sign-in pauses for that
// window. Global, not per address: behind a tunnel every request comes from
// the same address.
const (
	maxFails   = 5
	failWindow = 15 * time.Minute
	scope      = "memory"
)

// Handler returns the server's routes.
func (s *Server) Handler() http.Handler {
	s.Base = strings.TrimRight(s.Base, "/")
	if s.Log == nil {
		s.Log = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.pending, s.codes = map[string]pendingAuth{}, map[string]authCode{}

	mux := http.NewServeMux()
	prm := s.Base + "/.well-known/oauth-protected-resource"
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.resourceMeta)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.resourceMeta)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.serverMeta)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server/mcp", s.serverMeta)
	mux.HandleFunc("POST /register", s.register)
	mux.HandleFunc("GET /authorize", s.authorizePage)
	mux.HandleFunc("POST /authorize", s.authorizeSubmit)
	mux.HandleFunc("POST /token", s.token)
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcpServer() },
		&mcp.StreamableHTTPOptions{
			Stateless:           true,
			JSONResponse:        true,
			MaxRequestBodyBytes: 1 << 20,
			// The server is reached through a tunnel or a proxy whose Host is
			// public; every request carries a bearer token, which is the
			// protection against DNS rebinding.
			DisableLocalhostProtection: true,
		})
	guarded := auth.RequireBearerToken(s.verify, &auth.RequireBearerTokenOptions{ResourceMetadataURL: prm, Scopes: []string{scope}})(mcpHandler)
	mux.Handle("/mcp", guarded)
	return s.logged(limitBody(mux))
}

func (s *Server) verify(_ context.Context, tok string, _ *http.Request) (*auth.TokenInfo, error) {
	name, exp, ok := s.Auth.Verify(tok)
	if !ok {
		return nil, fmt.Errorf("%w: unknown or expired", auth.ErrInvalidToken)
	}
	return &auth.TokenInfo{Scopes: []string{scope}, Expiration: exp, UserID: "owner", Extra: map[string]any{"app": name}}, nil
}

func (s *Server) resourceMeta(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.Base + "/mcp",
		"authorization_servers":    []string{s.Base},
		"scopes_supported":         []string{scope},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "Relay memory",
	})
}

func (s *Server) serverMeta(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         s.Base,
		"authorization_endpoint":                         s.Base + "/authorize",
		"token_endpoint":                                 s.Base + "/token",
		"registration_endpoint":                          s.Base + "/register",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_post", "client_secret_basic"},
		"scopes_supported":                               []string{scope},
		"authorization_response_iss_parameter_supported": true,
	})
}

// register is open Dynamic Client Registration (RFC 7591): any app may
// register, but only the owner's passphrase turns a registration into
// access.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RedirectURIs []string `json:"redirect_uris"`
		Name         string   `json:"client_name"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "body is not JSON")
		return
	}
	if err := checkRedirects(req.RedirectURIs); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
		return
	}
	name := clip(strings.TrimSpace(req.Name), 60)
	if name == "" {
		name = hostOf(req.RedirectURIs[0])
	}
	method := req.AuthMethod
	switch method {
	case "":
		method = "client_secret_post"
	case "none", "client_secret_post", "client_secret_basic":
	default:
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "token_endpoint_auth_method must be none, client_secret_post or client_secret_basic")
		return
	}
	c, secret, err := s.Auth.Register(name, req.RedirectURIs, method == "none")
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", "could not save the client")
		return
	}
	s.Log.Info("client registered", "app", name, "redirect", hostOf(req.RedirectURIs[0]))
	out := map[string]any{
		"client_id": c.ID, "client_id_issued_at": c.Created.Unix(), "client_name": c.Name,
		"redirect_uris": c.RedirectURIs, "token_endpoint_auth_method": method,
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
	}
	if secret != "" {
		out["client_secret"], out["client_secret_expires_at"] = secret, 0
	}
	writeJSON(w, http.StatusCreated, out)
}

// checkRedirects allows HTTPS redirects and plain HTTP only to this machine
// (for desktop apps and CLIs), no fragments, at most ten.
func checkRedirects(uris []string) error {
	if len(uris) == 0 || len(uris) > 10 {
		return errors.New("give one to ten redirect_uris")
	}
	for _, raw := range uris {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.Fragment != "" || len(raw) > 500 {
			return fmt.Errorf("%q is not an absolute URL without a fragment", clip(raw, 80))
		}
		local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
		if u.Scheme != "https" && (u.Scheme != "http" || !local) {
			return fmt.Errorf("%q must be https (http only to localhost)", clip(raw, 80))
		}
	}
	return nil
}

// authorizePage checks the request and shows the owner a consent page that
// names the app and where it sends the code.
func (s *Server) authorizePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, ok := s.Auth.Client(q.Get("client_id"))
	redirect := q.Get("redirect_uri")
	if ok && redirect == "" && len(c.RedirectURIs) == 1 {
		redirect = c.RedirectURIs[0]
	}
	if !ok || !contains(c.RedirectURIs, redirect) {
		// Never redirect to an address the client did not register.
		page(w, http.StatusBadRequest, "This sign-in link is not valid", "The app is not registered here, or its redirect address does not match. Start the connection again from the app.", nil)
		return
	}
	switch {
	case q.Get("response_type") != "code":
		redirectError(w, r, redirect, q.Get("state"), "unsupported_response_type", "only response_type=code", s.Base)
		return
	case q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256":
		redirectError(w, r, redirect, q.Get("state"), "invalid_request", "PKCE with S256 is required", s.Base)
		return
	}
	id := token(16)
	s.mu.Lock()
	s.sweep()
	s.pending[id] = pendingAuth{Client: c, Redirect: redirect, State: q.Get("state"), Challenge: q.Get("code_challenge"), Expires: s.now().Add(pendingTTL)}
	s.mu.Unlock()
	consent(w, http.StatusOK, consentData{ID: id, App: c.Name, To: hostOf(redirect)})
}

func (s *Server) authorizeSubmit(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id := r.PostForm.Get("request")
	s.mu.Lock()
	s.sweep()
	p, ok := s.pending[id]
	locked := s.lockedOut()
	s.mu.Unlock()
	if !ok {
		page(w, http.StatusBadRequest, "This sign-in has expired", "Start the connection again from the app.", nil)
		return
	}
	if r.PostForm.Get("decision") == "deny" {
		s.drop(id)
		redirectError(w, r, p.Redirect, p.State, "access_denied", "the owner declined", s.Base)
		return
	}
	if locked {
		consent(w, http.StatusTooManyRequests, consentData{ID: id, App: p.Client.Name, To: hostOf(p.Redirect), Error: "Too many wrong passphrases. Wait 15 minutes and try again."})
		return
	}
	if !s.Auth.CheckPassphrase(r.PostForm.Get("passphrase")) {
		s.mu.Lock()
		s.fails = append(s.fails, s.now())
		s.mu.Unlock()
		s.Log.Warn("wrong passphrase", "app", p.Client.Name)
		consent(w, http.StatusUnauthorized, consentData{ID: id, App: p.Client.Name, To: hostOf(p.Redirect), Error: "That passphrase is not right."})
		return
	}
	s.drop(id)
	code := token(24)
	s.mu.Lock()
	s.codes[code] = authCode{ClientID: p.Client.ID, Redirect: p.Redirect, Challenge: p.Challenge, Expires: s.now().Add(codeTTL)}
	s.mu.Unlock()
	s.Log.Info("app approved", "app", p.Client.Name)
	to, _ := url.Parse(p.Redirect)
	v := to.Query()
	v.Set("code", code)
	if p.State != "" {
		v.Set("state", p.State)
	}
	v.Set("iss", s.Base)
	to.RawQuery = v.Encode()
	http.Redirect(w, r, to.String(), http.StatusFound)
}

func (s *Server) drop(id string) {
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
}

// lockedOut reports whether too many wrong passphrases came in the last
// window. Callers hold s.mu.
func (s *Server) lockedOut() bool {
	cut := s.now().Add(-failWindow)
	keep := s.fails[:0]
	for _, t := range s.fails {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	s.fails = keep
	return len(s.fails) >= maxFails
}

// sweep drops expired consent pages and codes. Callers hold s.mu.
func (s *Server) sweep() {
	now := s.now()
	for k, p := range s.pending {
		if now.After(p.Expires) {
			delete(s.pending, k)
		}
	}
	for k, c := range s.codes {
		if now.After(c.Expires) {
			delete(s.codes, k)
		}
	}
	for len(s.pending) > 500 { // a flood of consent pages
		for k := range s.pending {
			delete(s.pending, k)
			break
		}
	}
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	c, ok := s.client(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="relay-memory"`)
		oauthError(w, http.StatusUnauthorized, "invalid_client", "unknown client or wrong secret")
		return
	}
	var (
		out Issued
		err error
	)
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		if err = s.trade(r, c); err == nil {
			out, err = s.Auth.Issue(c)
		}
	case "refresh_token":
		out, err = s.Auth.Refresh(r.PostForm.Get("refresh_token"), c)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token")
		return
	}
	if err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_grant", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": out.Access, "token_type": "Bearer", "expires_in": int(out.Expires.Seconds()),
		"refresh_token": out.Refresh, "scope": scope,
	})
}

// trade checks an authorization code: issued to this client, for this
// redirect, unexpired, and the PKCE verifier hashes to its challenge. A code
// is used up whether or not the trade succeeds.
func (s *Server) trade(r *http.Request, c Client) error {
	code := r.PostForm.Get("code")
	s.mu.Lock()
	ac, ok := s.codes[code]
	delete(s.codes, code)
	s.mu.Unlock()
	switch {
	case !ok || s.now().After(ac.Expires):
		return errors.New("code is not valid or has expired")
	case ac.ClientID != c.ID:
		return errors.New("code was issued to another client")
	case r.PostForm.Get("redirect_uri") != "" && r.PostForm.Get("redirect_uri") != ac.Redirect:
		return errors.New("redirect_uri does not match")
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != ac.Challenge {
		return errors.New("code_verifier does not match the challenge")
	}
	return nil
}

// client finds the calling client from Basic auth or the form, and checks
// its secret when it has one.
func (s *Server) client(r *http.Request) (Client, bool) {
	id, secret, basic := r.BasicAuth()
	if basic {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	c, ok := s.Auth.Client(id)
	return c, ok && c.ClientSecretOK(secret)
}

func (s *Server) home(w http.ResponseWriter, _ *http.Request) {
	page(w, http.StatusOK, "Relay memory", "This server holds one shared memory for your assistants. Add it as a custom connector with this address:", []string{s.Base + "/mcp"})
}

// logged notes each request without its query (which can hold a code).
func (s *Server) logged(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		start := time.Now()
		h.ServeHTTP(rec, r)
		s.Log.Debug("request", "method", r.Method, "path", r.URL.Path, "status", rec.code, "ms", time.Since(start).Milliseconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func limitBody(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, code int, kind, desc string) {
	writeJSON(w, code, map[string]string{"error": kind, "error_description": desc})
}

func redirectError(w http.ResponseWriter, r *http.Request, redirect, state, kind, desc, iss string) {
	to, _ := url.Parse(redirect)
	v := to.Query()
	v.Set("error", kind)
	v.Set("error_description", desc)
	if state != "" {
		v.Set("state", state)
	}
	v.Set("iss", iss)
	to.RawQuery = v.Encode()
	http.Redirect(w, r, to.String(), http.StatusFound)
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return clip(raw, 60)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

type consentData struct {
	ID, App, To, Error string
}

var consentTmpl = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Connect {{.App}} to your memory</title><style>` + pageCSS + `</style></head>
<body><main>
<h1>Connect {{.App}}?</h1>
<p><b>{{.App}}</b> wants to read and add to your Relay memory. After you approve, it is sent to <b>{{.To}}</b>.</p>
<p class="small">Only approve if you started this connection from that app just now.</p>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
<form method="post" action="/authorize">
<input type="hidden" name="request" value="{{.ID}}">
<label for="p">Your memory passphrase</label>
<input id="p" name="passphrase" type="password" autocomplete="current-password" autofocus required>
<div class="row"><button name="decision" value="allow" type="submit">Allow</button>
<button name="decision" value="deny" type="submit" formnovalidate class="ghost">Deny</button></div>
</form></main></body></html>`))

var pageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title><style>` + pageCSS + `</style></head>
<body><main><h1>{{.Title}}</h1><p>{{.Body}}</p>{{range .Code}}<pre>{{.}}</pre>{{end}}</main></body></html>`))

const pageCSS = `body{font:16px/1.5 system-ui,sans-serif;background:#f6f5f2;color:#1d1d1b;margin:0}
main{max-width:30rem;margin:12vh auto;padding:2rem;background:#fff;border-radius:12px;box-shadow:0 1px 3px #0002}
h1{font-size:1.4rem;margin:0 0 1rem}label{display:block;margin:1.2rem 0 .3rem;font-weight:600}
input{width:100%;box-sizing:border-box;padding:.7rem;font-size:1rem;border:1px solid #bbb;border-radius:8px}
.row{display:flex;gap:.6rem;margin-top:1.2rem}button{flex:1;padding:.75rem;font-size:1rem;border-radius:8px;border:0;background:#1d1d1b;color:#fff;cursor:pointer}
button.ghost{background:#eee;color:#1d1d1b}.err{color:#a40000;font-weight:600}.small{color:#666;font-size:.9rem}
pre{background:#f0efea;padding:.6rem;border-radius:6px;overflow:auto}
@media (prefers-color-scheme:dark){body{background:#151514;color:#eee}main{background:#222}input{background:#151514;color:#eee;border-color:#555}button{background:#eee;color:#151514}button.ghost{background:#333;color:#eee}.small{color:#aaa}pre{background:#151514}}`

func consent(w http.ResponseWriter, code int, d consentData) {
	headers(w)
	w.WriteHeader(code)
	_ = consentTmpl.Execute(w, d)
}

func page(w http.ResponseWriter, code int, title, body string, lines []string) {
	headers(w)
	w.WriteHeader(code)
	_ = pageTmpl.Execute(w, map[string]any{"Title": title, "Body": body, "Code": lines})
}

// headers keep the consent page from being framed (clickjacking) or cached.
func headers(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' https: http://localhost:* http://127.0.0.1:*; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
}
