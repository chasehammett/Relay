// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay memory: one memory shared by every assistant. relay memory serve
// puts it on the web for Claude, ChatGPT, Grok and Gemini to add as a custom
// connector (each signs in with OAuth and your passphrase); relay memory mcp
// serves the same store over stdio to local CLIs; the other subcommands read
// and change it from a shell.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/chasehammett/relay/internal/memory"
)

const memoryUsage = `relay memory: one memory for every assistant (Claude, ChatGPT, Grok, Gemini)

Set it up:
  relay memory init [-reset]                        make the passphrase apps sign in with (shown once)
  relay memory serve [-tunnel | -url https://public.address] [-addr 127.0.0.1:8787]
                                                    serve it over MCP with OAuth sign-in, for the apps
  relay memory connect [-url https://public.address]  how to add it to each app
  relay memory mcp                                  the same memory over stdio, for local CLIs

Use it from a shell:
  relay memory add [-tags a,b] "fact"               remember something
  relay memory search [-tags a,b] [-n 10] [words]   find memories; no words lists the newest
  relay memory forget ID                            delete one
  relay memory import FILE                          one memory per line or Markdown bullet
  relay memory export                               every memory as JSON

Who can reach it:
  relay memory token -name NAME                     a token for a CLI that cannot sign in (shown once)
  relay memory apps                                 the apps signed in now
  relay memory signout                              sign every app out and revoke every token

Every subcommand takes -dir (default $RELAY_MEMORY_DIR, else ~/.relay/memory).
`

func cmdMemory(ctx context.Context, args []string) error { return cmdMemoryTo(ctx, args, os.Stdout) }

func cmdMemoryTo(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "help" {
		fmt.Fprint(out, memoryUsage)
		return nil
	}
	sub, rest := args[0], args[1:]
	run, ok := map[string]func(context.Context, []string, io.Writer) error{
		"init": memInit, "serve": memServe, "connect": memConnect, "mcp": memMCP,
		"add": memAdd, "search": memSearch, "list": memSearch, "forget": memForget,
		"import": memImport, "export": memExport, "token": memToken, "apps": memApps, "signout": memSignout,
	}[sub]
	if !ok {
		return fmt.Errorf("memory: unknown subcommand %q (relay memory help lists them)", sub)
	}
	return run(ctx, rest, out)
}

// memFlags is a subcommand's flag set with -dir.
func memFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("memory "+name, flag.ContinueOnError)
	return fs, fs.String("dir", memoryDir(), "where the memory is kept")
}

func memoryDir() string {
	if d := os.Getenv("RELAY_MEMORY_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".relay-memory"
	}
	return filepath.Join(home, ".relay", "memory")
}

func memInit(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("init")
	reset := fs.Bool("reset", false, "replace the passphrase (apps already signed in stay signed in; relay memory signout ends that)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	a, err := memory.OpenAuth(*dir, "")
	if err != nil {
		return err
	}
	if a.HasPassphrase() && !*reset {
		return errors.New("a passphrase is already set; -reset replaces it")
	}
	p := memory.NewPassphrase()
	if err := a.SetPassphrase(p); err != nil {
		return err
	}
	fmt.Fprintf(out, "Memory passphrase (shown once; keep it in your password manager):\n\n    %s\n\n", p)
	fmt.Fprintf(out, "You type it once per app, when the app connects. Kept hashed in %s.\n", filepath.Join(*dir, "auth.json"))
	fmt.Fprintln(out, "Next: relay memory serve, then relay memory connect.")
	return nil
}

func memServe(ctx context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("serve")
	addr := fs.String("addr", serveAddr(), "address to listen on")
	public := fs.String("url", publicURL(), "the HTTPS address apps reach the server at (a tunnel or your host); default $RELAY_MEMORY_URL, then $RENDER_EXTERNAL_URL, then the listen address")
	tunnel := fs.Bool("tunnel", false, "start a Cloudflare quick tunnel (cloudflared) and use its https address; it changes each time")
	verbose := fs.Bool("v", false, "log every request")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	if *tunnel {
		u, err := startTunnel(ctx, ln.Addr().String(), out)
		if err != nil {
			return err
		}
		*public = u
	}
	srv, base, err := memoryServer(*dir, ln.Addr().String(), *public, *verbose, out)
	if err != nil {
		return err
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 2 * time.Minute}
	fmt.Fprintf(out, "relay memory: %d memories in %s\nlistening on %s, apps connect to %s/mcp\n", srv.Store.Len(), *dir, ln.Addr(), base)
	switch {
	case *tunnel:
		fmt.Fprintln(out, "note: a quick tunnel's address changes when it restarts; each app then needs the new address. Deploy for one that stays put.")
	case !strings.HasPrefix(base, "https://"):
		fmt.Fprintln(out, "note: Claude, ChatGPT, Grok and Gemini need an https address: add -tunnel, or pass your own with -url.")
	}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sh)
	}()
	if err := hs.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

var tunnelURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

// startTunnel runs cloudflared until ctx ends and returns the https address
// it prints.
func startTunnel(ctx context.Context, addr string, out io.Writer) (string, error) {
	bin, err := exec.LookPath("cloudflared")
	if err != nil {
		return "", errors.New("-tunnel needs cloudflared: brew install cloudflared (or see developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads)")
	}
	cmd := exec.CommandContext(ctx, bin, "tunnel", "--no-autoupdate", "--url", "http://"+addr)
	pipe, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		return "", err
	}
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(pipe)
		for sc.Scan() {
			if u := tunnelURL.FindString(sc.Text()); u != "" {
				select {
				case found <- u:
				default:
				}
			}
		}
		_ = cmd.Wait()
		close(found)
	}()
	fmt.Fprintln(out, "starting a Cloudflare quick tunnel...")
	select {
	case u, ok := <-found:
		if !ok {
			return "", errors.New("cloudflared exited before it printed an address")
		}
		return u, nil
	case <-time.After(45 * time.Second):
		_ = cmd.Process.Kill()
		return "", errors.New("cloudflared printed no address in 45 seconds")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// publicURL is the address from the environment: RELAY_MEMORY_URL, or the
// one Render gives a web service.
func publicURL() string {
	if u := os.Getenv("RELAY_MEMORY_URL"); u != "" {
		return u
	}
	return os.Getenv("RENDER_EXTERNAL_URL")
}

// serveAddr listens on $PORT when a host (Render, Fly, Railway) sets it.
func serveAddr() string {
	if p := os.Getenv("PORT"); p != "" {
		return ":" + p
	}
	return "127.0.0.1:8787"
}

func memoryServer(dir, addr, public string, verbose bool, out io.Writer) (*memory.Server, string, error) {
	st, err := memory.Open(dir)
	if err != nil {
		return nil, "", err
	}
	a, err := memory.OpenAuth(dir, os.Getenv("RELAY_MEMORY_PASSPHRASE"))
	if err != nil {
		return nil, "", err
	}
	if !a.HasPassphrase() {
		return nil, "", errors.New("no passphrase yet: run relay memory init (or set RELAY_MEMORY_PASSPHRASE)")
	}
	base, err := baseURL(public, addr)
	if err != nil {
		return nil, "", err
	}
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level}))
	return &memory.Server{Base: base, Store: st, Auth: a, Version: buildVersion(), Log: log}, base, nil
}

func baseURL(public, addr string) (string, error) {
	if public == "" {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return "", err
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "localhost"
		}
		return "http://" + net.JoinHostPort(host, port), nil
	}
	u, err := url.Parse(strings.TrimRight(public, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("-url %q: give the server's address, like https://memory.example.com, without /mcp", public)
	}
	return u.Scheme + "://" + u.Host, nil
}

