// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import "strings"

// Token usage and what it costs, with prompt caching.
//
// A provider that caches the start of a prompt bills those tokens at a
// discount: Anthropic charges a tenth of the input price to read the cache
// and a quarter more to write it; OpenAI, DeepSeek and others discount
// cached tokens automatically. relay counts In as the whole prompt (so the
// context window is tracked right) and CacheRead and CacheWrite as the parts
// of it that were cached, and prices each part.

// usage is one call's tokens. CacheRead and CacheWrite are parts of In.
type usage struct {
	In, Out, CacheRead, CacheWrite int64
}

// prices is a model's price per million tokens. Cached is the price of a
// cached input token and Write of a token written to the cache; when they
// are zero the input price applies, so nothing is assumed about a provider
// relay does not know.
type prices struct {
	In, Out, Cached, Write float64
}

func (p prices) cost(u usage) float64 {
	cached, write := p.Cached, p.Write
	if cached == 0 {
		cached = p.In
	}
	if write == 0 {
		write = p.In
	}
	plain := max(u.In-u.CacheRead-u.CacheWrite, 0)
	return (float64(plain)*p.In + float64(u.CacheRead)*cached + float64(u.CacheWrite)*write + float64(u.Out)*p.Out) / 1e6
}

// Anthropic's published multipliers on the input price: writing a
// five-minute cache entry costs a quarter more; reading it costs a tenth on
// most models, less on some newer ones (Anthropic's pricing page, December
// 2026). price_cached_in_per_mtok overrides the read price.
const anthropicCacheWrite = 1.25

func anthropicCacheRead(model string) float64 {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "fable-5-1"), strings.Contains(m, "mythos-5-1"):
		return 0.025
	case strings.Contains(m, "opus-5-5"), strings.Contains(m, "sonnet-5-5"):
		return 0.05
	}
	return 0.1
}

// add counts one turn's tokens.
func (r *Result) add(t hTurn) {
	r.InputTokens += t.InTokens
	r.OutputTokens += t.OutTokens
	r.CachedTokens += t.CacheRead
	r.CacheWriteTokens += t.CacheWrite
}

func (r Result) usage() usage {
	return usage{In: r.InputTokens, Out: r.OutputTokens, CacheRead: r.CachedTokens, CacheWrite: r.CacheWriteTokens}
}
