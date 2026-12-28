// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

// Anthropic runs a model through the Anthropic Messages API (/v1/messages)
// as a coding agent with relay's harness. Claude models are reached with an
// API key straight from Anthropic; the same adapter also drives any server
// that speaks the Messages API (Ollama 0.14+, vLLM), so a local model can be
// tried in exactly the wire format Claude Code uses.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultAnthropicURL is Anthropic's API.
const DefaultAnthropicURL = "https://api.anthropic.com"

// anthropicVersion is the API version header the Messages API requires.
const anthropicVersion = "2023-06-01"

// Anthropic is an API-driven agent over the Messages API.
type Anthropic struct {
	ID           string
	BaseURL      string // without /v1; default DefaultAnthropicURL
	ModelID      string
	APIKey       string
	Headers      map[string]string
	MaxTurns     int
	MaxTokens    int // per reply; the API requires it, default 8192
	PriceInMTok  float64
	PriceOutMTok float64
	// PromptCache marks the tools and the conversation so far for the
	// API's prompt cache, so each turn pays a tenth of the input price for
	// what it repeats. Config turns it on for Anthropic's own API.
	PromptCache bool
	// PriceCachedInMTok overrides the cache-read price; 0 uses Anthropic's
	// published rate for the model.
	PriceCachedInMTok float64
	AllowShell        bool
	// PreToolHook runs before each tool call and can block it; see hooks.go.
	PreToolHook   []string
	CmdTimeout    time.Duration
	ShellEnv      []string
	ContextTokens int // default 200000
	MaxChecks     int
	HTTP          *http.Client
}

func (a *Anthropic) Name() string     { return a.ID }
func (a *Anthropic) Provider() string { return "anthropic" }
func (a *Anthropic) Model() string    { return a.ModelID }

// Harness implements Harnessed: relay's own loop.
func (a *Anthropic) Harness() string { return "relay" }

func (a *Anthropic) price(u usage) float64 {
	read := a.PriceCachedInMTok
	if read == 0 {
		read = a.PriceInMTok * anthropicCacheRead(a.ModelID)
	}
	return prices{In: a.PriceInMTok, Out: a.PriceOutMTok, Cached: read, Write: a.PriceInMTok * anthropicCacheWrite}.cost(u)
}

func (a *Anthropic) harness() harness {
	ctxTok := a.ContextTokens
	if ctxTok <= 0 {
		ctxTok = 200000
	}
	return harness{name: a.ID, maxTurns: a.MaxTurns, contextTokens: ctxTok, maxChecks: a.MaxChecks,
		toolsCfg: toolConfig{allowShell: a.AllowShell, timeout: a.CmdTimeout, shellEnv: a.ShellEnv, preTool: a.PreToolHook}, price: a.price}
}

// Run hands the request to relay's harness; turn is this adapter's part.
func (a *Anthropic) Run(ctx context.Context, req Request) (Result, error) {
	return a.harness().run(ctx, a, req)
}

type anthBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
	// CacheControl ends a cached prefix: the API caches everything up to
	// and including this block.
	CacheControl *anthCache `json:"cache_control,omitempty"`
}

type anthCache struct {
	Type string `json:"type"` // ephemeral
}

type anthMessage struct {
	Role    string      `json:"role"`
	Content []anthBlock `json:"content"`
}

type anthTool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	InputSchema  map[string]any `json:"input_schema"`
	CacheControl *anthCache     `json:"cache_control,omitempty"`
}

type anthRequest struct {
	Model     string        `json:"model"`
	MaxTokens int           `json:"max_tokens"`
	System    string        `json:"system,omitempty"`
	Messages  []anthMessage `json:"messages"`
	Tools     []anthTool    `json:"tools,omitempty"`
}

