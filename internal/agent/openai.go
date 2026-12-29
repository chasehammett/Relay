// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

// OpenAI-compatible adapter: any server that speaks the Chat Completions API
// with tool calling. That covers OpenAI itself and the many services and
// local servers that copy its API: OpenRouter, Groq, Together, Fireworks,
// DeepSeek, Mistral, and local Ollama, vLLM or LM Studio.
//
// The model works through the same sandboxed tools as the Bedrock adapter
// (tools.go). Network errors and non-2xx responses are returned as errors so
// relay's resilience layer can retry them or fall back to another agent.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

type OpenAI struct {
	ID         string
	BaseURL    string // e.g. https://api.openai.com/v1 or http://localhost:11434/v1
	ModelID    string
	APIKey     string // empty for local servers that need none
	ProviderID string // gen_ai.provider.name for traces, e.g. "openai", "ollama", "groq"
	Headers    map[string]string
	// ExtraBody adds fields to every request body, for server options the
	// Chat Completions API does not define, such as OpenRouter's provider
	// routing. It cannot replace relay's own fields (model, messages, tools,
	// max_tokens).
	ExtraBody map[string]any
	HTTP      *http.Client

	MaxTurns     int
	MaxTokens    int // sent only when set; servers disagree on the default field
	PriceInMTok  float64
	PriceOutMTok float64
	// PriceCachedInMTok is the price of an input token the server served from
	// its prompt cache; 0 means the input price.
	PriceCachedInMTok float64
	AllowShell        bool
	// PreToolHook runs before each tool call and can block it; see hooks.go.
	PreToolHook []string
	CmdTimeout  time.Duration
	ShellEnv    []string // extra variables run_command may see
	// ContextTokens is the model's context window; the harness compacts the
	// conversation before it fills. 0 means 32768.
	ContextTokens int
	// MaxChecks is how many times Request.Check may send a finished attempt
	// back; 0 means 2, negative turns checks off.
	MaxChecks int
}

func (o *OpenAI) Name() string { return o.ID }

// Provider and Model implement Describer for tracing.
func (o *OpenAI) Provider() string {
	if o.ProviderID != "" {
		return o.ProviderID
	}
	return "openai"
}
func (o *OpenAI) Model() string { return o.ModelID }

// Harness implements Harnessed: relay's own loop.
func (o *OpenAI) Harness() string { return "relay" }

// Wire types: only the fields relay uses.
type chatMessage struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatRequest struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	Tools     []chatTool    `json:"tools,omitempty"`
	MaxTokens int           `json:"max_tokens,omitempty"`
}

// ReservedBodyFields are the request fields relay sets itself; extra_body
// may not name them.
var ReservedBodyFields = []string{"model", "messages", "tools", "max_tokens"}

// withExtraBody encodes the request with extra's fields added. Relay's own
// fields win if extra names one (config validation rejects that anyway).
func withExtraBody(body chatRequest, extra map[string]any) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil || len(extra) == 0 {
		return b, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, v := range extra {
		if _, set := m[k]; !set && !slices.Contains(ReservedBodyFields, k) {
			m[k] = v
		}
	}
	return json.Marshal(m)
}

type chatTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type chatResponse struct {
	Choices []struct {
		Message      chatMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens     int64 `json:"cached_tokens"`      // OpenAI, OpenRouter, vLLM, Groq, ...
			CacheWriteTokens int64 `json:"cache_write_tokens"` // OpenRouter
		} `json:"prompt_tokens_details"`
		PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"` // DeepSeek
	} `json:"usage"`
}

func text(s string) *string { return &s }

func (o *OpenAI) harness() harness {
	return harness{name: o.ID, maxTurns: o.MaxTurns, contextTokens: o.ContextTokens, maxChecks: o.MaxChecks,
		toolsCfg: toolConfig{allowShell: o.AllowShell, timeout: o.CmdTimeout, shellEnv: o.ShellEnv, preTool: o.PreToolHook}, price: o.price}
}

