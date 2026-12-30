---
name: relay
description: Drive relay, a coding-agent orchestrator, to find and do work in a repository with Codex workers on the user's ChatGPT plan. Use when the user asks to have relay work on a repository, survey it, or run a goal; skip for ordinary single edits.
---

# Driving relay from Codex

relay finds the work in a repository (`relay survey`), runs each goal through planner, worker and verifier agents with the project's checks (`relay run`), and leaves the result on a branch for review. Here every agent is Codex signed in with the user's ChatGPT plan, so nothing is billed per token, but the plan's 5-hour and weekly limits apply.

## Before anything

1. `relay version` and `codex login status` must both work; the second must say "Logged in using ChatGPT". If not, stop and tell the user what to install or sign in to.
2. This session must run with full access (`codex --sandbox danger-full-access`): relay starts its own Codex workers, each in its own workspace sandbox, and they need the network. If a relay command fails with a sandbox or network error, stop and ask the user to restart Codex that way. Do not try to work around it.
3. The repository must be clean (`git status --porcelain` empty): relay starts from HEAD and refuses a dirty tree. Never stash or discard the user's changes to make it clean; ask.

## The config

Keep it outside the repository, at `~/.relay/<repo-name>.json`, so the checkout stays clean. If it does not exist:

```sh
mkdir -p ~/.relay
relay setup -cli codex -c ~/.relay/<repo-name>.json -roles all
```

Then add the project's fast checks as `gates` (see "Gates" below), and run `relay trust -c ~/.relay/<repo-name>.json` so relay may run them. Show the user the gates you chose.

## The loop

1. **Find the work.** `relay survey -c <cfg> -goals 3`. Add `-no-checks` if the user says the checks passed recently: the full checks can take ten minutes. Read the printed SURVEY.md path. Report the goals, and the "needs a person" list, to the user.
2. **Pick one goal** with the user, unless they told you to choose. Prefer a goal of size s or m.
3. **Run it.** Use the exact command the survey printed for that goal, for example `relay run -c <cfg> -route solo -goal-file <survey dir>/goal-1.md`. It can take many minutes; let it finish. Run one relay run at a time, and do not edit the repository yourself while it runs.
4. **Report.** The run prints passed or not, the review command (`git diff <base>..relay/<run-id>/integration`) and where its files are. Summarise what changed and whether the gates and the verifier passed. If it did not pass, say why from the output (`relay view <run-id>` makes an HTML timeline).
5. **Stop there.** Do not merge, push, open a pull request or delete branches unless the user asks.

## When the plan runs out

If relay stops with "plan usage limit reached", the work that landed is kept. Tell the user the reset time it printed and that `relay resume -c <cfg> <run-id>` continues after it (flags go before the run id). Do not retry before then.

## Gates

Gates are the checks relay runs on every change. Use the project's fast, reliable ones, and keep each under a few minutes:

```json
"gates": [
  {"name": "typecheck", "run": "npx tsc --noEmit -p .", "timeout_minutes": 5},
  {"name": "related-tests", "timeout_minutes": 8,
   "run": "files=$( { git diff --name-only \"$RELAY_BASE\"...HEAD 2>/dev/null; git diff --name-only HEAD; git ls-files --others --exclude-standard; } | grep -E '\\.(ts|tsx|js|jsx|mts)$' | sort -u); [ -z \"$files\" ] && { echo 'no code files changed'; exit 0; }; npx vitest related --run --reporter=verbose --passWithNoTests --coverage.enabled=false $files"}
]
```

relay sets `RELAY_BASE` to the commit the run started from, so the related tests also run on the merged result, where nothing is uncommitted.

Use `go test -v ./...` for Go and `python -m pytest -q -rA` for Python. Verbose output matters: the verifier must cite tests by name. Leave slow suites (builds, browser tests, whole-suite coverage) to the project's CI.
