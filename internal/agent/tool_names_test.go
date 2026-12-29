// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// gpt-oss-20b on Amazon Bedrock: the model named its call
// "read_file<|channel|>commentary", relay sent that name back in the
// history, and Bedrock rejected the next request with HTTP 400.
func TestLeakedFormatMarkersAreCleanedFromToolNames(t *testing.T) {
	for in, want := range map[string]string{
		"read_file<|channel|>commentary": "read_file",
		"grep<|channel|>analysis":        "grep",
		"edit_file<|channel|>":           "edit_file",
		"search_file":                    "grep",
		"open_file<|channel|>analysis":   "read_file",
		"weird tool!":                    "weirdtool",
		"<|channel|>":                    "unknown_tool",
	} {
		calls := []hCall{{Name: in}}
		cleanCallNames(calls)
		if calls[0].Name != want {
			t.Errorf("%q: got %q, want %q", in, calls[0].Name, want)
		}
	}
}

func TestHistorySendsOnlyValidToolNames(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte("x := 1\n"), 0o644)
	valid := regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	var second []byte
	n := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		n++
		if n == 1 {
			chat(toolCallMsg("read_file<|channel|>commentary", `{"path":"a.go"}`))(w)
			return
		}
		second = b
		chat(textMsg("done"))(w)
	}))
	defer ts.Close()
	o := &OpenAI{ID: "m", BaseURL: ts.URL, ModelID: "m", MaxTurns: 4}
	res, err := o.Run(context.Background(), Request{Prompt: "read it", Dir: dir})
	if err != nil || res.Harness.ToolErrors != 0 {
		t.Fatalf("the call should run as read_file: %v %+v", err, res.Harness)
	}
	var req struct {
		Messages []struct {
			ToolCalls []struct {
				Function struct{ Name string } `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(second, &req); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, m := range req.Messages {
		for _, c := range m.ToolCalls {
			seen++
			if !valid.MatchString(c.Function.Name) || c.Function.Name != "read_file" {
				t.Fatalf("history carries tool name %q", c.Function.Name)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("want the call echoed once, saw %d", seen)
	}
}
