// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/forge"
)

func TestRepoPageQueuesIssuesOnce(t *testing.T) {
	_, f, _ := setup(t, "")
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `[{"number":1,"title":"One","html_url":"u1"},{"number":2,"title":"Two","html_url":"u2"}]`)
	}))
	defer host.Close()
	s := &Server{F: f, Forge: func(context.Context) (*forge.Client, error) {
		return &forge.Client{Kind: forge.GitHub, Host: "github.com", Project: "a/b", Base: host.URL, HTTP: host.Client()}, nil
	}}
	h := s.Handler()
	var v struct {
		Project  string
		SignedIn bool `json:"signed_in"`
		Issues   []forge.Issue
		Taken    map[string]string
	}
	call(t, h, "GET", "/api/forge", "", &v)
	if v.Project != "a/b" || v.SignedIn || len(v.Issues) != 2 {
		t.Fatalf("%+v", v)
	}
	var items []factory.Item
	if code := call(t, h, "POST", "/api/forge/import", `{"numbers":[2]}`, &items); code != 200 || len(items) != 1 || items[0].Title != "Two" {
		t.Fatalf("%d %+v", code, items)
	}
	if call(t, h, "POST", "/api/forge/import", `{"numbers":[2]}`, &items); len(items) != 0 {
		t.Fatalf("queued twice: %+v", items)
	}
	call(t, h, "GET", "/api/forge", "", &v)
	if v.Taken["u2"] == "" {
		t.Error("the page should know the issue is on the line")
	}
	if code := call(t, h, "POST", "/api/items/"+f.Store.List()[0].ID+"/change", "", nil); code != 502 {
		t.Errorf("an item with no code cannot open a change, got %d", code)
	}
}

// The repo page reports a host it cannot reach or read instead of failing,
// and the import refuses bad input, unknown issues and a host error.
func TestRepoPageWhenTheHostFails(t *testing.T) {
	_, f, _ := setup(t, "")
	down := func(context.Context) (*forge.Client, error) { return nil, errors.New("no remote") }
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer broken.Close()
	failing := func(context.Context) (*forge.Client, error) {
		return &forge.Client{Kind: forge.GitHub, Host: "github.com", Project: "a/b", Base: broken.URL, HTTP: broken.Client()}, nil
	}
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `[{"number":1,"title":"One","html_url":"u1"}]`)
	}))
	defer ok.Close()
	working := func(context.Context) (*forge.Client, error) {
		return &forge.Client{Kind: forge.GitHub, Host: "github.com", Project: "a/b", Base: ok.URL, HTTP: ok.Client()}, nil
	}
	var v struct{ Error string }
	for name, open := range map[string]func(context.Context) (*forge.Client, error){"down": down, "broken": failing} {
		h := (&Server{F: f, Forge: open}).Handler()
		if code := call(t, h, "GET", "/api/forge", "", &v); code != 200 || v.Error == "" {
			t.Errorf("%s: %d %+v", name, code, v)
		}
	}
	for _, c := range []struct {
		open func(context.Context) (*forge.Client, error)
		body string
		want int
	}{
		{working, `{not json`, 400},
		{down, `{"numbers":[1]}`, 400},
		{failing, `{"numbers":[1]}`, 502},
		{working, `{"numbers":[99]}`, 400},
	} {
		h := (&Server{F: f, Forge: c.open}).Handler()
		if code := call(t, h, "POST", "/api/forge/import", c.body, nil); code != c.want {
			t.Errorf("import %s: %d, want %d", c.body, code, c.want)
		}
	}
	if code := call(t, (&Server{F: f, Forge: down}).Handler(), "POST", "/api/items/x/change", "", nil); code != 400 {
		t.Errorf("change with no host: %d", code)
	}
}
