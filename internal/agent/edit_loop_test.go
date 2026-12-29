// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The OpenRouter Gemma run: a worker fixed the bug on its fourth turn, then
// kept re-sending the same edit, got "not found" and "no change" back, and
// ran out of turns without ever being told the change was already made.

func TestEditAlreadyAppliedIsSaidPlainly(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "clamp.go")
	_ = os.WriteFile(file, []byte("func f() {\n\tif v > upper {\n\t\treturn upper\n\t}\n}\n"), 0o644)
	_, err := editFile(dir, "clamp.go", "\tif v > upper {\n\t\treturn lower\n\t}", "\tif v > upper {\n\t\treturn upper\n\t}", false)
	if err == nil || !strings.Contains(err.Error(), "this edit is already applied") || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("got %v", err)
	}
	if editFailure("error: "+err.Error()) != "already_applied" {
		t.Fatalf("classified as %q", editFailure("error: "+err.Error()))
	}
	_, err = editFile(dir, "clamp.go", "\t\treturn upper", "\t\treturn upper", false)
	if err == nil || !strings.Contains(err.Error(), "already contains this text") || editFailure("error: "+err.Error()) != "no_change" {
		t.Fatalf("same text that is present: %v", err)
	}
	// A genuinely missing old, with new absent too, keeps the usual hint.
	_, err = editFile(dir, "clamp.go", "return nil", "return err", false)
	if err == nil || strings.Contains(err.Error(), "already applied") || editFailure("error: "+err.Error()) != "old_not_found" {
		t.Fatalf("missing old: %v", err)
	}
}

func TestRepeatedFailingCallIsCalledOut(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte("x := 1\n"), 0o644)
	bad := `{"path":"a.go","old":"y := 2","new":"y := 3"}`
	srv := &resultServer{steps: []string{bad, bad, bad}}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	o := &OpenAI{ID: "m", BaseURL: ts.URL, ModelID: "m", MaxTurns: 6}
	res, err := o.Run(context.Background(), Request{Prompt: "edit", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if res.Harness.Repeats != 2 || len(srv.results) != 3 {
		t.Fatalf("repeats %d, results %d", res.Harness.Repeats, len(srv.results))
	}
	if strings.Contains(srv.results[0], "exact call") || !strings.Contains(srv.results[1], "made this exact call 2 times") ||
		!strings.Contains(srv.results[2], "3 times") {
		t.Fatalf("tool results:\n%s", strings.Join(srv.results, "\n---\n"))
	}
}

// resultServer sends an edit_file call with each of steps' arguments, then
// a final answer, and keeps the tool result the model saw each time.
type resultServer struct {
	steps   []string
	results []string
	n       int
}

func (s *resultServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if last := lastToolResult(r); last != "" {
		s.results = append(s.results, last)
	}
	if s.n < len(s.steps) {
		s.n++
		chat(toolCallMsg("edit_file", s.steps[s.n-1]))(w)
		return
	}
	chat(textMsg("done"))(w)
}

// lastToolResult is the content of the request's last message when it is a
// tool result.
func lastToolResult(r *http.Request) string {
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) == 0 {
		return ""
	}
	if m := req.Messages[len(req.Messages)-1]; m.Role == "tool" {
		return m.Content
	}
	return ""
}