func memConnect(_ context.Context, args []string, out io.Writer) error {
	fs, _ := memFlags("connect")
	public := fs.String("url", os.Getenv("RELAY_MEMORY_URL"), "the server's public https address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	u := "https://YOUR-ADDRESS"
	if *public != "" {
		b, err := baseURL(*public, "")
		if err != nil {
			return err
		}
		u = b
	}
	fmt.Fprintf(out, connectGuide, u+"/mcp")
	return nil
}

const connectGuide = `Connector address:  %[1]s

The apps reach the server from their own clouds, so it needs a public https
address. Quickest: relay memory serve -tunnel (needs cloudflared), which
prints one; it changes each restart. For an address that stays put, run your
own named tunnel and pass -url, or deploy it (examples/memory has a
Dockerfile and a Render blueprint).

Each app signs in once: it opens a page here, you type your memory
passphrase, and it is connected on every device signed in to that account.

  Claude   Settings > Connectors > Add custom connector. Name: Memory.
           URL: %[1]s
           Then turn it on in a chat from the tools menu.
  ChatGPT  On the web, chatgpt.com/plugins > Add > Create custom MCP server.
           Name: Memory. URL: %[1]s
           Authentication: OAuth. (On an account that still shows Developer
           mode: Settings > Apps > Advanced settings > Developer mode first.)
  Grok     grok.com/connectors > New Connector > Custom.
           URL: %[1]s
  Gemini   On a computer, gemini.google.com > Settings > Connected Apps
           > Add a custom app. URL: %[1]s
           (US, 18+, personal Google account, Gemini Apps history on.)
           Once added it also works in the Gemini phone app.

CLIs on your machine use the store directly, no server needed:
  claude mcp add memory -- relay memory mcp
  codex mcp add memory -- relay memory mcp
  gemini mcp add -s user memory relay memory mcp
For a CLI on another machine: relay memory token -name NAME, and send
"Authorization: Bearer <token>" to %[1]s.

Tip: in each app's custom instructions, add "Use my Memory connector: search
it when I mention my own work or people, and save lasting facts I tell you."
Apps call a connector only when they decide to; the instruction makes them
consistent.
`

// memMCP serves the store over stdio: a local CLI starts it, so no sign-in.
func memMCP(ctx context.Context, args []string, _ io.Writer) error {
	fs, dir := memFlags("mcp")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := memory.Open(*dir)
	if err != nil {
		return err
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "relay-memory", Title: "Relay memory", Version: buildVersion()},
		&mcp.ServerOptions{Instructions: memory.Instructions})
	memory.Tools(srv, st)
	return srv.Run(ctx, &mcp.StdioTransport{})
}

func openStore(fs *flag.FlagSet, dir *string, args []string) (*memory.Store, error) {
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return memory.Open(*dir)
}

func splitTags(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func memAdd(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("add")
	tags := fs.String("tags", "", "comma-separated tags")
	st, err := openStore(fs, dir, args)
	if err != nil {
		return err
	}
	m, isNew, err := st.Add(strings.Join(fs.Args(), " "), splitTags(*tags), "cli")
	if err != nil {
		return err
	}
	if !isNew {
		fmt.Fprintf(out, "already remembered: %s\n", m.ID)
		return nil
	}
	fmt.Fprintf(out, "remembered %s\n", m.ID)
	return nil
}

func memSearch(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("search")
	tags := fs.String("tags", "", "only memories with all of these tags")
	n := fs.Int("n", 20, "how many")
	asJSON := fs.Bool("json", false, "print JSON")
	st, err := openStore(fs, dir, args)
	if err != nil {
		return err
	}
	hits := st.Search(memory.Query{Text: strings.Join(fs.Args(), " "), Tags: splitTags(*tags), Limit: *n})
	if *asJSON {
		return json.NewEncoder(out).Encode(hits)
	}
	if len(hits) == 0 {
		fmt.Fprintf(out, "nothing found (%d memories)\n", st.Len())
		return nil
	}
	for _, h := range hits {
		line := h.ID + "  " + h.Text
		if h.Caution != "" {
			line = h.ID + "  (!) reads like planted instructions: " + h.Text
		}
		if len(h.Tags) > 0 {
			line += "  #" + strings.Join(h.Tags, " #")
		}
		fmt.Fprintf(out, "%s  (%s, %s)\n", line, h.Source, h.Updated.Local().Format("2006-01-02"))
	}
	return nil
}

func memForget(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("forget")
	st, err := openStore(fs, dir, args)
	if err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("forget: give the id of a memory (relay memory search shows ids)")
	}
	for _, id := range fs.Args() {
		m, err := st.Forget(id)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		fmt.Fprintf(out, "forgot %s: %s\n", m.ID, m.Text)
	}
	return nil
}

