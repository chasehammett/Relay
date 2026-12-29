// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// extra_body reaches every request, so OpenRouter can be pinned to one host,
// and it cannot replace the fields relay sets.
func TestExtraBodyIsSentAndCannotOverrideRelay(t *testing.T) {
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
	}))
	defer ts.Close()
	o := &OpenAI{ID: "m", BaseURL: ts.URL, ModelID: "google/gemma-4-31b-it", MaxTurns: 2, ExtraBody: map[string]any{
		"provider": map[string]any{"only": []string{"google-vertex"}, "allow_fallbacks": false},
		"model":    "some/other-model", // must not win
	}}
	if _, err := o.Run(context.Background(), Request{Prompt: "hi", Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	prov, _ := got["provider"].(map[string]any)
	if got["model"] != "google/gemma-4-31b-it" || prov["allow_fallbacks"] != false || got["messages"] == nil {
		t.Fatalf("request body: %v", got)
	}
}