// Run hands the request to relay's harness; turn is this adapter's part.
func (o *OpenAI) Run(ctx context.Context, req Request) (Result, error) {
	return o.harness().run(ctx, o, req)
}

func (o *OpenAI) price(u usage) float64 {
	return prices{In: o.PriceInMTok, Out: o.PriceOutMTok, Cached: o.PriceCachedInMTok}.cost(u)
}

// turn sends the conversation as Chat Completions messages.
func (o *OpenAI) turn(ctx context.Context, system string, msgs []hMsg, tools []toolSpec) (hTurn, error) {
	wire := []chatMessage{{Role: "system", Content: text(system)}}
	for _, m := range msgs {
		switch m.Role {
		case "assistant":
			cm := chatMessage{Role: "assistant", Content: text(m.Text)}
			for _, c := range m.Calls {
				tc := chatToolCall{ID: c.ID, Type: "function"}
				tc.Function.Name, tc.Function.Arguments = c.Name, c.Args
				if strings.TrimSpace(tc.Function.Arguments) == "" {
					tc.Function.Arguments = "{}"
				}
				cm.ToolCalls = append(cm.ToolCalls, tc)
			}
			wire = append(wire, cm)
		case "tool":
			wire = append(wire, chatMessage{Role: "tool", ToolCallID: m.CallID, Content: text(m.Text)})
		default:
			wire = append(wire, chatMessage{Role: "user", Content: text(m.Text)})
		}
	}
	body := chatRequest{Model: o.ModelID, Messages: wire, MaxTokens: o.MaxTokens}
	for _, s := range tools {
		var t chatTool
		t.Type = "function"
		t.Function.Name, t.Function.Description, t.Function.Parameters = s.Name, s.Description, s.Schema
		body.Tools = append(body.Tools, t)
	}
	resp, err := o.complete(ctx, body)
	if err != nil {
		return hTurn{}, err
	}
	t := hTurn{InTokens: resp.Usage.PromptTokens, OutTokens: resp.Usage.CompletionTokens,
		CacheRead:  min(max(resp.Usage.PromptTokensDetails.CachedTokens, resp.Usage.PromptCacheHitTokens), resp.Usage.PromptTokens),
		CacheWrite: resp.Usage.PromptTokensDetails.CacheWriteTokens}
	if len(resp.Choices) == 0 {
		return t, fmt.Errorf("response had no choices")
	}
	ch := resp.Choices[0]
	if ch.Message.Content != nil {
		t.Text = *ch.Message.Content
	}
	t.Truncated = ch.FinishReason == "length"
	for i, c := range ch.Message.ToolCalls {
		id := c.ID
		if id == "" { // some local servers omit ids; the reply must still pair up
			id = fmt.Sprintf("call_%d", i+1)
		}
		t.Calls = append(t.Calls, hCall{ID: id, Name: c.Function.Name, Args: c.Function.Arguments})
	}
	return t, nil
}

func (o *OpenAI) complete(ctx context.Context, body chatRequest) (*chatResponse, error) {
	payload, err := withExtraBody(body, o.ExtraBody)
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(o.BaseURL, "/") + "/chat/completions"
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if o.APIKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	for k, v := range o.Headers {
		hreq.Header.Set(k, v)
	}
	client := o.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	hresp, err := client.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = hresp.Body.Close() }() // read fully above; nothing to flush
	raw, err := io.ReadAll(io.LimitReader(hresp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if hresp.StatusCode/100 != 2 {
		httpErr := newHTTPError(hresp, url, string(raw))
		if strings.Contains(httpErr.Body, "invalid arguments in call to tool") &&
			strings.Contains(httpErr.Body, "repair failed to produce valid JSON arguments") {
			return nil, fmt.Errorf("%w: %w", ErrToolArguments, httpErr)
		}
		return nil, httpErr
	}
	var out chatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return &out, nil
}
