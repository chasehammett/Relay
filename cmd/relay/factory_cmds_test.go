// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/server"
)

// demoLine is a repository with the headless factory demo's line: scripted
// station agents, a review that sends each build back once, two human
// stations.
func demoLine(t *testing.T) (repo, cfg string) {
	t.Helper()
	repo = t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for _, f := range []string{"relay.json", "station.sh"} {
		b, err := os.ReadFile(filepath.Join("../../examples/factory-demo", f))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(repo, f), b, 0o755)
	}
	t.Setenv("DEMO_DELAY", "0")
	t.Setenv("DEMO_STATE", repo)
	return repo, filepath.Join(repo, "relay.json")
}

var waitingRE = regexp.MustCompile(`(?m)^(\S+)\s+waiting`)

// The factory commands from the terminal: queue, run, decide, inspect, and
// every report the line keeps.
func TestFactoryCommands(t *testing.T) {
	ctx := context.Background()
	repo, cfg := demoLine(t)
	run := func(args ...string) string {
		t.Helper()
		out, err := quiet(t, func() error { return cmdFactory(ctx, append(args, "-c", cfg, "-C", repo)) })
		if err != nil {
			t.Fatalf("factory %v: %v\n%s", args, err, out)
		}
		return out
	}
	if out, _ := quiet(t, func() error { return cmdFactory(ctx, nil) }); !strings.Contains(out, "relay factory add") {
		t.Error("no usage without a subcommand")
	}
	run("add", "-d", "Print a friendly greeting.", "Add", "a", "greeting")
	run("add", "CSV export")
	for i := 0; i < 3; i++ {
		run("run", "-until-idle")
		for _, m := range waitingRE.FindAllStringSubmatch(run("ls"), -1) {
			run("approve", m[1], "-note", "looks right")
		}
	}
	ls := run("ls")
	if strings.Count(ls, " done ") != 2 {
		t.Fatalf("both items should ship:\n%s", ls)
	}
	id := strings.Fields(strings.Split(ls, "\n")[1])[0]
	if show := run("show", id); !strings.Contains(show, "visit 2") {
		t.Errorf("show:\n%s", show)
	}
	if out := run("lessons"); out == "" {
		t.Error("lessons printed nothing")
	}
	run("lessons", "-stage", "build")
	run("garden", "-min", "1")
	run("garden", "-min", "1", "-add")
	if out := run("vault"); !strings.Contains(out, "wrote") {
		t.Errorf("vault: %s", out)
	}
	if out := run("workflows"); !strings.Contains(out, "WORKFLOW") {
		t.Errorf("workflows: %s", out)
	}
	if _, err := quiet(t, func() error { return cmdFactory(ctx, []string{"ci", "-c", cfg, "-C", repo}) }); err == nil {
		t.Error("ci with nothing to run should fail")
	}
	os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module demo\n\ngo 1.21\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "demo_test.go"), []byte("package demo\n"), 0o644)
	if out := run("ci"); !strings.Contains(out, "go test") {
		t.Errorf("ci: %s", out)
	}
	if out := run("ci", "write", "self-hosted"); !strings.Contains(out, "wrote") {
		t.Errorf("ci write: %s", out)
	}
	for _, args := range [][]string{{"graph"}, {"graph", "-format", "dot"}, {"lint"}} {
		run(args...)
	}
	run("add", "Something to drop")
	newest := strings.Fields(strings.Split(run("ls"), "\n")[1])[0]
	for _, ls := range strings.Split(run("ls"), "\n")[1:] {
		if strings.Contains(ls, "Something to drop") {
			newest = strings.Fields(ls)[0]
		}
	}
	run("cancel", newest)
	run("retry", newest)
	for _, bad := range [][]string{{"show"}, {"show", "nope"}, {"frobnicate", "x"}, {"issues"}, {"reject", newest}} {
		if out, err := quiet(t, func() error { return cmdFactory(ctx, append(bad, "-c", cfg, "-C", repo)) }); err == nil {
			t.Errorf("factory %v should fail:\n%s", bad, out)
		}
	}
}

// With relay serve running, the same commands go to it over HTTP.
func TestFactoryCommandsAgainstAServer(t *testing.T) {
	ctx := context.Background()
	repo, cfg := demoLine(t)
	f, err := openFactory(ctx, cfg, repo)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Store.Close()
	ts := httptest.NewServer((&server.Server{F: f, Token: "tok"}).Handler())
	defer ts.Close()
	t.Setenv("RELAY_TOKEN", "tok")
	run := func(args ...string) (string, error) {
		return quiet(t, func() error { return cmdFactory(ctx, append(args, "-server", ts.URL)) })
	}
	out, err := run("add", "-d", "remote", "Remote item")
	if err != nil || !strings.Contains(out, "queued") {
		t.Fatalf("remote add: %v %s", err, out)
	}
	id := strings.Fields(out)[1]
	if out, err := run("ls"); err != nil || !strings.Contains(out, "Remote item") {
		t.Fatalf("remote ls: %v %s", err, out)
	}
	if out, err := run("show", id); err != nil || !strings.Contains(out, "Remote item") {
		t.Fatalf("remote show: %v %s", err, out)
	}
	if _, err := run("cancel", id); err != nil {
		t.Fatalf("remote cancel: %v", err)
	}
	if _, err := run("show", "no-such-item"); err == nil {
		t.Error("remote show of a missing item should fail")
	}
	if _, err := run("vault"); err == nil {
		t.Error("a command the server does not take should fail")
	}
	t.Setenv("RELAY_TOKEN", "wrong")
	if _, err := run("ls"); err == nil {
		t.Error("a wrong token was accepted")
	}
}

// relay factory issues, import and pr against a stand-in GitHub API.
func TestFactoryForgeCommands(t *testing.T) {
	ctx := context.Background()
	repo, cfg := demoLine(t)
	exec.Command("git", "-C", repo, "remote", "add", "origin", "https://github.com/acme/app.git").Run()
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"number":7,"title":"Fix login","html_url":"https://github.com/acme/app/issues/7","labels":[{"name":"bug"}]}]`)
	}))
	defer host.Close()
	t.Setenv("GITHUB_API_URL", host.URL)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	git := mustLook(t, "git")
	t.Setenv("PATH", filepath.Dir(git)+string(os.PathListSeparator)+t.TempDir())
	run := func(args ...string) (string, error) {
		return quiet(t, func() error { return cmdFactory(ctx, append(args, "-c", cfg, "-C", repo)) })
	}
	if out, err := run("issues"); err != nil || !strings.Contains(out, "#7") || !strings.Contains(out, "bug") {
		t.Fatalf("issues: %v %s", err, out)
	}
	for _, bad := range [][]string{{"import"}, {"import", "x7"}, {"import", "99"}, {"pr"}, {"pr", "no-such-item"}} {
		if _, err := run(bad...); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	if out, err := run("import", "#7"); err != nil || !strings.Contains(out, "queued") {
		t.Fatalf("import: %v %s", err, out)
	}
	if out, err := run("import", "7"); err != nil || !strings.Contains(out, "already on the line") {
		t.Errorf("import again: %v %s", err, out)
	}
	if out, _ := run("issues"); !regexp.MustCompile(`#7.*\d{4}-`).MatchString(out) {
		t.Errorf("issues shows the item on the line: %s", out)
	}
}

func mustLook(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skip(name + " not found")
	}
	return p
}
