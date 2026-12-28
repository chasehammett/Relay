// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder wraps a scripted server and keeps each request's tool names and
// the text of its last message.
type recorder struct {
	next  http.Handler
	mu    sync.Mutex
	tools [][]string
	last  []string
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	raw, _ := readAll(req)
	_ = json.Unmarshal(raw, &body)
	var names []string
	for _, t := range body.Tools {
		names = append(names, t.Function.Name)
	}
	last := ""
	if n := len(body.Messages); n > 0 {
		b, _ := json.Marshal(body.Messages[n-1].Content)
		last = string(b)
	}
	r.mu.Lock()
	r.tools, r.last = append(r.tools, names), append(r.last, last)
	r.mu.Unlock()
	req.Body = nopBody(raw)
	r.next.ServeHTTP(w, req)
}

// A read-only call (planners, verifiers, relay agent -plan) is offered no
// tool that writes, and a write the model sends anyway changes nothing.
func TestReadOnlyCallCannotChangeFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("keep\n"), 0o644)
	rec := &recorder{next: &scriptedServer{steps: []func(http.ResponseWriter){
		chat(toolCallMsg("write_file", `{"path":"a.txt","content":"changed\n"}`)),
		chat(toolCallMsg("edit_file", `{"path":"a.txt","old":"keep","new":"gone"}`)),
		chat(map[string]any{"content": "1. change a.txt"}),
	}}}
	ts := httptest.NewServer(rec)
	defer ts.Close()
	o := &OpenAI{ID: "m", BaseURL: ts.URL, ModelID: "m", AllowShell: true}
	res, err := o.Run(context.Background(), Request{Prompt: "plan it", Dir: dir, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(b) != "keep\n" || res.Harness.ToolErrors != 2 || res.Harness.Edits != 0 {
		t.Fatalf("file %q, tool errors %d, edits %d", b, res.Harness.ToolErrors, res.Harness.Edits)
	}
	got := strings.Join(rec.tools[0], ",")
	if got != "list_files,find_files,grep,read_file" {
		t.Errorf("read-only tools offered: %s", got)
	}
	if !strings.Contains(rec.last[0], "read-only") {
		t.Errorf("the prompt should say the call is read-only: %s", rec.last[0])
	}
}

// writeHook writes an executable shell script and returns its path.
func writeHook(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// A pre_tool hook sees each call before it runs. A non-zero exit blocks it,
// and the model reads the hook's reason and can take another way.
func TestPreToolHookBlocksACallAndTellsTheModelWhy(t *testing.T) {
	dir := t.TempDir()
	hook := writeHook(t, `in=$(cat)
case "$in" in *migrations/*) echo "migrations are frozen; add a new file instead"; exit 1;; esac
exit 0
`)
	rec := &recorder{next: &scriptedServer{steps: []func(http.ResponseWriter){
		chat(toolCallMsg("write_file", `{"path":"migrations/001.sql","content":"drop table users;"}`)),
		chat(toolCallMsg("write_file", `{"path":"db/002.sql","content":"alter table users add x int;"}`)),
		chat(map[string]any{"content": "Added db/002.sql."}),
	}}}
	ts := httptest.NewServer(rec)
	defer ts.Close()
	o := &OpenAI{ID: "m", BaseURL: ts.URL, ModelID: "m", PreToolHook: []string{hook}}
	res, err := o.Run(context.Background(), Request{Prompt: "change the schema", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "migrations", "001.sql")); err == nil {
		t.Fatal("the blocked write happened")
	}
	if _, err := os.Stat(filepath.Join(dir, "db", "002.sql")); err != nil {
		t.Fatalf("the allowed write did not happen: %v", err)
	}
	if res.Harness.ToolErrors != 1 || res.Harness.Edits != 1 {
		t.Errorf("tool errors %d, edits %d", res.Harness.ToolErrors, res.Harness.Edits)
	}
	if !strings.Contains(rec.last[1], "migrations are frozen") {
		t.Errorf("the model should read the hook's reason, got %s", rec.last[1])
	}
}

// A hook that cannot run or does not answer blocks the call: a policy that
// silently stopped applying would be worse than a stuck call.
func TestPreToolHookFailsClosed(t *testing.T) {
	dir := t.TempDir()
	args := map[string]any{"path": "a.txt"}
	cfg := toolConfig{preTool: []string{filepath.Join(dir, "no-such-hook")}}
	if why := preToolHook(context.Background(), cfg, dir, "read_file", args); !strings.Contains(why, "could not run") {
		t.Errorf("missing hook: %q", why)
	}
	old := hookTimeout
	hookTimeout = 200 * time.Millisecond
	t.Cleanup(func() { hookTimeout = old })
	cfg.preTool = []string{writeHook(t, "sleep 5\n")}
	start := time.Now()
	if why := preToolHook(context.Background(), cfg, dir, "read_file", args); !strings.Contains(why, "did not answer") {
		t.Errorf("slow hook: %q", why)
	}
	if time.Since(start) > 4*time.Second {
		t.Error("a slow hook held the call past its timeout")
	}
	cfg.preTool = []string{writeHook(t, "exit 3\n")}
	if why := preToolHook(context.Background(), cfg, dir, "read_file", args); !strings.Contains(why, "exited 3") {
		t.Errorf("silent refusal: %q", why)
	}
	cfg.preTool = []string{writeHook(t, `grep -q '"tool":"read_file"' && grep -q . || true`)}
	if why := preToolHook(context.Background(), cfg, dir, "read_file", args); why != "" {
		t.Errorf("an allowing hook blocked: %q", why)
	}
}

// The hook gets a scrubbed environment, like run_command: the arguments it
// reads were written by a model.
func TestPreToolHookSeesNoSecrets(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-should-not-leak")
	dir := t.TempDir()
	cfg := toolConfig{preTool: []string{writeHook(t, `if [ -n "$OPENAI_API_KEY" ]; then echo leaked; exit 1; fi`)}}
	if why := preToolHook(context.Background(), cfg, dir, "read_file", nil); why != "" {
		t.Errorf("hook saw the key: %q", why)
	}
}

func readAll(r *http.Request) ([]byte, error) { return io.ReadAll(r.Body) }

func nopBody(b []byte) io.ReadCloser { return io.NopCloser(bytes.NewReader(b)) }

// The example hook in examples/configs matches the JSON relay really sends.
func TestExampleHookMatchesWhatRelaySends(t *testing.T) {
	hook, _ := filepath.Abs("../../examples/configs/hooks/guard.sh")
	cfg := toolConfig{preTool: []string{hook}}
	dir := t.TempDir()
	if why := preToolHook(context.Background(), cfg, dir, "edit_file", map[string]any{"path": "migrations/001.sql", "old": "a", "new": "b"}); !strings.Contains(why, "frozen") {
		t.Errorf("migration edit: %q", why)
	}
	if why := preToolHook(context.Background(), cfg, dir, "write_file", map[string]any{"path": ".github/workflows/ci.yml", "content": "x"}); !strings.Contains(why, "reviewed by people") {
		t.Errorf("CI edit: %q", why)
	}
	if why := preToolHook(context.Background(), cfg, dir, "edit_file", map[string]any{"path": "app/main.go", "old": "a", "new": "b"}); why != "" {
		t.Errorf("ordinary edit blocked: %q", why)
	}
}
