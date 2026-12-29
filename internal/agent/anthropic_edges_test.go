// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Messages API client: role merging, empty turns, bad call arguments,
// headers, the default token cap, HTTP and decoding errors.
func TestAnthropicClientEdges(t *testing.T) {
	msgs := anthMessages([]hMsg{
		{Role: "user", Text: ""},
		{Role: "assistant"},
		{Role: "assistant", Text: "calling", Calls: []hCall{{ID: "1", Name: "x", Args: "not json"}, {ID: "2", Name: "y", Args: " "}}},
		{Role: "tool", CallID: "1", Text: "", IsErr: true},
		{Role: "user", Text: "go on"},
	})
	if len(msgs) != 3 || msgs[1].Role != "assistant" || len(msgs[1].Content) != 4 || msgs[1].Content[0].Text != "(empty)" {
		t.Fatalf("merged roles: %+v", msgs)
	}
	if string(msgs[1].Content[2].Input) != "{}" || string(msgs[1].Content[3].Input) != "{}" {
		t.Errorf("bad arguments become {}: %+v", msgs[1].Content)
	}
	if len(msgs[2].Content) != 2 || !msgs[2].Content[0].IsError {
		t.Errorf("a tool result and the next user text share a message: %+v", msgs[2])
	}

	var got map[string]any
	var headers http.Header
	status, reply := 200, `{"content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"t","name":"read_file"}],"usage":{"input_tokens":5,"output_tokens":2,"cache_read_input_tokens":3},"stop_reason":"max_tokens"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	a := &Anthropic{ID: "a", ModelID: "claude-x", BaseURL: srv.URL + "/v1/", APIKey: "k", Headers: map[string]string{"X-Team": "t"}, HTTP: srv.Client()}
	if a.Name() != "a" || a.Provider() != "anthropic" || a.Model() != "claude-x" || a.Harness() != "relay" {
		t.Error("identity")
	}
	turn, err := a.turn(context.Background(), "sys", []hMsg{{Role: "user", Text: "hi"}}, []toolSpec{{Name: "read_file"}})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "hi" || len(turn.Calls) != 1 || turn.Calls[0].Args != "{}" || !turn.Truncated || turn.InTokens != 8 {
		t.Errorf("turn: %+v", turn)
	}
	if got["max_tokens"].(float64) != 8192 || headers.Get("x-api-key") != "k" || headers.Get("X-Team") != "t" {
		t.Errorf("request: %v %v", got["max_tokens"], headers)
	}
	status, reply = 429, `{"error":{"message":"slow down"}}`
	if _, err := a.turn(context.Background(), "", []hMsg{{Role: "user", Text: "hi"}}, nil); err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("an HTTP error: %v", err)
	}
	status, reply = 200, `not json`
	if _, err := a.turn(context.Background(), "", []hMsg{{Role: "user", Text: "hi"}}, nil); err == nil || !strings.Contains(err.Error(), "decoding") {
		t.Errorf("a bad body: %v", err)
	}
	srv.Close()
	if _, err := a.turn(context.Background(), "", []hMsg{{Role: "user", Text: "hi"}}, nil); err == nil {
		t.Error("a closed server answered")
	}
	bad := &Anthropic{BaseURL: "http://[::1"}
	if _, err := bad.post(context.Background(), anthRequest{}); err == nil {
		t.Error("a bad URL was posted to")
	}
}
