// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay models: find the models on this machine and run them. A profile
// names a model file and the server that runs it; relay starts it in the
// background, checks its health and stops it, and an agent with
// "serve": "<profile>" has it started the first time a run needs it.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/localmodels"
	"github.com/chasehammett/relay/internal/subscription"
)

const modelsUsage = `relay models: find the models on this machine and run them

  relay models scan [-dir path]...                 servers answering now, model files and llama-server builds
  relay models add NAME -model file.gguf [-server llama-server] [-port 8080] [-ctx 32768] [-- server args...]
  relay models ls [-json]                          saved models and whether each is running
  relay models start NAME [-wait 5m]               run it in the background and wait until it is ready
  relay models stop NAME                           stop a server relay started
  relay models logs NAME [-n 40]                   the end of its server log
  relay models use NAME -c relay.json [-as NAME] [-roles worker,planner]
                                                   add an agent that runs this model, started when a run needs it
  relay models rm NAME                             stop it and forget it

Models live in $RELAY_MODELS_DIR, else ~/.relay/models.
`

func cmdModels(ctx context.Context, args []string) error { return cmdModelsTo(ctx, args, os.Stdout) }

func cmdModelsTo(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "help" {
		fmt.Fprint(out, modelsUsage)
		return nil
	}
	run, ok := map[string]func(context.Context, []string, io.Writer) error{
		"scan": modelsScan, "add": modelsAdd, "ls": modelsList, "list": modelsList, "start": modelsStart,
		"stop": modelsStop, "logs": modelsLogs, "use": modelsUse, "rm": modelsRemove,
	}[args[0]]
	if !ok {
		return fmt.Errorf("models: unknown subcommand %q (relay models help lists them)", args[0])
	}
	return run(ctx, args[1:], out)
}

type dirList []string

func (d *dirList) String() string     { return strings.Join(*d, ",") }
func (d *dirList) Set(v string) error { *d = append(*d, v); return nil }

func modelsScan(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("models scan", flag.ContinueOnError)
	var dirs dirList
	fs.Var(&dirs, "dir", "another folder to look in for .gguf files (repeatable)")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	f := localmodels.Open("").Scan(ctx, dirs)
	if *asJSON {
		return json.NewEncoder(out).Encode(f)
	}
	fmt.Fprintln(out, "Servers answering now:")
	if len(f.Servers) == 0 {
		fmt.Fprintln(out, "  none")
	}
	for _, s := range f.Servers {
		fmt.Fprintf(out, "  %-7s %s  %s\n", s.Kind, s.URL, strings.Join(s.Models, ", "))
	}
	fmt.Fprintln(out, "\nModel files:")
	if len(f.Files) == 0 {
		fmt.Fprintln(out, "  none in the usual folders (add one with -dir)")
	}
	for _, m := range f.Files {
		fmt.Fprintf(out, "  %6.1f GB  %s\n", float64(m.Size)/1e9, m.Path)
	}
	fmt.Fprintln(out, "\nllama-server builds:")
	if len(f.Binaries) == 0 {
		fmt.Fprintln(out, "  none found (build llama.cpp, or pass -server to relay models add)")
	}
	for _, b := range f.Binaries {
		fmt.Fprintf(out, "  %s\n", b)
	}
	if len(f.Files) > 0 && len(f.Binaries) > 0 {
		fmt.Fprintf(out, "\nSave one with:\n  relay models add NAME -model %q -server %q -port 8080\n", f.Files[0].Path, f.Binaries[0])
	}
	return nil
}

func modelsAdd(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("add: give the model a name first: relay models add NAME -model file.gguf")
	}
	name, rest := args[0], args[1:]
	var extra []string
	for i, a := range rest {
		if a == "--" {
			rest, extra = rest[:i], rest[i+1:]
			break
		}
	}
	fs := flag.NewFlagSet("models add", flag.ContinueOnError)
	model := fs.String("model", "", "the model file (.gguf)")
	server := fs.String("server", "", "the llama-server binary; default the first one relay models scan finds")
	port := fs.Int("port", 8080, "port to serve it on")
	ctxSize := fs.Int("ctx", 32768, "context size in tokens")
	alias := fs.String("alias", "", "the model id clients ask for; default the name")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	p := localmodels.Profile{Name: name, Model: abs(*model), Server: *server, Port: *port, Ctx: *ctxSize, Alias: *alias, Args: extra}
	if p.Server == "" {
		f := localmodels.Open("").Scan(ctx, nil)
		if len(f.Binaries) == 0 {
			return errors.New("add: no llama-server found; pass -server /path/to/llama-server")
		}
		p.Server = f.Binaries[0]
	}
	p.Server = abs(p.Server)
	if err := localmodels.Open("").Add(p); err != nil {
		return err
	}
	fmt.Fprintf(out, "saved %s: %s\n  runs: %s\n  start it with relay models start %s, or let relay start it: relay models use %s -c relay.json\n",
		name, p.URL()+"/v1", strings.Join(p.CommandLine(), " "), name, name)
	return nil
}

