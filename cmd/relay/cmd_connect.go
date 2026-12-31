// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay connect: sign relay in to model providers. Plans (ChatGPT through
// Codex, Claude through Claude Code) sign in with their own CLI; API keys
// (OpenAI, Anthropic, Gemini, xAI Grok, OpenRouter) are checked against the
// provider and saved in ~/.relay/keys.json, readable only by you; AWS
// Bedrock signs in with the AWS CLI.

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"github.com/chasehammett/relay/internal/connect"
	"github.com/chasehammett/relay/internal/keys"
	"github.com/chasehammett/relay/internal/subscription"
)

const connectUsage = `relay connect: sign in to model providers

  relay connect                                   every provider and whether relay can use it
  relay connect PROVIDER                          sign in, or paste an API key (checked before it is saved)
  relay connect PROVIDER -key-stdin               read the key from standard input
  relay connect PROVIDER -models                  the models a connected key can use
  relay connect PROVIDER -use MODEL -c relay.json [-roles worker,verifier] [-as NAME]
                                                  add an agent for that model
  relay connect rm PROVIDER                       forget a key saved with relay

Providers: codex (ChatGPT plan), claude (Claude plan), openai, anthropic,
gemini, xai (Grok), openrouter, aws (Bedrock).

Keys are saved in $RELAY_KEYS_FILE, else ~/.relay/keys.json (mode 0600),
never in relay.json. A key in your environment wins over a saved one.
`

// Hooks for tests: the terminal, and running a sign-in command.
var (
	stdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	readSecret      = func() (string, error) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		return string(b), err
	}
	runAttached = func(ctx context.Context, cmd []string) error {
		c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
		return c.Run()
	}
)

func cmdConnect(ctx context.Context, args []string) error {
	return cmdConnectIO(ctx, args, os.Stdin, os.Stdout)
}

func cmdConnectIO(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return connectList(ctx, out)
	}
	switch args[0] {
	case "-h", "help", "--help":
		fmt.Fprint(out, connectUsage)
		return nil
	case "ls", "list":
		return connectList(ctx, out)
	case "rm":
		if len(args) != 2 {
			return errors.New("usage: relay connect rm PROVIDER")
		}
		p, err := connect.Find(args[1])
		if err != nil {
			return err
		}
		if err := connect.Forget(p); err != nil {
			return err
		}
		fmt.Fprintf(out, "forgot the %s saved with relay\n", p.KeyEnv)
		if keys.Source(p.KeyEnv) == "environment" {
			fmt.Fprintf(out, "%s is still set in your environment\n", p.KeyEnv)
		}
		return nil
	}
	p, err := connect.Find(args[0])
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("connect "+p.ID, flag.ContinueOnError)
	fs.SetOutput(out)
	keyStdin := fs.Bool("key-stdin", false, "read the API key from standard input")
	list := fs.Bool("models", false, "list the models this key can use")
	use := fs.String("use", "", "add an agent for this model to the config")
	cfg := fs.String("c", "relay.json", "config to add the agent to (with -use)")
	as := fs.String("as", "", "the agent's name (with -use); default "+connect.AgentName(p))
	roles := fs.String("roles", "", "roles to give the agent (with -use): planner, worker, escalation, verifier, or all")
	replace := fs.Bool("replace", false, "replace an agent of that name (with -use)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch {
	case *list:
		models, err := connect.Models(ctx, p, "")
		if err != nil {
			return err
		}
		fmt.Fprintln(out, strings.Join(models, "\n"))
		return nil
	case *use != "":
		return connectUse(ctx, p, *use, *cfg, *as, *roles, *replace, out)
	case p.Kind == connect.KindKey:
		return connectKey(ctx, p, *keyStdin, in, out)
	}
	return connectSignIn(ctx, p, out)
}

func connectList(ctx context.Context, out io.Writer) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PROVIDER\tNAME\tBILLS\tSTATE")
	for _, s := range connect.List(ctx) {
		state := "not connected: " + s.Detail
		if s.Connected {
			state = "connected: " + s.Detail
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.ID, s.Name, s.Bills, state)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(out, "\nConnect one with relay connect PROVIDER.")
	return nil
}

func connectKey(ctx context.Context, p connect.Provider, fromStdin bool, in io.Reader, out io.Writer) error {
	var key string
	switch {
	case fromStdin:
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("reading the key: %w", err)
		}
		key = line
	case stdinIsTerminal():
		fmt.Fprintf(out, "Make a key at %s\nPaste your %s key (it stays hidden): ", p.KeyURL, p.Name)
		s, err := readSecret()
		fmt.Fprintln(out)
		if err != nil {
			return err
		}
		key = s
	default:
		return fmt.Errorf("pipe the key in with relay connect %s -key-stdin", p.ID)
	}
	models, err := connect.SaveKey(ctx, p, key)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "connected %s: the key works and is saved with relay (%d models)\n", p.Name, len(models))
	if keys.Source(p.KeyEnv) == "environment" {
		fmt.Fprintf(out, "note: %s in your environment still wins over the saved key\n", p.KeyEnv)
	}
	fmt.Fprintf(out, "add an agent: relay connect %s -use MODEL -c relay.json (relay connect %s -models lists them)\n", p.ID, p.ID)
	return nil
}

func connectSignIn(ctx context.Context, p connect.Provider, out io.Writer) error {
	if s := connect.Check(ctx, p); s.Connected {
		fmt.Fprintf(out, "%s is already connected: %s\n", p.Name, s.Detail)
		return nil
	}
	cmd, err := connect.LoginCommand(p)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "running %s\n", strings.Join(cmd, " "))
	if err := runAttached(ctx, cmd); err != nil {
		return fmt.Errorf("sign-in did not finish: %w", err)
	}
	s := connect.Check(ctx, p)
	if !s.Connected {
		if connect.NeedsTerminal(cmd) {
			return fmt.Errorf("now run aws sso login, then relay connect %s again", p.ID)
		}
		return fmt.Errorf("still not connected: %s", s.Detail)
	}
	fmt.Fprintf(out, "connected %s: %s\nadd an agent: relay connect %s -use %s -c relay.json\n", p.Name, s.Detail, p.ID, orModel(p))
	return nil
}

func orModel(p connect.Provider) string {
	if p.Model != "" {
		return p.Model
	}
	return "MODEL"
}

func connectUse(ctx context.Context, p connect.Provider, model, cfg, as, roles string, replace bool, out io.Writer) error {
	spec, err := connect.Agent(ctx, p, model)
	if err != nil {
		return err
	}
	name := as
	if name == "" {
		name = connect.AgentName(p)
	}
	assigned, err := subscription.AddAgent(cfg, name, spec, roleList(roles), replace)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "added agent %s (%s) to %s", name, model, cfg)
	if len(assigned) > 0 {
		fmt.Fprintf(out, " (roles: %s)", strings.Join(assigned, ", "))
	}
	fmt.Fprintf(out, "\nrelay asks you to trust the changed config on the next run: relay trust -c %s\n", cfg)
	return nil
}
