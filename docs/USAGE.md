# Using relay

Installing, running, routing and configuring relay. The design behind each piece is in [DESIGN.md](DESIGN.md); the full configuration reference is in [DESIGN.md](DESIGN.md#configuration-reference).

## Install

Download the desktop app or the command-line binary from [Releases](https://github.com/chasehammett/relay/releases): a `.dmg` for macOS, a setup `.exe` for Windows, and a `.tar.gz` for Linux (see [Desktop app](FACTORY.md#desktop-app)). Or build the command:

```sh
go install github.com/chasehammett/relay/cmd/relay@latest
relay version
```

## Run it

In your repository:

```sh
relay init                                   # writes relay.json (planner Claude Code, worker Ergo on Bedrock)
relay doctor                                 # checks git, every agent's binary or credentials, gates, budget, sandbox
relay trust                                  # allow the commands relay.json runs; relay asks again if it changes
relay agent "add rate limiting to /login"    # one agent in this checkout, through relay's harness
relay agent -plan "add rate limiting"        # read-only: a plan, no changes
relay plan "add rate limiting to /login"     # see the plan only
relay run  "add rate limiting to /login"     # plan, implement, verify (-record calls.jsonl to keep it; -route solo|team)
relay team log -follow                       # with "team" on: watch the agents talk while they work
relay view <run-id> -open                    # HTML timeline: every call, retry, fallback and gate, with cost
relay pr   <run-id>                          # push the result and open a GitHub pull request
```

## Find the work

`relay survey` looks at a repository and says what needs doing, before anyone writes a goal:

```sh
relay survey                             # run the project's checks, read its code and plan documents: no model calls
relay survey -goals 5 -focus "security"  # then one read-only planner call turns the findings into goals
relay survey -goals 5 -queue             # and queues them on the factory line
relay run -route solo -goal-file .git/relay/survey/<time>/goal-1.md   # SURVEY.md prints each goal's command
```

The deterministic pass costs nothing and does most of the work:

- **Checks.** It runs `relay.json`'s gates, or each step of a `package.json` test script that chains other scripts (in order, so a smoke test still gets its build), or the stack's test and lint commands. A failing check is the top finding, with the failing tests and the lines that say why. A check that runs out of time is reported as the survey's limit (`-check-timeout`), not as broken code.
- **Plan documents.** Markdown at the root and under `docs/` is split into sections, and a section that describes open work ("not yet implemented", "Open:", "Next:", an unticked box) becomes a finding with those sentences. Plans and status files rank above logs of past sessions; a dated heading from the last few weeks ranks higher.
- **Markers.** TODO, FIXME, HACK and XXX in tracked code, one finding per file.
- **Agent instructions.** Problems the ICM walk test finds (`relay icm check`).

Every finding has a stable id, so a goal can say which findings it covers. With `-goals`, the planner writes each goal with numbered requirements (`R1: ...`, `[regression]` for behaviour that must keep working), a check command, a route (`solo` for one area, `team` for several independent parts) and a size, and lists separately the work only a person can do: an owner's token, a vendor account, an outside test. The call is read-only and stops at `-budget` (default $0.10). Everything is written to `.git/relay/survey/<time>/` (`survey.json`, `SURVEY.md`, `goal-N.md`), which git status ignores.

## What else it does

- **Interrupted, or crashed?** Ctrl-C stops cleanly (agent processes included). A checkpoint is written after every task. `relay resume <run-id>` keeps what landed, checking git itself in case relay was killed between a merge and its checkpoint, and redoes only the rest.
- **Cost.** Bedrock and OpenAI-compatible agents are metered from token usage and checked against `budget_usd` after every model turn. Claude Code is metered when its agent sets `"output": "claude-json"` (the default from `relay init`); other CLI agents count as $0.
- **What happened.** `.git/relay/runs/<id>/` holds `events.jsonl` (every run and task state change), `ledger.jsonl` (every agent call: tokens, cost, duration) and `trace.jsonl` (OpenTelemetry spans), all joined by run, trace and span ids.
- **Replay.** `relay run -record calls.jsonl` saves every agent call and the change it made. `relay run -replay calls.jsonl` plays the run back offline, with no agents, keys or network, so a real run becomes a regression test.
- **Faster gates.** A gate with `"scope": "changed"` runs only on what the task touched: `{packages}` becomes the changed Go packages and `{files}` the changed files. The merged result is always checked with the full gate.
- **Pull requests.** `relay pr` uses `GITHUB_TOKEN`, `GH_TOKEN` or your `gh` login. A run that did not pass verification opens as a draft. [`examples/github-actions/relay-on-label.yml`](../examples/github-actions/relay-on-label.yml) runs relay on any issue labelled `relay` and opens the PR.

## From Claude Code or any MCP client

Experimental, like `relay tune` and `relay spec` below: see [STATUS.md](STATUS.md#experimental). relay serves three tools over stdio: `relay_plan`, `relay_run` (starts a run in the background) and `relay_status`.

```sh
claude mcp add relay -- relay mcp -C /path/to/repo
```

## Run models on this machine

`relay models` finds the models on your computer, runs them in the background and tells relay where they are. An agent with `"serve"` has its model started the first time a run needs it, so you never keep a terminal open for it.

```sh
relay models scan                       # servers answering now, .gguf files, llama-server builds
relay models add dory -model ~/models/Dory2.0-4B-BF16.gguf -port 8080 -ctx 65536
relay models use dory -c relay.json -roles worker   # an agent that runs it, started when needed
relay models ls                         # each model: stopped, starting, ready, exited, or external
relay models start dory                 # start it now and wait until it has loaded
relay models logs dory                  # the end of its server log
relay models stop dory
```

- **What `scan` checks.**
  - The usual ports: 8080 (llama.cpp), 8000 (vLLM), 1234 (LM Studio), 11434 (Ollama) and a few neighbours.
  - The usual folders: `~/models`, llama.cpp's and Hugging Face's caches, LM Studio's folder, and any `~/llama*` folder.
  - Add your own folders with `-dir`. It never walks the whole home folder.
- **How a model runs.**
  - **The command:** `add` saves a profile, and the server runs as `llama-server -m <file> --alias <name> --host 127.0.0.1 --port <port> --ctx-size <ctx> --jinja`. Anything after a bare `--` on the `add` line goes to llama-server as well, such as Dory's loop setting.
  - **The agent spec:** `use` writes `{"type": "openai", "serve": "dory", ...}`. relay fills in `base_url` and `model_id` from the profile.
- **Starting.**
  - The server runs in its own process group, so it keeps running between runs and after relay exits.
  - `start` waits until the model has loaded (llama.cpp's `/health`). A server that dies shows why, from its log.
- **Stopping.**
  - Only servers relay started. A server you started yourself on that port shows as `external`, is used as it is, and is never stopped.
  - Before signalling a process, relay checks that it is still the one it started.
- **In the app:** the Models page has the same tools under Models on this machine. You can scan, save a file, start, stop, or "Use as agent".
- **Where profiles live:** `~/.relay/models` (or `$RELAY_MODELS_DIR`). Starting and stopping works on macOS and Linux; on Windows, relay finds models and uses servers you start yourself.

## One memory for every assistant

`relay memory` keeps one memory that Claude, ChatGPT, Grok and Gemini all read and write, as a custom MCP connector each app signs in to with your passphrase. CLIs on your machine use it over stdio.

```sh
relay memory init                 # your passphrase, shown once
relay memory serve -tunnel        # an https address for the apps (needs cloudflared)
relay memory connect -url https://<that address>   # each app's steps
claude mcp add memory -- relay memory mcp           # a local CLI, no server needed
```

[MEMORY.md](MEMORY.md) covers hosting it at an address that stays put, each app's steps, the tools, and how sign-in is secured.

## Measure it on your own code

Full method: [EVALUATION.md](EVALUATION.md). Use commits from after your models' training cutoff, because older public commits may have been memorised:

```sh
relay mine    -repo . -since 2026-06-01 -out tasks.jsonl
relay qualify -tasks tasks.jsonl -cases ../cases          # can each task's tests tell right from wrong?
relay eval    -tasks tasks.jsonl -cases ../cases -ablate relay.json -chaos relay.json -out results.jsonl
relay report  -results results.jsonl -cases ../cases -out report.md
relay export -results results.jsonl -solver relay      # SWE-bench predictions for independent grading
```

## Let the results pick the routing

 Give `relay eval` a `solo:` baseline for each agent, then:

```sh
relay tune -results results.jsonl -c relay.json -o relay.tuned.json
```

The worker becomes the cheapest agent per resolved task that is not significantly worse than the strongest (exact McNemar test, p < 0.05). The strongest agent becomes the escalation only if it solves tasks the worker misses. Agents that tie form the pool. The evidence table is printed with the advice, and with fewer than 20 paired tasks the advice is marked provisional.

## Describe it to other agent tooling

```sh
relay spec -c relay.json > relay.agentspec.json        # Oracle Open Agent Specification flow
```

## Use a ChatGPT or Claude plan

A coding CLI signed in with a monthly plan does relay's work on the plan, not per token:

```sh
codex login                                  # once, with your ChatGPT account (Plus or above)
relay setup -cli codex -roles all            # add it as codex-login and use it for every role
relay setup -cli codex -roles worker -model gpt-6-luna -replace   # or only for workers, on a lighter model
relay setup -cli claude -roles planner,verifier                   # Claude Code on a Claude plan
relay setup -skill                           # teach Codex to drive relay: installs ~/.codex/skills/relay
```

`relay setup -cli` checks that the CLI is installed, that it is signed in with the plan rather than an API key, and that Codex offers the model (`codex debug models`); the default is `gpt-6.2-sol`. The agent clears the API key variables, so the CLI cannot fall back to billing an API key, runs one call at a time, because a plan's limits are per account, and gives each call 30 minutes. A new config gets the CLI in every role. An existing config keeps everything else; relay re-trusts it only if it was trusted before. The panel's Setup page adds the same agent. When a CLI says its plan's limit is reached ("You've hit your usage limit ... try again at ..."), relay does not retry it: a fallback agent takes over if there is one, and otherwise the run stops after the current wave, keeps what landed, and prints the reset time and the `relay resume` command. [`examples/configs/codex-plus-node.json`](../examples/configs/codex-plus-node.json) is a starting config for a Node or TypeScript app on a ChatGPT plan; keep yours outside the repository, since relay refuses a dirty tree.

**Codex driving relay.** With the skill installed, ask Codex to have relay work on a repository. Start that Codex session with `codex --sandbox danger-full-access`: relay starts its own Codex workers, each in its own workspace sandbox with network access, and a sandboxed session cannot start them.

Every gate gets `RELAY_BASE`, the commit the run started from, so a gate can test what the whole run changed (`git diff --name-only "$RELAY_BASE"...HEAD`), also on the merged result, where nothing is uncommitted.

## Agents and routing

| `type` | runs | key |
|---|---|---|
| `cli` | any headless coding agent (`claude -p`, `codex exec --sandbox workspace-write`, `opencode run --auto`, your own script) | the agent's own login |
| `bedrock` | any Bedrock Converse model (Ergo, Claude, Nova, Kimi, ...) with relay's sandboxed file and shell tools | AWS credential chain |
| `anthropic` | the Anthropic Messages API (Claude with an API key), or any server that speaks it, with relay's tools | `ANTHROPIC_API_KEY`, or `api_key_env` |
| `openai` | any Chat Completions server (OpenAI, OpenRouter, Groq, Together, Ollama, vLLM, ...) with the same tools; `"harness": "claude-code"` or `"codex"` drives the same model with that CLI instead; `extra_body` adds server options, such as pinning OpenRouter to one host | read from an environment variable, never from the file |

```jsonc
"routing": {
  "pool": ["ergo", "kimi", "codex"],       // spread tasks across these, round robin in plan order
  "rotate_on_retry": true,                 // a retry goes to the next model in the pool
  "by_difficulty": { "hard": "claude" }    // the planner tags each task easy, medium or hard
}
```

Ready-made setups in [`examples/configs/`](../examples/configs):

| file | what it sets up |
|---|---|
| `multi-model.json` | CLI agents and Bedrock models together |
| `openai-compatible.json` | hosted OpenAI-compatible APIs |
| `local-only.json` | everything local through Ollama |
| `dory-local.json` | NVIDIA's Dory 2.0 4B through llama.cpp on your machine; [examples/dory](../examples/dory/) is the setup and test plan |
| `mixed-factory.json` | a line mixing a local model, Claude through the Anthropic API, and GPT |
| `unattended-factory.json` | a line built to run unattended: a split station, schedules, a timed approval and a tool hook (`hooks/guard.sh`) |
| `cheap-inference.json` | a local model builds, DeepSeek, Groq and OpenRouter take overflow and hard tasks, Claude plans and verifies |
| `dev-team.json` | a lead, local and Codex builders on a shared channel, Claude Opus as advisor, a proof station and the gardener ([TEAM.md](TEAM.md)) |
| `openrouter-pinned.json` | open models through OpenRouter, each pinned to one host so repeated runs hit the same deployment |

To compare models head to head on your own tasks, run one config per model:

```sh
relay eval -tasks tasks.jsonl -solver relay:ergo.json -solver relay:kimi.json -solver relay:gpt.json
```

When a config has a pool or routes, `-ablate` adds `-single-worker`, `-no-rotation` and `-no-routing` variants. These measure whether pooling and routing pay for themselves, and the report shows which worker landed each task.

## Configuration

```json
{
  "agents": {
    "claude": { "type": "cli", "command": ["claude", "-p", "--permission-mode", "acceptEdits", "--output-format", "json", "{prompt}"],
                "output": "claude-json" },
    "ergo":   { "type": "bedrock", "model_id": "global.amazon.ergo-1.0", "region": "us-east-1",
                "price_in_per_mtok": 1.0, "price_out_per_mtok": 3.0, "timeout_minutes": 30 }
  },
  "roles": { "planner": "claude", "worker": "ergo", "escalation": "claude", "verifier": "claude" },
  "gates": [ { "name": "build", "run": "go build ./..." }, { "name": "test", "run": "go test ./..." } ],
  "max_attempts": 3, "escalation_attempts": 1, "parallel": 3, "max_rounds": 2, "budget_usd": 10,
  "resilience": { "call_retries": 2, "backoff_seconds": 2, "breaker_threshold": 3,
                  "fallbacks": { "ergo": "claude" } }
}
```

- `{prompt}` must be its own argument. It is never passed through a shell.
- Commands starting with `./` resolve against the config file's directory.
- Bedrock uses the standard AWS credential chain.
- Bedrock and OpenAI-compatible agents get file tools confined to their checkout (symlinks included). `"allow_shell": true` adds a `run_command` tool. It sees only PATH, HOME, locale, proxy and toolchain variables (plus any listed in `shell_env`), never your API keys. It is still not a sandbox: it runs as you, so use a container for repositories you do not trust.
- CLI agents run as you, with your environment. Their own permission mode is their safety.
- Full reference: [DESIGN.md](DESIGN.md#configuration-reference).

## The starter config

When a folder has no `relay.json`, the app writes a starter that fits this machine: Codex (or Claude Code) when you are signed in plans, judges and takes escalations, and a model saved with `relay models` does the writing (one already running comes first). If none of these is found, you get the sample config. Set `RELAY_STARTER=sample` to always get the sample.

## Connect providers

`relay connect` lists every provider relay can use and whether it is connected. On the app's Models page, the same list is under **Connections**.

| Provider | How it connects | Who pays |
|---|---|---|
| `codex` (ChatGPT) | signs in with the Codex CLI | your ChatGPT plan |
| `claude` (Claude) | signs in with Claude Code | your Claude plan |
| `openai`, `anthropic`, `gemini`, `xai` (Grok), `openrouter` | an API key | per token |
| `aws` (Bedrock) | the AWS CLI: `aws login` with your console account, or `aws sso login` with IAM Identity Center | your AWS account |

```sh
relay connect gemini                     # paste a key; relay checks it with Google before saving it
relay connect gemini -models             # the models the key can use
relay connect gemini -use gemini-3.6-flash -c relay.json -roles worker
relay connect codex                      # opens the ChatGPT sign-in
relay connect rm gemini                  # forget the saved key
```

A key is saved only after the provider accepts it. It goes in `~/.relay/keys.json` (or `$RELAY_KEYS_FILE`), which only you can read, and never in `relay.json`. Agents and `relay doctor` use a saved key when the environment variable (such as `GEMINI_API_KEY`) is not set, so the desktop app works without a shell profile. A variable you export still wins.

Google stopped serving personal accounts in Gemini CLI on June 18, 2026, so Gemini connects with an API key from AI Studio. Grok connects with an xAI API key.
