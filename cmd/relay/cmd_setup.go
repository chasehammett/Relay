// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/models"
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
	_ = fs.Parse(args)

	if *list {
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