func abs(p string) string {
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

func modelsList(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("models ls", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	list, err := localmodels.Open("").List(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(list)
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "no models saved; relay models scan shows what is on this machine")
		return nil
	}
	for _, s := range list {
		line := fmt.Sprintf("%-14s %-9s %s  %s", s.Name, s.State, s.URL, filepath.Base(s.Model))
		if s.PID > 0 {
			line += fmt.Sprintf("  (pid %d, since %s)", s.PID, s.Since.Local().Format("Jan 2 15:04"))
		}
		fmt.Fprintln(out, line)
	}
	return nil
}

func modelsStart(ctx context.Context, args []string, out io.Writer) error {
	name, rest, err := nameFirst("start", args)
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("models start", flag.ContinueOnError)
	wait := fs.Duration("wait", 5*time.Minute, "how long to wait for the model to load")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	fmt.Fprintf(out, "starting %s...\n", name)
	st, err := localmodels.Open("").Start(ctx, name, *wait)
	if err != nil {
		return err
	}
	if st.State == localmodels.External {
		fmt.Fprintf(out, "%s: something relay did not start already answers at %s; relay uses it as it is\n", name, st.URL)
		return nil
	}
	fmt.Fprintf(out, "%s is ready at %s (pid %d, log %s)\n", name, st.URL, st.PID, st.Log)
	return nil
}

func modelsStop(ctx context.Context, args []string, out io.Writer) error {
	name, _, err := nameFirst("stop", args)
	if err != nil {
		return err
	}
	stopped, err := localmodels.Open("").Stop(ctx, name)
	if err != nil {
		return err
	}
	if !stopped {
		fmt.Fprintf(out, "%s was not running (relay only stops servers it started)\n", name)
		return nil
	}
	fmt.Fprintf(out, "stopped %s\n", name)
	return nil
}

func modelsLogs(_ context.Context, args []string, out io.Writer) error {
	name, rest, err := nameFirst("logs", args)
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("models logs", flag.ContinueOnError)
	n := fs.Int("n", 40, "lines")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	t, err := localmodels.Open("").Tail(name, *n)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, t)
	return nil
}

func modelsRemove(ctx context.Context, args []string, out io.Writer) error {
	name, _, err := nameFirst("rm", args)
	if err != nil {
		return err
	}
	if err := localmodels.Open("").Remove(ctx, name); err != nil {
		return err
	}
	fmt.Fprintf(out, "removed %s (its model file is untouched)\n", name)
	return nil
}

// modelsUse adds an agent that serves the model to a config.
func modelsUse(_ context.Context, args []string, out io.Writer) error {
	name, rest, err := nameFirst("use", args)
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("models use", flag.ContinueOnError)
	cfg := fs.String("c", "relay.json", "config to add the agent to")
	as := fs.String("as", "", "the agent's name; default the model's")
	roles := fs.String("roles", "", "roles to give it: planner, worker, escalation, verifier, or all (planner, worker and verifier; escalation is for a stronger model)")
	replace := fs.Bool("replace", false, "replace an agent of that name")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	p, err := localmodels.Open("").Get(name)
	if err != nil {
		return err
	}
	agentName := *as
	if agentName == "" {
		agentName = name
	}
	spec := config.AgentSpec{Type: "openai", Serve: name, AllowShell: true, ContextTokens: p.Ctx, MaxTokens: int32(localmodels.MaxTokens(p.Ctx)), MaxTurns: 80, TimeoutMinutes: 30, MaxConcurrency: 1}
	assigned, err := subscription.AddAgent(*cfg, agentName, spec, roleList(*roles), *replace)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "added agent %s to %s; it runs model %s, started when a run needs it", agentName, *cfg, name)
	if len(assigned) > 0 {
		fmt.Fprintf(out, " (roles: %s)", strings.Join(assigned, ", "))
	}
	fmt.Fprintf(out, "\nrelay asks you to trust the changed config on the next run: relay trust -c %s\n", *cfg)
	return nil
}

func roleList(s string) []string {
	if s == "" {
		return nil
	}
	if s == "all" {
		return append([]string(nil), subscription.Roles...)
	}
	return strings.Split(s, ",")
}

func nameFirst(sub string, args []string) (string, []string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", nil, fmt.Errorf("%s: give the model's name: relay models %s NAME", sub, sub)
	}
	return args[0], args[1:], nil
}