type anthResponse struct {
	Content    []anthBlock `json:"content"`
	StopReason string      `json:"stop_reason"`
	Usage      struct {
		InputTokens              int64 `json:"input_tokens"` // not counting the cached parts
		OutputTokens             int64 `json:"output_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

// anthMessages converts the conversation. The Messages API, like Bedrock,
// wants roles to alternate and tool results inside a user message, so
// consecutive messages of one role are merged.
func anthMessages(msgs []hMsg) []anthMessage {
	var out []anthMessage
	push := func(role string, b ...anthBlock) {
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, b...)
			return
		}
		out = append(out, anthMessage{Role: role, Content: b})
	}
	for _, m := range msgs {
		switch m.Role {
		case "assistant":
			var blocks []anthBlock
			if strings.TrimSpace(m.Text) != "" {
				blocks = append(blocks, anthBlock{Type: "text", Text: m.Text})
			}
			for _, c := range m.Calls {
				input := json.RawMessage(c.Args)
				if !json.Valid(input) || strings.TrimSpace(c.Args) == "" {
					input = json.RawMessage("{}")
				}
				blocks = append(blocks, anthBlock{Type: "tool_use", ID: c.ID, Name: c.Name, Input: input})
			}
			if len(blocks) == 0 {
				blocks = []anthBlock{{Type: "text", Text: "(empty)"}}
			}
			push("assistant", blocks...)
		case "tool":
			push("user", anthBlock{Type: "tool_result", ToolUseID: m.CallID, Content: nonEmpty(m.Text), IsError: m.IsErr})
		default:
			push("user", anthBlock{Type: "text", Text: nonEmpty(m.Text)})
		}
	}
	return out
}

// turn sends the conversation to /v1/messages.
func (a *Anthropic) turn(ctx context.Context, system string, msgs []hMsg, tools []toolSpec) (hTurn, error) {
	maxTok := a.MaxTokens
	if maxTok <= 0 {
		maxTok = 8192
	}
	body := anthRequest{Model: a.ModelID, MaxTokens: maxTok, System: system, Messages: anthMessages(msgs)}
	for _, t := range tools {
		body.Tools = append(body.Tools, anthTool{Name: t.Name, Description: t.Description, InputSchema: t.Schema})
	}
	if a.PromptCache {
		markCache(&body)
	}
	resp, err := a.post(ctx, body)
	if err != nil {
		return hTurn{}, err
	}
	u := resp.Usage
	t := hTurn{InTokens: u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens, OutTokens: u.OutputTokens,
		CacheRead: u.CacheReadInputTokens, CacheWrite: u.CacheCreationInputTokens, Truncated: resp.StopReason == "max_tokens"}
	var text strings.Builder
	for _, b := range resp.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			args := string(b.Input)
			if args == "" {
				args = "{}"
			}
			t.Calls = append(t.Calls, hCall{ID: b.ID, Name: b.Name, Args: args})
		}
	}
	t.Text = text.String()
	return t, nil
}

func (a *Anthropic) post(ctx context.Context, body anthRequest) (*anthResponse, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	base := a.BaseURL
	if base == "" {
		base = DefaultAnthropicURL
	}
	url := strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1") + "/v1/messages"
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("anthropic-version", anthropicVersion)
	if a.APIKey != "" {
		hreq.Header.Set("x-api-key", a.APIKey)
	}
	for k, v := range a.Headers {
		hreq.Header.Set(k, v)
	}
	client := a.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	hresp, err := client.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = hresp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(hresp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if hresp.StatusCode/100 != 2 {
		return nil, newHTTPError(hresp, url, string(raw))
	}
	var out anthResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return &out, nil
}

// markCache sets the prompt-cache breakpoints: after the tools, which never
// change in a call, and on the last block of the two newest user messages.
// Each turn then reads everything up to the previous turn from the cache
// and writes only what is new. The API allows four breakpoints; this uses
// three. Compaction rewrites the history, which costs one cache write.
func markCache(body *anthRequest) {
	eph := &anthCache{Type: "ephemeral"}
	if n := len(body.Tools); n > 0 {
		body.Tools[n-1].CacheControl = eph
	}
	marked := 0
	for i := len(body.Messages) - 1; i >= 0 && marked < 2; i-- {
		m := &body.Messages[i]
		if m.Role != "user" || len(m.Content) == 0 {
			continue
		}
		m.Content[len(m.Content)-1].CacheControl = eph
		marked++
	}
}
