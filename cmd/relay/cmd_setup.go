// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/models"
	"github.com/chasehammett/relay/internal/subscription"
	"github.com/chasehammett/relay/internal/trust"
	"github.com/chasehammett/relay/internal/workspace"
)

func cmdSetup(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	cfgPath := fs.String("c", "relay.json", "config to add the agents to")
	dir := fs.String("C", ".", "repository (serving files go in .relay/serve)")
	backend := fs.String("backend", "", "vllm or ollama (default: vllm with an NVIDIA GPU and Docker, else ollama)")
	small := fs.String("small", "", "catalog id for cheap stations and first builds")
	big := fs.String("big", "", "catalog id for reviews and reworks")
	host := fs.String("host", "", "host the model servers are reached at (default localhost)")
	write := fs.Bool("write", false, "write the files and merge the agents into the config")
	list := fs.Bool("list", false, "list the model catalog")
	replace := fs.Bool("replace", false, "replace existing agents with the same names")
	cli := fs.String("cli", "", "codex or claude: add that CLI, signed in with your ChatGPT or Claude plan, as an agent")
	model := fs.String("model", "", "with -cli: the model (codex default "+subscription.DefaultCodexModel+")")
	roles := fs.String("roles", "", "with -cli: roles to give it, comma-separated, or all (planner, worker, verifier)")
	skill := fs.Bool("skill", false, "with -cli codex: also install the skill that teaches Codex to drive relay")
	_ = fs.Parse(args)

	if *skill || *cli != "" {
		return setupSubscription(ctx, *skill, *cfgPath, *cli, *model, *roles, *replace)
	}

	if *list {
		return listCatalog()
	}
	hw := models.Detect(ctx, nil)
	fmt.Println("machine:", hw.Describe())
	p, err := models.Choose(hw, models.Options{Backend: *backend, Small: *small, Big: *big, Host: *host})
	if err != nil {
		return err
	}
	fmt.Printf("\nbackend: %s\n", p.Backend)
	for _, s := range p.Servers {
		fmt.Printf("  agent %-12s %s at %s, %d slots\n", s.Agent, s.Model.Name, s.BaseURL, s.Slots)
	}
	fmt.Printf("  cheap stations and first builds: %s; reviews and reworks: %s\n", p.Small, p.Big)
	for _, n := range p.Notes {
		fmt.Println("  note:", n)
	}
	if !*write {
		fmt.Println("\nnothing written; run again with -write to add these agents and write the serving files.")
		return nil
	}
	root, err := workspace.Root(ctx, *dir)
	if err != nil {
		root = *dir
	}
	wrote, err := models.Apply(p, root, *cfgPath, factory.DefaultBlueprint, *replace)
	if err != nil {
		return err
	}
	fmt.Println()
	for _, w := range wrote {
		fmt.Println("wrote", w)
	}
	fmt.Println("\nstart serving:")
	for _, c := range p.Commands {
		fmt.Println("  " + c)
	}
	fmt.Println("then: relay doctor, and relay serve")
	return nil
}

// setupCLI adds a CLI signed in with a monthly plan as an agent: work on it
// is paid by the plan, not per token.
func setupCLI(ctx context.Context, cfgPath, name, model, roleList string, replace bool) error {
	spec, err := subscription.Agent(ctx, name, model)
	if err != nil {
		return err
	}
	var roles []string
	switch roleList {
	case "":
	case "all":
		roles = subscription.Roles
	default:
		for _, r := range strings.Split(roleList, ",") {
			roles = append(roles, strings.TrimSpace(r))
		}
	}
	// Re-trust only a config that was trusted (or new): trusting an edited
	// one would also approve commands nobody has looked at.
	wasTrusted := true
	if before, err := config.Load(cfgPath); err == nil {
		wasTrusted, _ = trust.Trusted(cfgPath, before)
	}
	id, roles, err := subscription.AddToConfig(cfgPath, name, spec, roles, replace)
	if err != nil {
		return err
	}
	if wasTrusted {
		if err := trust.Record(cfgPath); err != nil {
			return err
		}
	} else {
		fmt.Printf("%s was not trusted before; review it with relay trust -c %s\n", cfgPath, cfgPath)
	}
	fmt.Printf("added agent %s to %s (%s)\n", id, cfgPath, strings.Join(spec.Command, " "))
	if len(roles) > 0 {
		fmt.Printf("roles: %s use %s\n", strings.Join(roles, ", "), id)
	} else {
		fmt.Printf("give it roles with -roles all, or in the panel; e.g. \"roles\": {\"worker\": %q}\n", id)
	}
	fmt.Println("it runs one call at a time; when your plan's limit is reached its calls fail until the limit resets")
	return nil
}

// setupSubscription installs the Codex skill and/or adds a plan-signed-in CLI.
func setupSubscription(ctx context.Context, skill bool, cfgPath, cli, model, roles string, replace bool) error {
	if skill {
		path, err := subscription.InstallCodexSkill()
		if err != nil {
			return err
		}
		fmt.Println("installed the relay skill for Codex:", path, "(restart Codex to load it)")
	}
	if cli == "" {
		return nil
	}
	return setupCLI(ctx, cfgPath, cli, model, roles, replace)
}

// listCatalog prints the open-weight models relay setup can serve.
func listCatalog() error {
	tw := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tMODEL\tOLLAMA\tVLLM VRAM\tLICENSE")
	for _, m := range models.Catalog {
		ol, vl := "-", "-"
		if m.OllamaTag != "" {
			ol = fmt.Sprintf("%s (%d GB)", m.OllamaTag, m.OllamaMemGiB)
		}
		if m.VLLMRepo != "" {
			vl = fmt.Sprintf("%d GB", m.VLLMMemGiB)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", m.ID, m.Name, ol, vl, m.License)
	}
	return tw.Flush()
}
