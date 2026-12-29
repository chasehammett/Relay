// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay setup:   pick open-weight models for this machine and wire them in
// relay factory: add, inspect and decide work items; run the line headless
// relay serve:   the line plus the web control panel

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/panel"
)

// openFactory loads the config, the repository and the store.
func openFactory(ctx context.Context, cfgPath, dir string) (*factory.Foreman, error) {
	return panel.Open(ctx, cfgPath, dir, os.Stderr)
}

const factoryUsage = `relay factory: work items on the line

  relay factory add [-d description] "title"     queue a work item
  relay factory ls                                every item and where it is
  relay factory show <id>                         one item's history
  relay factory approve <id> [-note text]         pass a human station
  relay factory reject <id> -note "what to fix"   send it back
  relay factory retry <id> | cancel <id>
  relay factory run [-until-idle]                 run the line without the panel
  relay factory graph [-format mermaid|dot]       draw the blueprint as a graph
  relay factory lint                              warn about blueprint shapes that are probably mistakes
  relay factory vault                             rewrite .git/relay/vault, the line as an ICM / Obsidian vault
  relay factory issues                            open issues on GitHub or GitLab
  relay factory import <number> ...               queue issues as work items
  relay factory pr <id>                           push an item's branch and open a pull or merge request
  relay factory workflows                         ready-made test, coverage, lint, scan and publish stations
  relay factory ci [write] [self-hosted]          print or write a CI file for this repository
  relay factory lessons [-stage name]             what sent work back, which stations read before they start
  relay factory garden [-min 3] [-add]            mistakes that keep sending work back; -add queues an item
                                                  to turn each into a check (factory.garden does it automatically)

Common flags: -c relay.json -C dir. While relay serve runs it owns the line;
pass -server http://127.0.0.1:7070 (or set RELAY_SERVER, and RELAY_TOKEN if
it needs one) to send these commands to it instead.
`

// factoryArgs are a factory subcommand's parsed arguments.
type factoryArgs struct {
	sub, desc, note, stage string
	pos                    []string
	idle, add              bool
	min                    int
}

// id is the single item id the command needs.
func (a factoryArgs) id() (string, error) {
	if len(a.pos) != 1 {
		return "", fmt.Errorf("relay factory %s needs one item id", a.sub)
	}
	return a.pos[0], nil
}

func cmdFactory(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Print(factoryUsage)
		return nil
	}
	a := factoryArgs{sub: args[0]}
	fs := flag.NewFlagSet("factory "+a.sub, flag.ExitOnError)
	cfgPath := fs.String("c", "relay.json", "config file")
	dir := fs.String("C", ".", "repository")
	fs.StringVar(&a.desc, "d", "", "description (add)")
	fs.StringVar(&a.note, "note", "", "note (approve, reject)")
	fs.BoolVar(&a.idle, "until-idle", false, "run: stop when nothing is queued or running")
	srv := fs.String("server", os.Getenv("RELAY_SERVER"), "send the command to a running relay serve")
	format := fs.String("format", "mermaid", "graph: mermaid or dot")
	fs.StringVar(&a.stage, "stage", "", "lessons: only those for this station")
	fs.IntVar(&a.min, "min", factory.DefaultRepeats, "garden: how many different items a mistake must send back")
	fs.BoolVar(&a.add, "add", false, "garden: queue an item for each new pattern")
	a.pos = parseInterspersed(fs, args[1:])

	switch a.sub {
	case "graph", "lint":
		return blueprintCommand(os.Stdout, a.sub, *cfgPath, *format)
	}
	if *srv != "" {
		return remoteFactory(*srv, a)
	}
	f, err := openFactory(ctx, *cfgPath, *dir)
	if err != nil {
		var locked *factory.LockedError
		if errors.As(err, &locked) {
			url := locked.URL
			if url == "" {
				url = "http://127.0.0.1:7070"
			}
			return fmt.Errorf("%w\nsend the command to it instead: relay factory %s -server %s <args>", err, a.sub, url)
		}
		return err
	}
	defer func() { _ = f.Store.Close() }()
	return localFactory(ctx, f, a)
}

func localFactory(ctx context.Context, f *factory.Foreman, a factoryArgs) error {
	switch a.sub {
	case "add":
		it, err := f.Add(strings.Join(a.pos, " "), a.desc)
		if err != nil {
			return err
		}
		fmt.Printf("queued %s at %s\n", it.ID, it.Stage)
		return nil
	case "ls", "list":
		return printItems(os.Stdout, f.Store.List())
	case "vault":
		if err := f.WriteVault(); err != nil {
			return err
		}
		fmt.Printf("wrote %s (open it in Obsidian, or start at AGENTS.md)\n", f.VaultDir())
		return nil
	case "issues", "import", "pr":
		return forgeCommand(ctx, f, a)
	case "workflows", "ci":
		return workflowCommand(ctx, f, a)
	case "lessons":
		return printLessons(os.Stdout, f.Store.AllLessons(), a.stage)
	case "garden":
		return gardenCommand(os.Stdout, f, a)
	case "run":
		return runLine(ctx, f, a)
	}
	actions := map[string]func(string) (*factory.Item, error){
		"show":    f.Store.Get,
		"approve": func(id string) (*factory.Item, error) { return f.Decide(id, true, a.note) },
		"reject":  func(id string) (*factory.Item, error) { return f.Decide(id, false, a.note) },
		"retry":   f.Retry,
		"cancel":  f.Cancel,
	}
	do, ok := actions[a.sub]
	if !ok {
		return fmt.Errorf("unknown factory command %q\n\n%s", a.sub, factoryUsage)
	}
	id, err := a.id()
	if err != nil {
		return err
	}
	it, err := do(id)
	if err != nil {
		return err
	}
	printItem(os.Stdout, it)
	return nil
}

// parseInterspersed parses flags wherever they appear, so
// "relay factory approve <id> -server URL" works as well as the flags-first
// order the flag package expects. A lone "--" ends flag parsing.
func parseInterspersed(fs *flag.FlagSet, args []string) []string {
	var tail []string
	for i, a := range args {
		if a == "--" {
			args, tail = args[:i], args[i+1:]
			break
		}
	}
	var pos []string
	for {
		_ = fs.Parse(args)
		rest := fs.Args()
		if len(rest) == 0 {
			return append(pos, tail...)
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// runLine runs the line from the terminal, once its config is trusted.
func runLine(ctx context.Context, f *factory.Foreman, a factoryArgs) error {
	if _, path := f.Config(); path != "" {
		if err := requireTrustPath(path); err != nil {
			return err
		}
	}
	if a.idle {
		err := f.RunUntilIdle(ctx)
		_ = printItems(os.Stdout, f.Store.List())
		return err
	}
	fmt.Fprintln(os.Stderr, "running the line; Ctrl-C to stop (work in progress is cut short and runs again next time)")
	f.Run(ctx)
	return nil
}
