// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

// With prompt caching on, every turn marks the tools and the two newest user
// messages for the cache; the cached tokens are counted in the prompt (so
// the context window is tracked right) and priced at Anthropic's rates.
func TestAnthropicPromptCache(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644)
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		json.NewDecoder(r.Body).Decode(&raw)
		bodies = append(bodies, raw)
		resp := map[string]any{"stop_reason": "end_turn", "content": []any{map[string]any{"type": "text", "text": "Done."}}}
		if len(bodies) == 1 {
			resp = map[string]any{"stop_reason": "tool_use", "content": []any{
				map[string]any{"type": "tool_use", "id": "tu1", "name": "read_file", "input": map[string]any{"path": "a.txt"}}}}
		}
		resp["usage"] = map[string]any{"input_tokens": 50, "output_tokens": 10, "cache_creation_input_tokens": 100, "cache_read_input_tokens": 900}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()
	a := &Anthropic{ID: "c", BaseURL: srv.URL, ModelID: "m", APIKey: "k", PriceInMTok: 3, PriceOutMTok: 15, PromptCache: true}
	res, err := a.Run(context.Background(), Request{Prompt: "read it", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	marks := func(b map[string]any) (tools, msgs int) {
		for _, tl := range b["tools"].([]any) {
			if tl.(map[string]any)["cache_control"] != nil {
				tools++
			}
		}
		for _, m := range b["messages"].([]any) {
			for _, c := range m.(map[string]any)["content"].([]any) {
				if c.(map[string]any)["cache_control"] != nil {
					msgs++
				}
			}
		}
		return
	}
	if tl, m := marks(bodies[0]); tl != 1 || m != 1 {
		t.Errorf("first turn: %d tool marks, %d message marks", tl, m)
	}
	if tl, m := marks(bodies[1]); tl != 1 || m != 2 {
		t.Errorf("second turn: %d tool marks, %d message marks (want the two newest user messages)", tl, m)
	}
	if res.InputTokens != 2*1050 || res.CachedTokens != 2*900 || res.CacheWriteTokens != 2*100 {
		t.Errorf("tokens: in %d cached %d written %d", res.InputTokens, res.CachedTokens, res.CacheWriteTokens)
	}
	want := 2 * (50*3 + 900*3*0.1 + 100*3*1.25 + 10*15) / 1e6
	if !near(res.CostUSD, want) {
		t.Errorf("cost %v, want %v", res.CostUSD, want)
	}
	full := 2 * (1050*3 + 10*15) / 1e6
	t.Logf("with caching: $%.6f, without: $%.6f (%.0f%% less)", res.CostUSD, full, 100*(1-res.CostUSD/full))

	// Off (another server that may not take the markers): nothing marked.
	bodies = nil
	a.PromptCache = false
	if _, err := a.Run(context.Background(), Request{Prompt: "read it", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if tl, m := marks(bodies[1]); tl != 0 || m != 0 {
		t.Errorf("cache off still marked %d tools, %d messages", tl, m)
	}
}

// OpenAI-compatible servers report cached prompt tokens themselves (OpenAI,
// vLLM and others in prompt_tokens_details, DeepSeek as
// prompt_cache_hit_tokens); they are priced at price_cached_in_per_mtok,
// and at the input price when that is unset.
func TestOpenAICachedTokensArePriced(t *testing.T) {
	for _, tc := range []struct {
		name  string
		usage map[string]any
	}{
		{"openai", map[string]any{"prompt_tokens": 1000, "completion_tokens": 10, "prompt_tokens_details": map[string]any{"cached_tokens": 800}}},
		{"deepseek", map[string]any{"prompt_tokens": 1000, "completion_tokens": 10, "prompt_cache_hit_tokens": 800}},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}},
				"usage": tc.usage})
		}))
		o := &OpenAI{ID: "m", BaseURL: srv.URL, ModelID: "m", PriceInMTok: 1, PriceOutMTok: 4, PriceCachedInMTok: 0.1}
		res, err := o.Run(context.Background(), Request{Prompt: "hi", Dir: t.TempDir()})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if res.InputTokens != 1000 || res.CachedTokens != 800 || !near(res.CostUSD, (200*1+800*0.1+10*4)/1e6) {
			t.Errorf("%s: in %d cached %d cost %v", tc.name, res.InputTokens, res.CachedTokens, res.CostUSD)
		}
	}
	if c := (prices{In: 1, Out: 4}).cost(usage{In: 1000, Out: 10, CacheRead: 800}); !near(c, (1000*1+10*4)/1e6) {
		t.Errorf("no cached price set: cached tokens should cost the input price, got %v", c)
	}
}

func TestAnthropicCacheReadRates(t *testing.T) {
	for model, want := range map[string]float64{"claude-sonnet-5": 0.1, "claude-opus-5-5": 0.05, "claude-sonnet-5-5-20261001": 0.05, "claude-fable-5-1": 0.025, "claude-haiku-5-5": 0.1} {
		if got := anthropicCacheRead(model); got != want {
			t.Errorf("%s: %v, want %v", model, got, want)
		}
	}
	a := &Anthropic{ModelID: "claude-opus-5-5", PriceInMTok: 4, PriceOutMTok: 20}
	if c := a.price(usage{In: 1000, CacheRead: 1000}); !near(c, 1000*4*0.05/1e6) {
		t.Errorf("opus 5.5 cache read: %v", c)
	}
	a.PriceCachedInMTok = 1
	if c := a.price(usage{In: 1000, CacheRead: 1000}); !near(c, 1000*1/1e6) {
		t.Errorf("override: %v", c)
	}
}
