// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/chasehammett/relay/internal/factory"
)

// Factory commands sent to a running relay serve, which owns the line.

// remote is a client for a running relay serve.
type remote struct{ base string }

// remoteFactory sends a factory command to a running relay serve.
func remoteFactory(base string, a factoryArgs) error {
	r := remote{strings.TrimRight(base, "/")}
	var it factory.Item
	switch a.sub {
	case "add":
		if err := r.call("POST", "/api/items", map[string]string{"title": strings.Join(a.pos, " "), "description": a.desc}, &it); err != nil {
			return err
		}
		fmt.Printf("queued %s at %s\n", it.ID, it.Stage)
		return nil
	case "ls", "list":
		var st struct{ Items []*factory.Item }
		if err := r.call("GET", "/api/state", nil, &st); err != nil {
			return err
		}
		return printItems(os.Stdout, st.Items)
	case "run":
		return errors.New("relay serve is already running the line")
	case "issues", "import", "pr", "workflows", "ci", "graph", "lint":
		return fmt.Errorf("%s reads the repository itself; run it there without -server", a.sub)
	case "vault", "lessons", "garden":
		return fmt.Errorf("relay serve keeps .git/relay/vault up to date while it runs; read it there (lessons are in .git/relay/vault/LESSONS.md)")
	case "show", "approve", "reject", "retry", "cancel":
	default:
		return fmt.Errorf("unknown factory command %q", a.sub)
	}
	id, err := a.id()
	if err != nil {
		return err
	}
	if a.sub == "show" {
		err = r.call("GET", "/api/items/"+id, nil, &it)
	} else {
		err = r.call("POST", "/api/items/"+id+"/"+a.sub, map[string]string{"note": a.note}, &it)
	}
	if err != nil {
		return err
	}
	printItem(os.Stdout, &it)
	return nil
}

func (r remote) call(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, r.base+path, rd)
	if err != nil {
		return err
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if t := os.Getenv("RELAY_TOKEN"); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.Unmarshal(b, &e)
		return fmt.Errorf("%s: %s", resp.Status, e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}
