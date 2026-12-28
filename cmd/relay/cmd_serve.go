// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"os"

	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/panel"
)

func cmdServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("c", "relay.json", "config file")
	dir := fs.String("C", ".", "repository")
	addr := fs.String("addr", "127.0.0.1:7070", "listen address; anything but loopback requires a token")
	token := fs.String("token", os.Getenv("RELAY_TOKEN"), "token the panel and API require (default: none on loopback, generated otherwise)")
	openUI := fs.Bool("open", false, "open the panel in a browser")
	_ = fs.Parse(args)

	if err := requireTrustPath(*cfgPath); err != nil {
		return err
	}
	f, err := openFactory(ctx, *cfgPath, *dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Store.Close() }()
	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return fmt.Errorf("-addr: %w", err)
	}
	if *token == "" && !isLoopback(host) {
		b := make([]byte, 18)
		_, _ = rand.Read(b)
		*token = hex.EncodeToString(b)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	url := "http://" + ln.Addr().String() + "/"
	if *token != "" {
		url += "#token=" + *token
	}
	return servePanel(ctx, f, ln, *token, url, *openUI)
}

// servePanel runs the line and the panel until ctx ends.
func servePanel(ctx context.Context, f *factory.Foreman, ln net.Listener, token, url string, openUI bool) error {
	return panel.Serve(ctx, f, ln, token, func() {
		fmt.Fprintf(os.Stderr, "relay control panel: %s\n", url)
		if token != "" {
			fmt.Fprintln(os.Stderr, "the link carries the token; keep it private. Behind a public address, put TLS in front (Caddy, nginx) or reach it over an SSH tunnel.")
		}
		if openUI {
			_ = openBrowser(ctx, url)
		}
	})
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
