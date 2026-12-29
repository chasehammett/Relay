// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

// relay trust: say yes to the commands a relay.json runs, once per version
// of the file. Commands that run a config call requireTrust first.

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/trust"
)

func cmdTrust(args []string) error {
	fs := flag.NewFlagSet("trust", flag.ExitOnError)
	cfgPath := fs.String("c", "relay.json", "config file to trust")
	revoke := fs.Bool("revoke", false, "stop trusting it")
	_ = fs.Parse(args)
	if *revoke {
		if err := trust.Revoke(*cfgPath); err != nil {
			return err
		}
		fmt.Printf("%s is no longer trusted\n", *cfgPath)
		return nil
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	fmt.Print(trust.Explain(*cfgPath, cfg))
	if err := trust.Record(*cfgPath); err != nil {
		return err
	}
	fmt.Printf("trusted %s as it is now; if it changes, relay asks again\n", *cfgPath)
	return nil
}

// loadTrusted loads a config that relay is about to run.
func loadTrusted(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	return cfg, requireTrust(path, cfg, os.Stdin, os.Stderr)
}

// requireTrust passes a trusted config, asks about an untrusted one when a
// person is at the terminal, and refuses otherwise.
func requireTrust(path string, cfg *config.Config, in *os.File, out io.Writer) error {
	ok, err := trust.Trusted(path, cfg)
	if err != nil || ok {
		return err
	}
	if !term.IsTerminal(int(in.Fd())) {
		return trust.ErrNotTrusted{Path: path}
	}
	fmt.Fprint(out, trust.Explain(path, cfg))
	fmt.Fprint(out, "Trust it and run? [y/N] ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		return errors.New("not trusted; nothing was run")
	}
	return trust.Record(path)
}

// requireTrustPath is requireTrust for a config not loaded yet.
func requireTrustPath(path string) error {
	_, err := loadTrusted(path)
	return err
}
