// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// The two wire formats the personas answer: OpenAI's chat completions and
// Anthropic's messages, each turned into one convo for decide.

type oaMsg struct {
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
}

func rawText(r json.RawMessage) string {
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(r, &parts) == nil {
		var b strings.Builder
		for _, x := range parts {
			b.WriteString(x.Text)
		}
		return b.String()
	}
	return ""
}

func (p *Persona) openai(w http.ResponseWriter, body []byte) {
	var req struct {
		Messages []oaMsg           `json:"messages"`
		Tools    []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	c := convo{tools: len(req.Tools) > 0}
	for i, m := range req.Messages {
		t := rawText(m.Content)
		switch m.Role {
		case "user":
			if c.first == "" {
				c.first = t
			} else if strings.Contains(t, "has no verdict") {
				c.asked = true
			}
			c.failed = i == len(req.Messages)-1 && strings.Contains(t, "checks failed on your change")
		case "tool":
			c.results++
			c.seen += t + "\n"
		case "assistant":
			var calls []struct {
				Function struct{ Name, Arguments string } `json:"function"`
			}
			if json.Unmarshal(m.ToolCalls, &calls) == nil {
				for _, x := range calls {
					c.calls = append(c.calls, x.Function.Name+" "+x.Function.Arguments)
				}
			}
		}
		if strings.Contains(t, "characters elided") || compactedFirst(t) {
			c.compact = true
		}
	}
	p.mu.Lock()
	p.Stats.OpenAI++
	p.mu.Unlock()
	t := p.decide(c, req.Messages[len(req.Messages)-1].Role == "tool")
	msg := map[string]any{"role": "assistant", "content": t.text}
	finish := "stop"
	if t.call != nil {
		msg["content"] = nil
		msg["tool_calls"] = []any{map[string]any{"id": fmt.Sprintf("call_%d", time.Now().UnixNano()), "type": "function",
			"function": map[string]any{"name": t.call.name, "arguments": t.call.args}}}
		finish = "tool_calls"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}},
		"usage":   map[string]any{"prompt_tokens": len(body) / 4, "completion_tokens": len(t.text)/4 + 20},
	})
}

type anthBlock struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Content string `json:"content"`
}

// anthConvo reads a Messages API request; lastResult says the newest
// message ends in a tool result.
func anthConvo(body []byte) (c convo, lastResult bool, err error) {
	var req struct {
		Messages []struct {
			Role    string      `json:"role"`
			Content []anthBlock `json:"content"`
		} `json:"messages"`
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return c, false, err
	}
	c.tools = len(req.Tools) > 0
	for i, m := range req.Messages {
		lastResult = false
		c.failed = false
		for _, b := range m.Content {
			if c.readBlock(m.Role, b) {
				lastResult = true
			}
		}
		if i < len(req.Messages)-1 {
			c.failed = false
		}
	}
	return c, lastResult, nil
}

// readBlock folds one content block into the conversation; it reports
// whether the block is a tool result.
func (c *convo) readBlock(role string, b anthBlock) bool {
	switch b.Type {
	case "text":
		switch {
		case role == "user" && c.first == "":
			c.first = b.Text
		case role == "user" && strings.Contains(b.Text, "has no verdict"):
			c.asked = true
		case role == "user" && strings.Contains(b.Text, "checks failed on your change"):
			c.failed = true
		}
		c.compact = c.compact || compactedFirst(b.Text)
	case "tool_result":
		c.results++
		c.compact = c.compact || strings.Contains(b.Content, "characters elided")
		return true
	}
	return false
}

func (p *Persona) anthropic(w http.ResponseWriter, body []byte) {
	c, lastResult, err := anthConvo(body)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	p.mu.Lock()
	p.Stats.Anthropic++
	p.mu.Unlock()
	t := p.decide(c, lastResult)
	var content []any
	stop := "end_turn"
	if t.text != "" {
		content = append(content, map[string]any{"type": "text", "text": t.text})
	}
	if t.call != nil {
		var in any
		if json.Unmarshal([]byte(t.call.args), &in) != nil {
			in = map[string]any{} // the Messages API carries objects; broken JSON can't be sent
		}
		content = append(content, map[string]any{"type": "tool_use", "id": fmt.Sprintf("tu_%d", time.Now().UnixNano()), "name": t.call.name, "input": in})
		stop = "tool_use"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "message", "role": "assistant", "content": content, "stop_reason": stop,
		"usage": map[string]any{"input_tokens": len(body) / 4, "output_tokens": len(t.text)/4 + 20},
	})
}
