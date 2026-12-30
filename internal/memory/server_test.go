// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package memory

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

const testPass = "correct horse battery staple"

func newTestServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := OpenAuth(dir, testPass)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, Auth: a, Version: "test"}
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s.Base = ts.URL
	ts.Config.Handler = s.Handler()
	t.Cleanup(ts.Close)
	return ts, s
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

var requestRE = regexp.MustCompile(`name="request" value="([^"]+)"`)

// approve plays the owner in a browser: open the consent page, type the
// passphrase, and read the code from where the server sends the browser.
func approve(t *testing.T, authURL, pass string) (*http.Response, string) {
	t.Helper()
	res, err := noRedirect.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	m := requestRE.FindSubmatch(body)
	if m == nil {
		t.Fatalf("no consent form (%d): %s", res.StatusCode, body)
	}
	u, _ := url.Parse(authURL)
	res, err = noRedirect.PostForm(u.Scheme+"://"+u.Host+"/authorize", url.Values{"request": {string(m[1])}, "passphrase": {pass}, "decision": {"allow"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, string(b)
}

// TestAnAppSignsInAndSharesMemory runs the real MCP client from the SDK
// through the sign-in the apps use (discovery, dynamic registration, PKCE),
// then saves from one app and reads it from another.
func TestAnAppSignsInAndSharesMemory(t *testing.T) {
	ts, _ := newTestServer(t)
	ctx := context.Background()
	connect := func(name string) *mcp.ClientSession {
		h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
			DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
				RedirectURIs: []string{"http://localhost:7777/callback"}, ClientName: name, TokenEndpointAuthMethod: "none"}},
			RedirectURL:         "http://localhost:7777/callback",
			RequestRefreshToken: true,
			AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
				res, _ := approve(t, args.URL, testPass)
				loc, err := url.Parse(res.Header.Get("Location"))
				if err != nil || loc.Query().Get("code") == "" {
					return nil, fmt.Errorf("no code: %d %s", res.StatusCode, res.Header.Get("Location"))
				}
				q := loc.Query()
				return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		c := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, nil)
		cs, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", OAuthHandler: h}, nil)
		if err != nil {
			t.Fatalf("%s: connect: %v", name, err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return cs
	}

	chatgpt := connect("ChatGPT")
	if !strings.Contains(chatgpt.InitializeResult().Instructions, "shared by every assistant") {
		t.Error("instructions not sent")
	}
	tools, err := chatgpt.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 4 {
		t.Fatalf("tools: %v %v", tools, err)
	}
	call(t, chatgpt, "memory_save", map[string]any{"text": "Sam builds relay, a Go CLI for coding agents", "tags": []string{"relay", "#Go"}})

	claude := connect("Claude")
	var got found
	decode(t, call(t, claude, "memory_search", map[string]any{"query": "what CLI does Sam build"}), &got)
	if len(got.Memories) != 1 || got.Memories[0].Source != "ChatGPT" || got.Memories[0].Tags[1] != "go" {
		t.Fatalf("Claude did not see ChatGPT's memory: %+v", got)
	}
	id := got.Memories[0].ID
	call(t, claude, "memory_update", map[string]any{"id": id, "text": "Sam builds relay, a Go software factory for coding agents"})
	res := callRaw(t, claude, "memory_forget", map[string]any{"id": "m_nope"})
	if !res.IsError || !strings.Contains(text(res), "search first") {
		t.Errorf("forget unknown id: %+v", res)
	}
	call(t, chatgpt, "memory_forget", map[string]any{"id": id})
	decode(t, call(t, claude, "memory_search", map[string]any{}), &got)
	if got.Total != 0 {
		t.Errorf("not forgotten: %+v", got)
	}
}

func callRaw(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res := callRaw(t, cs, name, args)
	if res.IsError {
		t.Fatalf("%s: %s", name, text(res))
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func decode(t *testing.T, res *mcp.CallToolResult, v any) {
	t.Helper()
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func TestMCPNeedsAToken(t *testing.T) {
	ts, s := newTestServer(t)
	res, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized || !strings.Contains(res.Header.Get("WWW-Authenticate"), "/.well-known/oauth-protected-resource") {
		t.Fatalf("no challenge: %d %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}
	// A personal token (for a CLI) works without the sign-in.
	tok, err := s.Auth.Personal("codex")
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "codex", Version: "1"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(tok)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	var sv saved
	decode(t, call(t, cs, "memory_save", map[string]any{"text": "uses Codex on a ChatGPT plan"}), &sv)
	if sv.Memory.Source != "codex" || !sv.New {
		t.Errorf("%+v", sv)
	}
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func TestMetadata(t *testing.T) {
	ts, _ := newTestServer(t)
	var prm, asm map[string]any
	getJSON(t, ts.URL+"/.well-known/oauth-protected-resource/mcp", &prm)
	getJSON(t, ts.URL+"/.well-known/oauth-authorization-server", &asm)
	if prm["resource"] != ts.URL+"/mcp" || asm["issuer"] != ts.URL || asm["registration_endpoint"] != ts.URL+"/register" {
		t.Fatalf("%v %v", prm, asm)
	}
	res, _ := http.Get(ts.URL + "/")
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(b), ts.URL+"/mcp") {
		t.Error("home page does not show the connector address")
	}
}

func getJSON(t *testing.T, u string, v any) {
	t.Helper()
	res, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func register(t *testing.T, ts *httptest.Server, body string) (int, map[string]any) {
	t.Helper()
	res, err := http.Post(ts.URL+"/register", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestRegisterChecksRedirects(t *testing.T) {
	ts, _ := newTestServer(t)
	for body, want := range map[string]int{
		`{"redirect_uris":["https://chatgpt.com/connector_platform_oauth_redirect"],"client_name":"ChatGPT"}`: 201,
		`{"redirect_uris":["http://127.0.0.1:5000/cb"],"token_endpoint_auth_method":"none"}`:                  201,
		`{"redirect_uris":["http://evil.example/cb"]}`:                                                        400,
		`{"redirect_uris":["https://x.example/cb#frag"]}`:                                                     400,
		`{"redirect_uris":[]}`: 400,
		`{"redirect_uris":["https://x.example/cb"],"token_endpoint_auth_method":"private_key_jwt"}`: 400,
		`not json`: 400,
	} {
		if code, out := register(t, ts, body); code != want {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	_, out := register(t, ts, `{"redirect_uris":["https://chatgpt.com/cb"]}`)
	if out["client_secret"] == nil || out["client_name"] != "chatgpt.com" {
		t.Errorf("confidential client: %v", out)
	}
}

// flow registers a confidential client and returns its id, secret and an
// authorize URL with a PKCE challenge for verifier.
func flow(t *testing.T, ts *httptest.Server, verifier string) (id, secret, authURL string) {
	t.Helper()
	_, out := register(t, ts, `{"redirect_uris":["https://app.example/cb"],"client_name":"Grok"}`)
	id, secret = out["client_id"].(string), out["client_secret"].(string)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"response_type": {"code"}, "client_id": {id}, "redirect_uri": {"https://app.example/cb"},
		"state": {"s1"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	return id, secret, ts.URL + "/authorize?" + q.Encode()
}

func tokenReq(t *testing.T, ts *httptest.Server, form url.Values, basic ...string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("POST", ts.URL+"/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if len(basic) == 2 {
		req.SetBasicAuth(basic[0], basic[1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestCodeAndRefreshRules(t *testing.T) {
	ts, s := newTestServer(t)
	id, secret, authURL := flow(t, ts, "verifier-1234567890-abcdefghijklmnopqrstuvwxyz")
	res, _ := approve(t, authURL, testPass)
	loc, _ := url.Parse(res.Header.Get("Location"))
	if loc.Host != "app.example" || loc.Query().Get("state") != "s1" || loc.Query().Get("iss") != ts.URL {
		t.Fatalf("redirect: %v", loc)
	}
	code := loc.Query().Get("code")
	base := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {"https://app.example/cb"}}

	if c, out := tokenReq(t, ts, with(base, "code_verifier", "wrong"), id, secret); c != 400 || out["error"] != "invalid_grant" {
		t.Errorf("wrong verifier: %d %v", c, out)
	}
	// The code was used up by the failed attempt.
	if c, _ := tokenReq(t, ts, with(base, "code_verifier", "verifier-1234567890-abcdefghijklmnopqrstuvwxyz"), id, secret); c != 400 {
		t.Errorf("code reused: %d", c)
	}

	_, _, authURL = flow(t, ts, "v2-verifier-1234567890-abcdefghijklmnopqrstuvwxyz")
	// The second flow registered a new client: use its id from the URL.
	u, _ := url.Parse(authURL)
	id2 := u.Query().Get("client_id")
	res, _ = approve(t, authURL, testPass)
	loc, _ = url.Parse(res.Header.Get("Location"))
	form := url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "code_verifier": {"v2-verifier-1234567890-abcdefghijklmnopqrstuvwxyz"}}
	if c, _ := tokenReq(t, ts, with(form, "client_id", id2)); c != 401 {
		t.Errorf("confidential client without its secret: %d", c)
	}
	s.mu.Lock()
	s.codes["again"] = s.codes[loc.Query().Get("code")]
	s.mu.Unlock()
	if c, _ := tokenReq(t, ts, with(form, "code", "again"), id, secret); c != 400 {
		t.Errorf("another client's code: %d", c)
	}
	c2, _ := s.Auth.Client(id2)
	iss, err := s.Auth.Issue(c2)
	if err != nil {
		t.Fatal(err)
	}
	rf := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {iss.Refresh}}
	if c, out := tokenReq(t, ts, rf, id2, "bad"); c != 401 {
		t.Errorf("bad secret: %d %v", c, out)
	}
}

func with(v url.Values, k, val string) url.Values {
	out := url.Values{}
	for kk, vv := range v {
		out[kk] = vv
	}
	out.Set(k, val)
	return out
}

func TestRefreshRotates(t *testing.T) {
	ts, s := newTestServer(t)
	_, out := register(t, ts, `{"redirect_uris":["https://app.example/cb"],"token_endpoint_auth_method":"none","client_name":"Gemini"}`)
	c, _ := s.Auth.Client(out["client_id"].(string))
	iss, _ := s.Auth.Issue(c)
	rf := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {iss.Refresh}, "client_id": {c.ID}}
	code, next := tokenReq(t, ts, rf)
	if code != 200 || next["access_token"] == "" || next["refresh_token"] == iss.Refresh {
		t.Fatalf("refresh: %d %v", code, next)
	}
	if code, _ := tokenReq(t, ts, rf); code != 400 {
		t.Errorf("old refresh token still works: %d", code)
	}
	if _, _, ok := s.Auth.Verify(iss.Refresh); ok {
		t.Error("a refresh token works as an access token")
	}
	if code, _ := tokenReq(t, ts, url.Values{"grant_type": {"password"}, "client_id": {c.ID}}); code != 400 {
		t.Errorf("password grant: %d", code)
	}
}

func TestConsentRules(t *testing.T) {
	ts, s := newTestServer(t)
	id, _, authURL := flow(t, ts, "verifier-1234567890-abcdefghijklmnopqrstuvwxyz")

	// An unregistered redirect is refused without redirecting anywhere.
	bad := strings.Replace(authURL, url.QueryEscape("https://app.example/cb"), url.QueryEscape("https://evil.example/cb"), 1)
	res, _ := noRedirect.Get(bad)
	if res.StatusCode != 400 || res.Header.Get("Location") != "" {
		t.Errorf("bad redirect: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	// No PKCE: an error sent back to the app.
	res, _ = noRedirect.Get(ts.URL + "/authorize?response_type=code&state=x&client_id=" + id)
	if res.StatusCode != 302 || !strings.Contains(res.Header.Get("Location"), "error=invalid_request") {
		t.Errorf("no PKCE: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res, _ = noRedirect.Get(strings.Replace(authURL, "response_type=code", "response_type=token", 1))
	if !strings.Contains(res.Header.Get("Location"), "unsupported_response_type") {
		t.Errorf("implicit flow: %q", res.Header.Get("Location"))
	}
	if res, _ := noRedirect.PostForm(ts.URL+"/authorize", url.Values{"request": {"gone"}, "passphrase": {testPass}}); res.StatusCode != 400 {
		t.Errorf("unknown request: %d", res.StatusCode)
	}

	// Wrong passphrases lock sign-in for a while.
	for i := range maxFails {
		res, body := approve(t, authURL, "wrong")
		if res.StatusCode != 401 || !strings.Contains(body, "not right") {
			t.Fatalf("wrong %d: %d", i, res.StatusCode)
		}
	}
	if res, body := approve(t, authURL, testPass); res.StatusCode != 429 || !strings.Contains(body, "15 minutes") {
		t.Errorf("not locked: %d", res.StatusCode)
	}
	s.mu.Lock()
	s.now = func() time.Time { return time.Now().Add(failWindow + time.Minute) }
	s.mu.Unlock()
	if res, _ := approve(t, authURL, testPass); res.StatusCode != 302 {
		t.Errorf("still locked after the window: %d", res.StatusCode)
	}

	// Deny sends the app an error.
	page, _ := noRedirect.Get(authURL)
	b, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.Header.Get("X-Frame-Options") != "DENY" || !strings.Contains(string(b), "Grok") || !strings.Contains(string(b), "app.example") {
		t.Error("consent page does not name the app and its address, or can be framed")
	}
	reqID := requestRE.FindSubmatch(b)[1]
	res, _ = noRedirect.PostForm(ts.URL+"/authorize", url.Values{"request": {string(reqID)}, "decision": {"deny"}})
	if !strings.Contains(res.Header.Get("Location"), "error=access_denied") {
		t.Errorf("deny: %q", res.Header.Get("Location"))
	}
}
