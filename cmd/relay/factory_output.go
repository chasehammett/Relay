// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/factory"
)

// How factory commands print items, lessons, the blueprint and the gardener's
// patterns.

func printItems(w io.Writer, items []*factory.Item) error {
	tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATUS\tSTAGE\tCOST\tTITLE")
	for _, it := range items {
		title := it.Title
		switch {
		case len(it.Children) > 0:
			title += fmt.Sprintf("  (split into %d)", len(it.Children))
		case len(it.After) > 0 && it.Status == factory.Queued:
			title += "  (waits on " + strings.Join(it.After, ", ") + ")"
		}
		if it.Schedule != "" {
			title += "  [schedule " + it.Schedule + "]"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t$%.3f\t%s\n", it.ID, it.Status, it.Stage, it.CostUSD, title)
	}
	return tw.Flush()
}

func printItem(w io.Writer, it *factory.Item) {
	fmt.Fprintf(w, "%s  %s\nstatus %s at %s, cost $%.3f\n", it.ID, it.Title, it.Status, it.Stage, it.CostUSD)
	if it.Reason != "" {
		fmt.Fprintln(w, "reason:", it.Reason)
	}
	if it.Branch != "" {
		fmt.Fprintln(w, "code on:", it.Branch)
	}
	if it.Parent != "" {
		fmt.Fprintln(w, "part of:", it.Parent)
	}
	if len(it.Children) > 0 {
		fmt.Fprintln(w, "split into:", strings.Join(it.Children, ", "))
	}
	if len(it.After) > 0 {
		fmt.Fprintln(w, "starts after:", strings.Join(it.After, ", "))
	}
	if it.Schedule != "" {
		fmt.Fprintln(w, "added by schedule:", it.Schedule)
	}
	for _, h := range it.History {
		end := "running"
		if it.Status == factory.Waiting {
			end = "waiting for a decision"
		}
		if !h.Ended.IsZero() {
			end = h.Result + " in " + h.Ended.Sub(h.Started).Round(time.Second).String()
		}
		fmt.Fprintf(w, "  %-14s visit %d  %-10s %s", h.Stage, h.Visit, h.Agent, end)
		if h.Artifact != "" {
			fmt.Fprintf(w, "  (%s)", h.Artifact)
		}
		fmt.Fprintln(w)
		if s := strings.TrimSpace(h.Summary); s != "" && h.Result != "pass" {
			fmt.Fprintf(w, "      %s\n", strings.ReplaceAll(firstN(s, 300), "\n", "\n      "))
		}
	}
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// blueprintCommand draws or lints the blueprint. It reads only the config,
// so it works while relay serve owns the line.
func blueprintCommand(w io.Writer, sub, cfgPath, format string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if cfg.Factory == nil {
		return fmt.Errorf("%s has no factory blueprint", cfgPath)
	}
	if sub == "lint" {
		warns := cfg.Factory.Lint()
		if len(warns) == 0 {
			fmt.Fprintln(w, "blueprint ok: no warnings")
			return nil
		}
		for _, l := range warns {
			fmt.Fprintln(w, "warning: "+l)
		}
		return fmt.Errorf("%d blueprint warning(s)", len(warns))
	}
	switch format {
	case "mermaid":
		fmt.Fprint(w, cfg.Factory.Mermaid())
	case "dot":
		fmt.Fprint(w, cfg.Factory.DOT())
	default:
		return fmt.Errorf("unknown -format %q (want mermaid or dot)", format)
	}
	return nil
}

func printLessons(w io.Writer, all []factory.Lesson, stage string) error {
	n := 0
	for i := len(all) - 1; i >= 0; i-- {
		l := all[i]
		if stage != "" && l.To != stage {
			continue
		}
		n++
		fmt.Fprintf(w, "%s  %s -> %s  %s\n", l.Time.Format("2006-01-02 15:04"), l.From, l.To, l.Item)
		for _, p := range l.Points {
			fmt.Fprintf(w, "    - %s\n", p)
		}
	}
	if n == 0 {
		fmt.Fprintln(w, "no lessons yet (set \"lessons\": true in the factory block to record them)")
	}
	return nil
}

// gardenCommand lists the mistakes the line keeps repeating, and with -add
// queues an item to turn each new one into a check.
func gardenCommand(w io.Writer, f *factory.Foreman, a factoryArgs) error {
	if a.add {
		added, err := f.Garden(a.min)
		for _, p := range added {
			fmt.Fprintf(w, "queued %s: %d items were sent back for %q\n", p.Gardened, len(p.Items), p.Example)
		}
		if err != nil {
			return err
		}
		if len(added) == 0 {
			fmt.Fprintln(w, "nothing new to garden")
		}
		return nil
	}
	ps := f.Patterns(a.min)
	if len(ps) == 0 {
		fmt.Fprintf(w, "no mistake has sent back %d or more items yet (lessons need \"lessons\": true in the blueprint)\n", a.min)
		return nil
	}
	for _, p := range ps {
		state := "not yet a check: relay factory garden -add"
		if p.Gardened != "" {
			state = "being made a check in " + p.Gardened
		}
		fmt.Fprintf(w, "%d items  %s\n          %s; %s\n", len(p.Items), p.Example, strings.Join(p.Stations, ", "), state)
	}
	return nil
}
