<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/relay-lockup.svg">
  <img src="docs/brand/relay-lockup-light.svg" alt="relay" width="420">
</picture>

# relay

**Make your coding agents work together as a team, across models, measured against hidden tests.**

relay puts any mix of coding agents and models on one team. A lead splits the work, builders work at the same time in their own git worktrees and talk to each other on a shared channel, a stronger model answers when one gets stuck, and a verifier needs proof that the change works before it merges. The agents can be:
- coding CLIs: Claude Code, Codex, OpenCode
- any model on Amazon Bedrock, including Ergo
- any OpenAI-compatible API: OpenAI, OpenRouter, Groq, or local Ollama and vLLM
- the Anthropic Messages API, with an API key straight from Anthropic

It survives agents that fail, and it proves whether the orchestration actually works by grading it on real commits whose tests the agents never see.

```
goal ─► Planner ─► tasks + dependencies ─► Workers in parallel git worktrees
                                              │ team channel: notes, file claims, questions, advisors
                                              │ gates fail → retry with the error
                                              │ still failing → escalate to a stronger agent
                                              │ agent down → retry, fallback, circuit breaker
                                              ▼
                                  merged on relay/<run>/integration
                                              │
                     gates + proof + Verifier ─► pass, or fix tasks → next round
```

**Status.** An independent review in December 2026 attacked relay as a distributed system. It caused every failure for real and mutation-tested the suite. It found two cases that reported a wrong pass and eleven other problems. All are fixed, each with a test that reproduces it. A security test in late December attacked the control panel and the agent sandbox and found one hole, a symlink into `.git`, now closed; `make pentest` repeats its 244 attacks in CI. relay asks before running a relay.json you have not trusted, and on Linux can run every command on agent-written code in a bubblewrap sandbox with your keys hidden and the network off. The review, the security test, the fixes and what is still open are in [docs/FINDINGS.md](docs/FINDINGS.md) and [SECURITY.md](SECURITY.md). A first paired smoke benchmark ran relay and a solo agent with the same local Qwen model on one synthetic Go bug: relay's patch passed the hidden tests, although its verifier withheld a pass, and the solo agent hit its turn limit. A second run on a rented RTX 3090 tried Qwen3-Coder 30B and Gemma 4 E4B on three synthetic Go bugs: none of the 12 attempts, relay or solo, changed any code. The models answered in text or their edits failed, and the harness accepted that. It now asks a builder that says it is done without changing a file to try again, keeps the patch of a builder that runs out of turns, and records why each edit failed. A retest on an RTX 5090 with Qwen3-Coder 30B had solo fix the clamp bug in three seconds, while relay lost its own correct fix: it ran older code where the planner could edit the shared checkout, and Git then refused the builder's merge. Current relay keeps planners read-only and clears any stray edits before merging. The attempts and the plan for the next run are in [docs/benchmark-results](docs/benchmark-results/README.md). On December 29, three open models from Google, NVIDIA and OpenAI ran the three small Go bugs through OpenRouter, 135 graded attempts in all. After four harness fixes found in those runs, relay solved every attempt and solo all but one, so bugs this small do not separate the two on accuracy. Relay cost up to three times as much, and the new `solo_first` mode kept relay's checks at 41% to 87% of that. Whether relay beats one agent alone on harder tasks is still unproven. Benchmark cases are now qualified before they count: `relay qualify` rejects tasks whose tests accept a known-bad fix or refuse a valid alternative, or whose text leaks the hidden tests, and the verifier must cite evidence relay can check for each requirement it passes ([EVALUATION.md](docs/EVALUATION.md#qualifying-cases-relay-qualify)). [`scripts/benchmark.sh`](scripts/benchmark.sh) with `MAX=1 SOLO_AGENT=<agent>` runs a small paired comparison.

