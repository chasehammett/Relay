// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// PromptPlaceholder is replaced with the prompt when it appears as a whole
// argv element. It is never substituted inside a larger string, so a prompt
// can never be interpreted by a shell.
const PromptPlaceholder = "{prompt}"

// CLI wraps any command-line agent run in headless mode.
type CLI struct {
	ID      string
	Command []string      // e.g. ["claude", "-p", "--permission-mode", "acceptEdits", "{prompt}"]
	Stdin   bool          // send the prompt on stdin instead of (or as well as) argv
	Env     []string      // extra KEY=VALUE pairs
	Timeout time.Duration // 0 means no per-call timeout beyond ctx
	// Output says how to read stdout: "" or "text" takes it as the answer;
	// "claude-json" parses Claude Code's --output-format json result for the
	// answer, the cost and the token counts.
	Output string
	// Price, if set, replaces whatever cost the CLI reported with one from
	// its token counts: Claude Code driving a local model would otherwise
	// price it as a Claude model.
	Price func(in, out int64) float64
	// ReadOnlyArgs are flags for a read-only call (planners, verifiers, plan
	// mode): ["--permission-mode", "plan"] for Claude Code, ["--sandbox",
	// "read-only"] for Codex. A flag already in Command has its value
	// replaced; a new one goes before the prompt.
	ReadOnlyArgs []string
	// HarnessName is the agent loop this CLI is (claude-code, codex), for
	// stats; empty for an ordinary CLI agent.
	HarnessName string
}

// Harness implements Harnessed.
func (c *CLI) Harness() string {
	if c.HarnessName != "" {
		return c.HarnessName
	}
	return "cli"
}

func (c *CLI) Name() string { return c.ID }

func (c *CLI) Run(ctx context.Context, req Request) (Result, error) {
	if len(c.Command) == 0 {
		return Result{}, fmt.Errorf("agent %s: empty command", c.ID)
	}
	parent := ctx
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	command := c.Command
	if req.ReadOnly && len(c.ReadOnlyArgs) > 0 {
		command = withFlags(command, c.ReadOnlyArgs)
	}
	args := make([]string, len(command))
	for i, a := range command {
		if a == PromptPlaceholder {
			args[i] = req.Prompt
		} else {
			args[i] = a
		}
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = req.Dir
	ownProcessGroup(cmd)
	// After cancellation, stop waiting for output pipes a stray child may
	// still hold open, so Ctrl-C returns promptly.
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(os.Environ(), c.Env...)
	if req.Team != nil {
		cmd.Env = append(cmd.Env, req.Team.Env()...)
	}
	if c.Stdin {
		cmd.Stdin = strings.NewReader(req.Prompt)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	res := Result{Output: stdout.String(), Duration: time.Since(start)}
	if err != nil {
		timedOut := parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded)
		return res, c.failure(err, timedOut, stdout.String(), stderr.String())
	}
	// Some CLIs exit 0 with only the limit message as their answer.
	if out := strings.TrimSpace(stdout.String()); len(out) < 600 {
		if limit := planLimit(c.ID, out); limit != nil {
			return res, limit
		}
	}
	if c.Output == OutputClaudeJSON {
		return c.claudeResult(stdout.Bytes(), res)
	}
	return res, nil
}

// failure is the error for a CLI that exited non-zero: a timeout, its
// plan's usage limit, or its own failure with the end of its stderr.
func (c *CLI) failure(err error, timedOut bool, stdout, stderr string) error {
	if timedOut {
		return fmt.Errorf("agent %s: %w after %v (process group killed): %s", c.ID, ErrTimeout, c.Timeout, Tail(stderr, 2000))
	}
	if limit := planLimit(c.ID, stderr+"\n"+stdout); limit != nil {
		return limit
	}
	return fmt.Errorf("agent %s: %w: %s", c.ID, err, Tail(stderr, 2000))
}

// claudeResult reads Claude Code's JSON answer and prices it.
func (c *CLI) claudeResult(stdout []byte, res Result) (Result, error) {
	parsed, err := parseClaudeJSON(stdout)
	if err != nil {
		return res, fmt.Errorf("agent %s: %w", c.ID, err)
	}
	parsed.Duration = res.Duration
	if c.Price != nil {
		parsed.CostUSD = c.Price(parsed.InputTokens, parsed.OutputTokens)
	}
	return parsed, nil
}

// OutputClaudeJSON is the CLI output mode for `claude -p --output-format json`.
const OutputClaudeJSON = "claude-json"

// parseClaudeJSON reads Claude Code's JSON result. total_cost_usd is Claude
// Code's own estimate and includes any subagents; input tokens include cache
// reads and writes, which are billed too.
func parseClaudeJSON(b []byte) (Result, error) {
	var r struct {
		Result       string   `json:"result"`
		IsError      bool     `json:"is_error"`
		Subtype      string   `json:"subtype"`
		TotalCostUSD *float64 `json:"total_cost_usd"`
		Usage        struct {
			InputTokens              int64 `json:"input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &r); err != nil {
		return Result{Output: string(b)}, fmt.Errorf("output is not Claude Code JSON (is --output-format json set?): %w", err)
	}
	if r.TotalCostUSD == nil {
		return Result{Output: string(b)}, fmt.Errorf("output has no total_cost_usd (is --output-format json set?)")
	}
	res := Result{
		Output:       r.Result,
		CostUSD:      *r.TotalCostUSD,
		InputTokens:  r.Usage.InputTokens + r.Usage.CacheCreationInputTokens + r.Usage.CacheReadInputTokens,
		OutputTokens: r.Usage.OutputTokens,
	}
	if r.IsError {
		return res, fmt.Errorf("claude reported an error (%s): %s", r.Subtype, Tail(r.Result, 500))
	}
	return res, nil
}

// Tail returns the last n bytes of s, marked if truncated.
func Tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "...[truncated]...\n" + s[len(s)-n:]
}

// withFlags merges flags into a command: "-x value" pairs replace the value
// of a flag the command already has, and anything new goes before the
// {prompt} element (or at the end), so a CLI never sees a flag twice.
func withFlags(command, flags []string) []string {
	out := append([]string(nil), command...)
	var extra []string
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		hasValue := strings.HasPrefix(f, "-") && i+1 < len(flags) && !strings.HasPrefix(flags[i+1], "-")
		at := slices.Index(out, f)
		switch {
		case at >= 0 && hasValue && at+1 < len(out) && out[at+1] != PromptPlaceholder:
			out[at+1] = flags[i+1]
			i++
		case at >= 0 && !hasValue:
		default:
			extra = append(extra, f)
			if hasValue {
				extra = append(extra, flags[i+1])
				i++
			}
		}
	}
	if len(extra) == 0 {
		return out
	}
	p := slices.Index(out, PromptPlaceholder)
	if p < 0 {
		return append(out, extra...)
	}
	return append(append(out[:p:p], extra...), out[p:]...)
}
