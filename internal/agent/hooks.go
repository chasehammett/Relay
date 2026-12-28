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
	"strings"
	"time"
)

// Tool hooks: a pre_tool_hook command sees every tool call before it runs,
// as one JSON object on stdin:
//
//	{"tool": "edit_file", "args": {...}, "dir": "/path/to/checkout"}
//
// Exit 0 lets the call run. Any other exit blocks it, and what the hook
// printed goes back to the model as the reason, so the model can choose
// another way. A hook that cannot run, or runs past hookTimeout, blocks too:
// a policy that silently stopped applying would be worse than a stuck call.
// The hook runs in the checkout with the same scrubbed environment as
// run_command, because it is configuration, but the arguments it reads were
// written by a model.

// hookTimeout limits one hook run.
var hookTimeout = 30 * time.Second

// preToolHook runs the hook for one call. It returns "" to allow the call,
// else the reason it was blocked.
func preToolHook(ctx context.Context, cfg toolConfig, dir, tool string, args map[string]any) string {
	if len(cfg.preTool) == 0 {
		return ""
	}
	in, err := json.Marshal(map[string]any{"tool": tool, "args": args, "dir": dir})
	if err != nil {
		return "the pre_tool hook could not be given this call: " + err.Error()
	}
	hctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	cmd := exec.CommandContext(hctx, cfg.preTool[0], cfg.preTool[1:]...)
	cmd.Dir = dir
	cmd.Env = ShellEnvironment(os.Environ(), cfg.shellEnv)
	cmd.Stdin = bytes.NewReader(in)
	ownProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	stopGroup(cmd)
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return ""
	}
	why := strings.TrimSpace(Tail(string(out), 2000))
	var exit *exec.ExitError
	switch {
	case hctx.Err() != nil && ctx.Err() == nil:
		why = fmt.Sprintf("the hook did not answer within %s", hookTimeout)
	case !errors.As(err, &exit):
		why = "the hook could not run: " + err.Error()
	case why == "":
		why = fmt.Sprintf("the hook exited %d without a reason", exit.ExitCode())
	}
	return why
}

// PlanTask turns a task into a request for a plan, for a read-only call
// (relay agent -plan, the panel's Console in plan mode). With relay's harness
// the call cannot change files; a CLI agent gets only the instruction.
func PlanTask(task string) string {
	return `Plan this task; do not change any files. Read the code you need, then answer with:
1. what the change is and why, in two or three sentences;
2. each file to change and what changes in it;
3. how to test it, naming the tests to add or run;
4. risks or open questions.

Task: ` + task
}