**Harness.** relay has its own agent loop for models reached through an API, built for open-weight models on vLLM or Ollama. It has targeted edits, grep and ranged reads. It repairs tool calls written as text or with broken JSON, keeps long tasks inside the context window, and runs your gates before the model is allowed to finish. Planners and verifiers get read-only tools, so a judge cannot edit the work it judges, and a `pre_tool_hook` can veto any tool call before it runs. On eight scripted open-model failure modes it passes 8 of 8; relay 0.1's loop passed 1. `relay agent` runs it in your checkout like Claude Code (`-plan` for a read-only plan first), and any open model can also be driven by Claude Code or Codex instead. See [docs/HARNESS.md](docs/HARNESS.md).

**Team.** With `"team": {"enabled": true}`, the agents of a run share a channel, like a dev team's chat:
- **Every agent has a name.** Wren, Finch, Heron, or names you pick, so agents address each other and you can follow who did what.
- **The lead posts the plan.** It says the goal back in its own words first, and every builder sees who is doing what.
- **Files are claimed as they are edited.** A builder about to touch a file a teammate holds is told who, and agrees the change with them instead of colliding at merge time.
- **Notes reach teammates live.** A builder that renames a function tells the others, and they get it after their next tool call.
- **Advisors answer questions.** A cheap local model that is stuck asks a frontier model, read-only and on the run's budget.
- **The verifier reads it all.** It sees the conversation along with the diff.

Claude Code and Codex join from their shell with `relay team`, and you can watch the channel or post to it from the panel's Team tab or `relay team log -follow`. In the simulation, two builders who both need one file coordinate and merge cleanly; the same plan with the channel off conflicts. See [docs/TEAM.md](docs/TEAM.md).

**No proof, no merge.** A `proof` command, usually your full test suite, runs on the merged change and writes its report (a JUnit file, coverage, a log) as evidence. The verifier reads it with the diff, the panel keeps it on the item, and a run or a proof station does not pass without it. A **gardener** watches what reviewers keep sending back and, once a mistake has hit enough items, queues the work to turn it into a lint rule, a test or a gate, so nobody has to say it a third time.