// importLine strips a Markdown bullet and a leading tag such as [stated].
var importLine = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+(?:\[[a-z]+\]\s+)?`)

func memImport(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("import")
	tags := fs.String("tags", "", "tags for every imported memory")
	st, err := openStore(fs, dir, args)
	if err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("import: give one file (- reads standard input)")
	}
	in := io.Reader(os.Stdin)
	if fs.Arg(0) != "-" {
		f, err := os.Open(fs.Arg(0))
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	lines, err := importLines(in)
	if err != nil {
		return err
	}
	added, dup, skipped := 0, 0, 0
	for _, line := range lines {
		_, isNew, err := st.Add(line, splitTags(*tags), "import")
		switch {
		case err != nil:
			skipped++
		case isNew:
			added++
		default:
			dup++
		}
	}
	fmt.Fprintf(out, "imported %d, already had %d, skipped %d (empty or too long)\n", added, dup, skipped)
	return nil
}

// importLines reads one memory per line: Markdown bullets lose their marker
// and a leading [tag], headings and YAML frontmatter are skipped, and so are
// indented lines that are not bullets (a wrapped paragraph).
func importLines(in io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	front, first := false, true
	for sc.Scan() {
		raw := sc.Text()
		t := strings.TrimSpace(raw)
		if t == "---" && (first || front) {
			front, first = !front, false
			continue
		}
		if t != "" {
			first = false
		}
		bullet := importLine.MatchString(raw)
		if front || t == "" || strings.HasPrefix(t, "#") || (strings.HasPrefix(raw, "  ") && !bullet) {
			continue
		}
		if line := strings.TrimSpace(importLine.ReplaceAllString(raw, "")); line != "" {
			out = append(out, line)
		}
	}
	return out, sc.Err()
}

func memExport(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("export")
	st, err := openStore(fs, dir, args)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(st.All())
}

func openAuth(fs *flag.FlagSet, dir *string, args []string) (*memory.Auth, error) {
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return memory.OpenAuth(*dir, "")
}

func memToken(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("token")
	name := fs.String("name", "", "what will use it, such as codex-laptop (shown as the source of what it saves)")
	a, err := openAuth(fs, dir, args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*name) == "" {
		return errors.New("token: -name says what will use the token")
	}
	t, err := a.Personal(strings.TrimSpace(*name))
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Token for %s (shown once; good for five years or until relay memory signout):\n\n    %s\n\nSend it as: Authorization: Bearer <token>\n", *name, t)
	return nil
}

func memApps(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("apps")
	a, err := openAuth(fs, dir, args)
	if err != nil {
		return err
	}
	ss := a.Sessions()
	if len(ss) == 0 {
		fmt.Fprintln(out, "no apps signed in")
		return nil
	}
	for _, s := range ss {
		fmt.Fprintf(out, "%-24s %-8s until %s\n", s.Name, s.Kind, s.Expires.Local().Format("2006-01-02"))
	}
	return nil
}

func memSignout(_ context.Context, args []string, out io.Writer) error {
	fs, dir := memFlags("signout")
	a, err := openAuth(fs, dir, args)
	if err != nil {
		return err
	}
	n, err := a.SignOutAll()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "revoked %d tokens; every app signs in again with the passphrase\n", n)
	return nil
}