**Software factory.** relay also runs as a line. A queue of work items goes through stations you define: brief, spec, plan review, a human check, a relay build, review, QA and ship. Each station has its own model, and reworks go to stronger ones. A split station breaks an epic into stories that ship in order, schedules add recurring work, a timed approval keeps an unattended line moving, and a daily budget caps what the whole line spends. It runs on open-weight models on your own GPU or a VPS, with a web control panel or a desktop window. See [The software factory](#the-software-factory).

**Cost.** relay treats tokens as a budget. Anthropic agents use prompt caching, and cached tokens from OpenAI, OpenRouter, DeepSeek and vLLM are priced at their discount. Station prompts are sized to the model's context window, so a 32K local model's prompt dropped from about 129,000 characters to 47,700. Claude Code and Codex judges run read-only. Any OpenAI-compatible provider is one `base_url` away. With `solo_first`, one agent tries the whole goal before any planning, checked by the gates and the verifier as usual, and the team takes over only if it does not pass. See [docs/COST.md](docs/COST.md).

**New to relay?** Start with the guide in [`docs/learn/`](docs/learn/README.md). It goes from "what is a coding agent?" to running, changing and measuring relay, in eight short pages with exercises.

## Three things it does

**1. Orchestrate.** A strong model plans and reviews; cheaper models do most of the implementation; your build and test commands decide what passes. Tasks run in dependency waves, each in its own git worktree, and merge into one integration branch. Your checkout is never touched.

Workers can be a **pool** of models:
- tasks are spread across the pool
- a retry can go to a different model
- tasks the planner marks hard go straight to a stronger one

**2. Measure.** `relay mine` turns a repository's git history into tasks with hidden tests, using SWE-bench's construction and grading rules. `relay eval` runs relay, each feature switched off (ablations), single-agent baselines, and chaos scenarios on the same tasks, then reports resolve rates with confidence intervals, cost per resolved task, paired significance tests, and how often relay's own verdict was wrong.

**3. Survive failures.** Failures are handled at several levels:
- **Retries.** Errors are classified: a 429 or a timeout is retried with capped, jittered backoff that honours `Retry-After`; a 401 goes straight to the fallback agent.
- **Breaker.** A per-agent circuit breaker takes a dead endpoint out of the run without punishing an agent for one hard task.
- **Limits.** Every call has a time limit. The budget is checked on every model turn, counting calls still in flight.
- **Crashes.** After a crash, `relay resume` reads git to see which tasks already merged, so none is applied twice.
- **Merges.** A merge that would overwrite another task's change is caught and redone.

Chaos scenarios break each role on purpose and check the one invariant that matters: **a failure never turns into a reported success.**

## See it work in a minute, no API keys

```sh
./examples/script-agents/demo.sh   # one relay run: plan, retry after a failed gate, merge, verify
./examples/eval-demo/demo.sh       # mine tasks, then grade relay and five chaos scenarios
```

The eval demo builds a small Go repository with real history, mines three tasks from it, and grades everything on the hidden tests:

```
## Harness checks
- oracle-gold: 3/3 resolved (must be 100%) PASS
- oracle-delete-tests: 0/3 resolved (must be 0%) PASS
- oracle-empty: 0/3 resolved (must be 0%) PASS

## Resilience (chaos scenarios)
| scenario      | resolved | unbroken baseline | retries | fallbacks | breaker trips | aborted | false accepts |
| planner-blip  | 3/3      | 3/3               | 3       | 0         | 0             | 0       | 0             |
| verifier-down | 3/3      | 3/3               | 3       | 3         | 0             | 0       | 0             |
| worker-down   | 3/3      | 3/3               | 3       | 3         | 0             | 0       | 0             |
| worker-flaky  | 3/3      | 3/3               | 3       | 0         | 0             | 0       | 0             |
| worker-noop   | 3/3      | 3/3               | 0       | 0         | 0             | 0       | 0             |

Invariant PASS: no injected fault produced a reported success that the hidden tests reject.
```

Each fault is recovered by a different mechanism:
- the planner blip and the flaky worker by retries
- the dead worker and the dead verifier by fallbacks
- the silent no-op worker by handing its retry to another model in the worker pool

The demo uses scripted agents, so these numbers show that the machinery works. They are not a claim about any model. Point `relay eval` at real agents for that.

## The software factory

![The control panel working: live tool calls on each card, the floor activity feed, reviews sending builds back](docs/img/factory-live.gif)

```sh
relay setup -write        # pick open-weight models that fit this machine (vLLM on NVIDIA, else Ollama) and wire them in
relay serve               # the line plus the control panel at http://127.0.0.1:7070
relay factory add "Add rate limiting to /login"
```

- **Blueprint.** The stations live in `relay.json`. Each one is an agent call with a playbook, a full relay build, a shell gate, or a human approval. The default follows zstack's route for large work and reads its playbooks from your zstack checkout. Built-in playbooks fill any gaps.
- **Per-station models and a cascade.** A cheap model takes each station's first visit. When a later station sends an item back, the rework goes to the next model in the cascade, with the rejection as feedback.
- **Split big items.** A `split` station asks whether an item fits one build. If not, it becomes stories at the next station, each built, reviewed and shipped on its own, and a story waits for the ones it depends on and starts from their code.
- **Schedules and timed approvals.** `schedules` add an item on a timetable (a nightly dependency update), skipping a turn while the last one is still on the line. A human station with `on_timeout` approves or rejects by itself after a deadline, so the line does not stall overnight.
- **Review panels.** A station can be worked by several agents at once, each in its own checkout, with their verdicts combined by a quorum (all, majority or any). Different models catch different problems; the rework gets every failing reviewer's points.
- **Lessons.** With `"lessons": true`, every rework records the reviewer's specific points against the station the item went back to. That station reads the recent ones before its next item, so a mistake the line was told about once is not paid for again.
- **The blueprint is a graph.** `relay factory graph` draws it as Mermaid or Graphviz. `relay factory lint` warns about shapes that run but probably are not what you meant: a station that can fail with nowhere to send the item, a rework loop that skips the build, a line with nothing that writes code.
- **Flow control.** Each station has a WIP limit. Failed items in a row stop the line (an andon) before they burn through the queue. Any agent can carry a `max_concurrency` limit that matches its server's slots, which keeps a local vLLM or Ollama batch full.
- **Your own hardware.** `relay setup` writes the vLLM compose file or the Ollama settings. Prompts put each station's fixed text first, so vLLM's prefix cache serves it across items.
- **129 skills built in.** gstack, pstack, astack, mstack, zstack's router and ICM Architect ship in the binary. Put any of them on a station from the Skills page, next to your own.
- **GitHub and GitLab.** Queue open issues, or have relay pick up the ones you label, and send finished work back as a pull or merge request.
- **Workflows.** Add test, coverage, lint and security stations with one click, write a CI file for hosted or self-hosted runners, and have the line wait for CI and merge.
- **A vault you can open in Obsidian.** The line writes itself out to `.relay/vault` as an ICM workspace: plain Markdown with properties and `[[wikilinks]]`, a catalog note per folder, stations numbered in order, and each item's documents numbered in the order they were made. A person can browse it in Obsidian's graph view; an agent with no memory of the run can open `AGENTS.md` and walk it.
- **Panel.** The main pages:
  - **Line**: the board, with live tool calls on every card and a floor activity feed.
  - **Item**: the history, rendered documents, the diff, and a live log.
  - **Console**: run one agent on one task and watch the harness work, on its own branch, or ask it for a read-only plan first.
  - **Files**: the vault and the repository in an Obsidian-style explorer, with tabs, a reading view (properties, callouts, tasks, wikilinks, `![[embeds]]`), hover previews, full-text search with matching lines, a tags pane, bookmarks, an outline, backlinks and a local graph. Only files git shows are served, so an ignored `.env` never leaves the machine.
  - **Graph**: a force-directed graph of the line (stations, agents, items and the files they changed), of the notes and their links, or of the folder structure. Whatever is being worked on glows, with light running along the links that carry it. Hover a node to open it; zoom out for a summary of each region, zoom in for a card on every node.
  - **Blueprint**: a diagram, the lint, and an editor.
  - **Models** and **Stats**: per station, model and harness, including how often a pass was later sent back, and the lessons.

  <kbd>⌘K</kbd> opens a command palette, <kbd>⌘O</kbd> a quick switcher over every file and <kbd>⌘⇧F</kbd> search. Themes: Void (the default), Eclipse, Abyss and Daylight, plus Obsidian and Amber, which follow your system's light mode; the Theme button switches them. It binds to loopback by default; anywhere else it requires a token. The [desktop app](docs/FACTORY.md#desktop-app) for macOS, Windows and Linux opens the same panel in a native window.

The keyless demo runs the whole line against a scripted open model behind an OpenAI-compatible API, so every station goes through relay's harness: `sh examples/factory-demo/demo.sh`. Details are in [docs/FACTORY.md](docs/FACTORY.md), and the model catalog, with sources, is in [docs/MODELS.md](docs/MODELS.md).

## Use it

Download the desktop app or the command-line binary from [Releases](https://github.com/chasehammett/relay/releases): a `.dmg` for macOS, a setup `.exe` for Windows, and a `.tar.gz` for Linux (see [Desktop app](docs/FACTORY.md#desktop-app)). Or build the command:

```sh
go install github.com/chasehammett/relay/cmd/relay@latest
relay version
```

Then, in your repository:

```sh
relay init                                   # writes relay.json (planner Claude Code, worker Ergo on Bedrock)
relay doctor                                 # checks git, every agent's binary or credentials, gates, budget, sandbox
relay trust                                  # allow the commands relay.json runs; relay asks again if it changes
relay agent "add rate limiting to /login"    # one agent in this checkout, through relay's harness
relay agent -plan "add rate limiting"        # read-only: a plan, no changes
relay plan "add rate limiting to /login"     # see the plan only
relay run  "add rate limiting to /login"     # plan, implement, verify (-record calls.jsonl to keep it)
relay team log -follow                       # with "team" on: watch the agents talk while they work
relay view <run-id> -open                    # HTML timeline: every call, retry, fallback and gate, with cost
relay pr   <run-id>                          # push the result and open a GitHub pull request
```

- **Interrupted, or crashed?** Ctrl-C stops cleanly (agent processes included). A checkpoint is written after every task. `relay resume <run-id>` keeps what landed, checking git itself in case relay was killed between a merge and its checkpoint, and redoes only the rest.
- **Cost.** Bedrock and OpenAI-compatible agents are metered from token usage and checked against `budget_usd` after every model turn. Claude Code is metered when its agent sets `"output": "claude-json"` (the default from `relay init`); other CLI agents count as $0.
- **What happened.** `.relay/runs/<id>/` holds `events.jsonl` (every run and task state change), `ledger.jsonl` (every agent call: tokens, cost, duration) and `trace.jsonl` (OpenTelemetry spans), all joined by run, trace and span ids.
- **Replay.** `relay run -record calls.jsonl` saves every agent call and the change it made. `relay run -replay calls.jsonl` plays the run back offline, with no agents, keys or network, so a real run becomes a regression test.
- **Faster gates.** A gate with `"scope": "changed"` runs only on what the task touched: `{packages}` becomes the changed Go packages and `{files}` the changed files. The merged result is always checked with the full gate.
- **Pull requests.** `relay pr` uses `GITHUB_TOKEN`, `GH_TOKEN` or your `gh` login. A run that did not pass verification opens as a draft. [`examples/github-actions/relay-on-label.yml`](examples/github-actions/relay-on-label.yml) runs relay on any issue labelled `relay` and opens the PR.

**Experimental.** The tools below work and are tested, but they are frozen until the benchmark exists, because they add surface without strengthening the central claim: `relay mcp`, `relay tune`, `relay spec` and the issue-label workflow.

Use it from Claude Code, or any MCP client. relay serves three tools over stdio: `relay_plan`, `relay_run` (starts a run in the background) and `relay_status`.

```sh
claude mcp add relay -- relay mcp -C /path/to/repo
```

Measure it on your own code. Use commits from after your models' training cutoff, because older public commits may have been memorised:

```sh
relay mine   -repo . -since 2026-06-01 -out tasks.jsonl
relay eval   -tasks tasks.jsonl -ablate relay.json -chaos relay.json -out results.jsonl
relay report -results results.jsonl -out report.md
relay export -results results.jsonl -solver relay      # SWE-bench predictions for independent grading
```

Let the results pick the routing. Give `relay eval` a `solo:` baseline for each agent, then:

```sh
relay tune -results results.jsonl -c relay.json -o relay.tuned.json
```

The worker becomes the cheapest agent per resolved task that is not significantly worse than the strongest (exact McNemar test, p < 0.05). The strongest agent becomes the escalation only if it solves tasks the worker misses. Agents that tie form the pool. The evidence table is printed with the advice, and with fewer than 20 paired tasks the advice is marked provisional.

Describe it to other agent tooling:

```sh
relay spec -c relay.json > relay.agentspec.json        # Oracle Open Agent Specification flow
```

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

Ready-made setups are in [`examples/configs/`](examples/configs): mixed CLI and Bedrock (`multi-model.json`), hosted OpenAI-compatible APIs (`openai-compatible.json`), fully local through Ollama (`local-only.json`), a factory that mixes a local model, Claude through the Anthropic API and GPT in one line (`mixed-factory.json`), and a line built to run unattended, with a split station, schedules, a timed approval and a tool hook (`unattended-factory.json`, with its hook in `hooks/guard.sh`), and a cheap line: a local model builds, DeepSeek, Groq and OpenRouter take overflow and hard tasks, and Claude plans and verifies (`cheap-inference.json`), and a dev team: a lead that splits the work, local and Codex builders on a shared channel, Claude Opus as the advisor, a proof station that keeps the test report, and the gardener (`dev-team.json`, see [docs/TEAM.md](docs/TEAM.md)), and open models through OpenRouter, each pinned to one host so repeated runs and benchmark arms hit the same deployment (`openrouter-pinned.json`). To compare models head to head on your own tasks, run one config per model:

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
- Full reference: [docs/DESIGN.md](docs/DESIGN.md#configuration-reference).

## How it compares

Several open-source projects coordinate coding agents. Each does something relay now borrows:

| project | what relay took from it | where in relay |
| --- | --- | --- |
| [OpenHands Agent Canvas](https://github.com/OpenHands/OpenHands) | agents that run on a schedule | factory `schedules` |
| [Gas Town](https://github.com/gastownhall/gastown) and [Gas City](https://github.com/gastownhall/gascity) | convoys of related work; orders that run formulas on a timetable | `split` stations and `after` order; `schedules` |
| [BMAD Method](https://github.com/bmad-code-org/BMAD-METHOD) | sharding a large spec into stories a builder can finish | `split` stations |
| [GSD Core](https://github.com/open-gsd/gsd-core) | discuss, plan, execute in parallel waves with fresh context, verify, ship | relay already worked this way: planner, waves of workers in their own worktrees, verifier, `relay pr` |
| [OpenCode](https://github.com/anomalyco/opencode) | a read-only plan mode beside the build mode | `relay agent -plan`, `/plan` and `/build` |
| [Goose](https://github.com/aaif-goose/goose) | recipes and scheduled runs | `schedules`; the skill library covers reusable instructions |
| [StrongDM Attractor](https://github.com/strongdm/attractor) | a pre-tool hook that can veto a call; a human gate with a default on timeout; the pipeline as a checked graph | `pre_tool_hook`; `on_timeout`; `relay factory lint` |

What relay keeps that most of these leave to the model: deterministic gates decide what passes, every claim of success is checked against hidden tests (`relay eval`), and failures are classified, retried, fallen back and broken out of the run so a fault never becomes a reported success.

## Standards it follows

| standard | where |
|---|---|
| [OpenTelemetry GenAI semantic conventions](https://github.com/open-telemetry/semantic-conventions-genai) | every run emits `invoke_workflow` / `plan` / `invoke_agent` spans to `.relay/runs/<id>/trace.jsonl`, and to any OTLP backend when `OTEL_EXPORTER_OTLP_ENDPOINT` is set |
| [Oracle Open Agent Specification](https://blogs.oracle.com/ai-and-datascience/post/introducing-open-agent-specification) | `relay spec` exports the pipeline as an Agent Spec Flow; CI checks that Oracle's `pyagentspec` SDK loads it |
| [SWE-bench](https://www.swebench.com) task and prediction formats | `relay mine` writes SWE-bench-shaped instances; `relay export` writes predictions the official harness can grade |

## Project layout

Grouped by what each part does. Every package starts with a comment saying what it is for, and big parts are split one file per job (the factory, for example: `foreman.go` runs the line, `dispatch.go` starts items, `routing.go` decides where a finished visit goes, `decisions.go` holds approvals).

```
cmd/relay/              the CLI: one cmd_*.go file per command, helpers beside the command that uses them

Running agents
internal/agent/         the Agent contract; relay's harness (loop, tools, repair, context, sandbox, team tools);
                        CLI, Bedrock, OpenAI-compatible and Anthropic adapters
internal/pipeline/      a run: planner, parallel workers, verifier, resilience, tracing, team, proof
internal/workspace/     git worktrees and the integration branch
internal/gates/         the build, test and lint commands that decide pass or fail
internal/proof/         the proof command and the evidence it leaves
internal/team/          the channel agents working at the same time share: messages, claims, names, advisors

The software factory
internal/factory/       work items through stations: the foreman, dispatch, routing, decisions, splits,
                        schedules, lessons, the gardener, the daily budget, test proof, the Orchestrator,
                        the vault, playbooks, stats
internal/forge/         GitHub and GitLab: issues in, pull and merge requests out
internal/workflows/     ready-made stations and CI files for a repository
internal/skills/        the bundled skill packs and the skill library

The panel and the desktop app
internal/server/        the panel's JSON API, one file per area, and its web UI in ui/ (core.js plus one file per page)
internal/panel/         opens a repository's line and serves the panel, for relay serve and the desktop app
internal/notes/         reads Markdown the way Obsidian does: properties, tags, wikilinks, link resolution
desktop/                the native desktop app (Wails): its own Go module around internal/panel

Configuration and safety
internal/config/        relay.json: the schema, validation and building agents from it
internal/trust/         asks before running a relay.json you have not trusted
internal/redact/        masks secret values before anything is written or sent
internal/runrecord/     a run's checkpoint, its RUN.md view and its RunOutcome/v1 records
internal/doctor/        the checks behind relay doctor
internal/models/        hardware detection, the open-weight model catalog, vLLM and Ollama setup

Measuring
internal/eval/          the evaluation harness: mining, grading, solvers, chaos, statistics, report
internal/ledger/        what each agent call cost and how it ended
internal/tune/          routing advice from solo baselines
internal/view/          a run as one HTML timeline
internal/telemetry/     OpenTelemetry setup and attribute names
internal/agentspec/     the Oracle Agent Spec export

Shared
internal/clip/          shortens text for logs and prompts without splitting a character

docs/                   learn/ (start here), DESIGN.md, TEAM.md, HARNESS.md, FACTORY.md, COST.md, SIMULATION.md,
                        MODELS.md, EVALUATION.md, RESILIENCE.md, FINDINGS.md
examples/               keyless demos (script-agents, eval-demo, factory-demo, fakemodel), the multi-agent simulation (sim),
                        the real-world pack, configs, a GitHub Actions workflow, the offline verification prototype
scripts/                benchmark.sh, recorded-run.sh, the pentest, the docs, license-header and notices checks
```

`internal/pipeline/doc.go` and `internal/eval/doc.go` map each file to its stage.

## Testing

```sh
make check     # gofmt, go vet, go test -race -cover
make lint      # staticcheck (all checks), errcheck, govulncheck, complexity budget, doc references
make sim       # 26 multi-agent factory scenarios against scripted model personas
make pentest   # attack a running panel: tokens, cross-site, DNS rebinding, traversal, symlinks, team channel, proof files
```

Both run in CI. Lint is clean:
- staticcheck runs with every check enabled;
- errcheck allows no unchecked errors, and deliberate ignores are written as `_ =` with a reason;
- govulncheck finds no known vulnerabilities on the pinned toolchain;
- no non-test function exceeds a cyclomatic complexity of 15;
- every file, function, test, `relay` command, flag and config key the docs mention exists (`scripts/check_docs.py`).

Every package has tests, all run under the race detector. The CLI is tested end to end by building the binary and running it.
- **Pipeline tests:** run on real git repositories with scripted agents.
- **Harness tests:** a purpose-built repository whose history covers every mining rule: a new function, a bug fix, a flaky test, docs-only, tests-only and no-op commits. Adversarial solvers rewrite hidden tests, delete tests, introduce regressions, and try to read the fix from git history.
- **Chaos tests:** take down each role on purpose.
- **OpenAI adapter and GitHub client:** tested against fake servers that speak the real wire formats.
- **Real-world pack:** five projects in Python, JavaScript, Rust, Go and Java, each with a real bug, visible tests and hidden tests, run through a Claude line (Haiku, Sonnet, Opus) or any other config. See [examples/realworld](examples/realworld/README.md).
- **Multi-agent simulation:** 26 scenarios drive the real binary through factory lines with many agents at once, building a Go module whose tests run at every gate. Scripted personas speak both the OpenAI and Anthropic APIs, write tool calls in every sloppy format, error, rate-limit, die, review leniently or strictly, forget verdicts, and write code that fails its tests. The scenarios cover tests caught and fixed inside a call, bad code blocked, cascades, panels under each quorum, fallbacks, the andon, load under concurrency caps, compaction, and epics split into stories that ship in order, two builders coordinating on the team channel against a control with it off, and checks confined to a sandbox. The first run found five bugs, now fixed. Every shipped branch is then checked out and tested again without trusting relay. See [docs/SIMULATION.md](docs/SIMULATION.md).
- **Harness:** eight open-model failure modes over HTTP (all pass; relay 0.1 passed one), repair rules, compaction that never sends a turn over the window, and checks inside the loop. `relay agent` is tested on the built binary.
- **Factory:** the whole line, rework through the cascade, the andon, WIP limits, cancellation and crash recovery, on real git repositories, with the real pipeline as a station. Panels under each quorum, a panelist that errors, lessons reaching the next item, and a vault whose every wikilink resolves. The panel's API is tested over HTTP, including token checks, config edits that must validate before they write, and an explorer that will not serve an ignored `.env`, a path with `../` or a symlink out of the checkout.
- **MCP server:** tested in memory and over stdio against the built binary, with the official Go SDK client.
- **Interruption and crashes:** a binary test sends Ctrl-C mid-run and resumes; another simulates a kill between a merge and its checkpoint and checks the task is not applied twice.
- **State machine:** every pipeline test fails on an illegal run or task state transition.
- **Mutation testing:** 36 deliberate breaks of the orchestration logic, one at a time; the suite catches 35, and the last is provably equivalent. See [docs/FINDINGS.md](docs/FINDINGS.md#mutation-testing).

Bugs found and fixed:
- **During development:** relay accepted a "success" that changed nothing; parallel `git worktree` calls collided on git's lock files; a task cut off by Ctrl-C was recorded as failed; a cancelled CLI agent's children held its output pipe open. See [docs/DESIGN.md](docs/DESIGN.md#bugs-the-evaluation-found).
- **By the independent review:** a merge conflict that silently overwrote another task's change; a crash between a merge and its checkpoint that made resume apply a task twice; time limits, budgets and backoff that did not hold; a sandbox escape through symlinks; secrets in logs. Each now has a test that reproduces it. See [docs/FINDINGS.md](docs/FINDINGS.md).

## Docs

- [DESIGN.md](docs/DESIGN.md): architecture and the reasoning behind each decision
- [HARNESS.md](docs/HARNESS.md): relay's agent loop, what it repairs, other harnesses on the same model, `relay agent`
- [FACTORY.md](docs/FACTORY.md): the software factory, the control panel, the desktop app, and running on your own hardware
- [SIMULATION.md](docs/SIMULATION.md): 26 multi-agent scenarios against scripted model personas, their results, and the bugs they found
- [MODELS.md](docs/MODELS.md): the open-weight model catalog and where each figure comes from
- [EVALUATION.md](docs/EVALUATION.md): how tasks are mined and graded, and how to read the report
- [RESILIENCE.md](docs/RESILIENCE.md): failure handling, chaos scenarios and the safety invariant
- [TEAM.md](docs/TEAM.md): agents working at the same time as a team: the channel, file claims, advisors, proof and the gardener
- [COST.md](docs/COST.md): prompt caching, prompt budgets, cheaper providers, and how to measure cost per resolved task
- [FINDINGS.md](docs/FINDINGS.md): the independent review and the security test, every finding, its fix and its test
- [SECURITY.md](SECURITY.md): how to report a vulnerability, and what relay does and does not protect
- [CHANGELOG.md](CHANGELOG.md): what changed in each release

## Offline verification prototype

The [Milestone A prototype](examples/offline-verification/README.md) documents and tests a local, isolated verification worker, task grants, and review evidence contracts.

## License

Copyright 2026 Chase Hammett. relay is licensed under the Apache License 2.0: see [LICENSE](LICENSE) and [NOTICE](NOTICE). Every source file carries the same notice. The skill packs and fonts relay bundles keep their own licenses (MIT and the SIL Open Font License, listed in NOTICE), and the Go modules compiled into the binaries are listed with their licenses in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
