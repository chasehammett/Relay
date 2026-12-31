# Changelog

Versions follow [Semantic Versioning](https://semver.org). Before 1.0, a minor release (0.x.0) adds features and may change configuration, and a patch release (0.x.y) only fixes things. The tag drives every build: the command-line binaries, the desktop apps and their installers all print the tag's version.

## v0.22.1

### Fixed
- A verdict station rejected answers in its own playbook's format. A line that only mentions the verdict ("**Verdict reasoning:** ...", a "## Verdict" heading) stopped the reader before the real `VERDICT: PASS` line, so every plan-review in that format failed with "the answer has no VERDICT line". Such lines are now prose; "Final verdict:" and an en or em dash separator are read too. An unclear verdict line is still never a pass. The plan-review playbook's line is now "Reasoning".
- A read-only call (a review, a plan) on a small model could read the same files until the turn limit: each compaction lost what it had read, since its notes were built around files changed, and the note said "the files on disk reflect it". Compactions now carry one list of the files already read, the notes ask for findings, the third read of a file is told the notes cover it, and a read-only call that loses its context three times is asked for its answer. New stats: summaries, drops, rereads, wrap_ups.
- A CLI agent (Codex, Claude Code) whose answer has no verdict, or whose split is unusable, is asked once more with its previous answer instead of failing the visit. relay's own harness already asked inside the call; a CLI agent only returns its final text.

## v0.22.0

### Added
- `resilience.auto_fallback`: when an agent fails (a refused key, a billing or plan limit, a server that is down), relay tries the config's other agents, cheapest first: plans and local models, then API models by price. It applies to relay stages and agent stations, after any explicit `fallbacks`, and builds each candidate only when it is reached. Switch it on from the Models page; starter configs from the desktop app have it on.
- Clicking outside the item panel closes it, as Escape does. Clicking another card switches to that item.

### Fixed
- The Gemini connection no longer promises a free tier: Google refuses some projects without billing.

## v0.21.3

### Fixed
- The Line no longer shifts sideways while a station runs. The running card's latest-event line set the column's width, so every long event widened the station and every short one narrowed it, moving the stations beside it. The line now fills the card and cuts off with "…".
- Floor activity shows each event on one line (the full text on hover), so a new event moves the list one even step, and the list holds still while the pointer is over it ("paused · N new"); moving away catches up.

## v0.21.2

### Added
- The agent editor on Models has Max output tokens and Max turns fields, and the agents table shows each agent's output limit next to its context.

### Fixed
- The agent editor's Type list had no "anthropic", so saving an Anthropic agent turned it into an openai one.

## v0.21.1

### Fixed
- An answer cut off at the output limit kept only its last piece: the part written before the cut was lost. Both halves now make the answer. A station's answer is asked to continue where it stopped without reading more files, instead of being told to use edit_file.
- Agents added for a local model get an output limit of a quarter of its context (8192 to 32768 tokens) instead of 8192, since a thinking model's thinking comes out of the same limit.

## v0.21.0

### Added
- Station agent pickers on the Blueprint and the role pickers on Models also list connected providers and saved local models. Picking one adds its agent and selects it; for an API key provider you choose the model first. If the model list cannot be fetched, you can type the model id.

### Fixed
- The Floor activity list holds the row you are reading while events stream in; it no longer jumps by a row each time an old event drops off the end.
- "choose an agent…" is a hint you cannot pick, and a relay station's blank choice now says "use the worker role".

## v0.20.0

### Fixed
- In the desktop app, links (sign-in pages, key pages, changes) open in your browser, and the page copies through relay. A project's page sits in a frame that can do neither itself.
- AWS sign-in uses `aws login` (your AWS console account in the browser, AWS CLI 2.32+) unless a profile uses IAM Identity Center, which keeps `aws sso login`. The old first step, `aws configure sso`, asked for a start URL most accounts do not have.
- The AWS sign-in dialog's Done button closes at once; the connection check no longer waits on the cloud metadata lookup.

### Added
- A Copy button on every command line and code block.

## v0.19.0

### Added
- `relay connect` and the app's Connections panel: sign in to ChatGPT (Codex), Claude and AWS Bedrock, or add an API key for OpenAI, Anthropic, Gemini, xAI Grok or OpenRouter. Each key is checked with its provider before it is saved, then kept in `~/.relay/keys.json` (mode 0600), never in `relay.json`. **Add agent** puts any connected model into the config.
- Agents and `relay doctor` read keys saved with relay when the environment variable is not set, so the desktop app finds them.

## v0.18.0

### Changed
- New folders get a starter config that fits the machine: Codex (or Claude Code) when signed in plans and judges, and a saved local model writes. With nothing found, the sample stays. `RELAY_STARTER=sample` always uses the sample.
- Every text field and dropdown in the app is the same height (38px), with a drawn dropdown arrow, so the desktop app no longer draws native-size dropdowns.
- **The default line's stations have full playbooks of relay's own.** office-hours, spec, plan review (autoplan), review and QA were a paragraph each. Each is now a complete method written for relay's stations: a throwaway checkout, an answer that is the deliverable, and only the repository's own commands. That makes them work on any agent, small local models included. gstack's versions, bundled until now as the fallback for a few of them, call gstack's own tools and section files, which relay does not ship. See [FACTORY.md](docs/FACTORY.md).

## v0.17.0 (December 30, 2026)

### Added
- **`relay models`: find the models on this machine and run them.**
  - `scan` finds servers answering on the usual ports, `.gguf` files in the usual folders, and llama-server builds.
  - `add` saves a model with its server; `start`, `stop` and `logs` run it in the background with health checks; `use` adds an agent that runs it.
  - An agent with `"serve": "<model>"` has its model started the first time a run needs it, with `base_url` and `model_id` filled in. `relay doctor` reports such a model as stopped, loading or running instead of unreachable.
  - The Models page has the same under Models on this machine: scan, save, start, stop, "Use as agent".
  - relay never stops a server it did not start, and checks a process is still its own before signalling it.
- **Desktop project tabs.** Open separate repositories across the top of the desktop window. Switching keeps each Line running, and saved tabs reopen on selection after an app restart.
- **Dory 2.0, to try.** [examples/dory](examples/dory/) is a step-by-step task for a coding agent on a Mac: build llama.cpp with Dory support, serve NVIDIA's Dory 2.0 4B locally, check that it calls tools, then run the memory test and a head-to-head. [`examples/configs/dory-local.json`](examples/configs/dory-local.json) points relay at it.
- `dory-local.json` has Dory write the code and Codex on a ChatGPT plan verify it. In a smoke test, Dory fixed a bug correctly as the worker but could not deliver a usable verdict as the verifier.
- `examples/memorysim` takes `-base-url` and `-key-env`, so it can test a local OpenAI-compatible server for free.

## v0.16.2 (December 30, 2026)

### Fixed
- Clicking a skill on the Skills page no longer moves it to the bottom of the list. The list keeps its place when the page redraws, and scrolls only when the open skill is out of sight. On a narrow window, the page also moves to the skill's text. The issue list on the Repo page keeps its place the same way.
- `examples/configs/codex-plus-node.json` gains a `style` gate: Prettier and ESLint on the changed files. In a head-to-head on a private app, relay's result passed the type check and related tests but failed the project's `npm test` on one unformatted file.

## v0.16.1 (December 30, 2026)

### Fixed
Found by running real models from Anthropic, OpenAI, xAI and Google against the server ([examples/memorysim](examples/memorysim/)):
- **A fact that changes now replaces the old one.** `memory_save` returns related memories, so a model told "we moved" retires the old address instead of keeping both. `memory_forget` takes `replace_with`, so "forget Go, we're switching to Rust" is one call; a model that forgot and promised to save often never did.
- **Searches that find nothing widen.** Tags a model guessed are dropped, then the newest memories come back with a note. A model that searched "language preference" and found no word match had answered from general knowledge instead of the saved fact.
- **Planted instructions.** Saves and updates that read like instructions to an assistant are refused. One already stored is returned with a caution and marked `(!)` by `relay memory search`.
- The server's instructions now say to keep one current version of each fact, never to report a save that did not happen, and not to save passing moods.

## v0.16.0 (December 30, 2026)

### Added
- **`relay memory`: one memory for every assistant.** `relay memory serve` puts it on the web as an MCP server that Claude, ChatGPT, Grok and Gemini add as a custom connector. Each app signs in with OAuth 2.1 (discovery, dynamic client registration, PKCE, rotating refresh tokens) and your passphrase. `relay memory mcp` serves the same store over stdio to Claude Code, Codex and Gemini CLI. Apps get four tools (search, save, update, forget), the same instructions for using them, and each memory records which app saved it. `-tunnel` starts a Cloudflare quick tunnel for an https address; `examples/memory` has a Dockerfile and a Render Blueprint for one that stays put. From a shell: `init`, `connect`, `add`, `search`, `forget`, `import`, `export`, `token`, `apps`, `signout`. See [MEMORY.md](docs/MEMORY.md).

## v0.15.2 (December 30, 2026)

### Fixed
- `relay doctor` warned that a gate starting with a shell assignment (`files=$(...)`) was not on PATH. It now skips leading `VAR=value` words and does not guess at shell syntax.

## v0.15.1 (December 30, 2026)

### Added
- **`relay setup -cli codex|claude`** adds a CLI signed in with a ChatGPT or Claude plan as an agent from the terminal, with `-model` (checked against Codex's own list) and `-roles`. It was only in the panel before.
- **A Codex skill for driving relay** (`relay setup -skill`, into `~/.codex/skills/relay`): check the sign-in and the sandbox, keep the config outside the repository, survey, run one goal, report, and never merge or push unasked.
- **Plan limits stop a run cleanly.** A CLI that says its plan's usage limit is reached is not retried; a fallback takes over, or the run stops with the reset time and the `relay resume` command.
- **`RELAY_BASE`** is set for every gate: the run's base commit, so "tests related to what changed" also covers the merged result.
- `examples/configs/codex-plus-node.json`: every role on Codex with a ChatGPT plan, with a type check and related-tests gates.
- The commands a survey prints for each goal now include the config and the goal file's full path, and the resume hints include `-c`.

### Fixed
- The panel's plan-signed-in agent was tuned for a sign-in check, not for work: a 2-minute timeout, Codex's cheapest model at low effort, and Claude Code capped at 4 turns. It now allows 30 minutes, uses `gpt-6.2-sol` for Codex and the account's default for Claude Code.
- Gates and agent shells now pass `PLAYWRIGHT_BROWSERS_PATH` and other browser and certificate paths, so a project's Playwright tests run under relay.

## v0.15.0 (December 29, 2026)

### Added
- **`relay survey` finds the work in a repository.** It runs the project's checks, reads plan and status documents for open work, collects code markers and checks the agent instructions, all without a model. With `-goals`, one read-only planner call turns the findings into goals with numbered requirements, a check command and a solo or team route, plus a list of what only a person can do; `-queue` puts them on the factory line. See [USAGE.md](docs/USAGE.md#find-the-work).
- Gates read test names from their whole output, before it is clipped, including failing Vitest and Jest marks and TAP from `node --test`. A failed gate carries a digest (the failing tests and the lines that say why) that retries read first.

### Changed
- **The verifier's prompt follows the evidence mode.** In strict mode it used to say a passing gate was enough, then the verdict was overruled for citing one. It now asks for a named test or proof artifact, and lists the tests nearest the change first.
- **A solo_first run whose solo worker never passed the gates stops there** instead of paying a team of the same workers to repeat it (0 of 6 rescued on the private app benchmark, at half the run's cost). `team_after_failed_solo` restores the old behaviour. The team still takes over when solo's work landed and the verifier refused it.

### Changed
- **Relay's records moved out of the working tree, into `.git/relay/`.** Run reports, events and ledgers, the factory line and its vault, and surveys used to live in `.relay/`, where a project's own checks scan: `prettier --check .` failed on relay's JSON on a real app. Worktrees stay in the checkout, under `.relay/wt/`, so Node and TypeScript find `node_modules` and Jest finds tests; TypeScript and Vitest skip the dot-folder. An older checkout's line moves on first open; old runs are still found by `relay view`, `resume`, `pr` and `team`.

### Fixed
- **A looping model ran up the bill.** On a real app, one attempt sent two dozen failing writes and read a million input tokens before its turn limit. The harness now tells the model when a tool call was cut off at the output limit, warns after four failures in a row and ends the call after eight, keeping its patch. Failed calls' errors are in the trace, and `report.json` carries the run's harness totals (`builders`).
- Eight state files were written through a fixed `name.tmp`, so two writers at once could rename each other's temporary file away, and none synced. All file writes now go through `internal/fileio`.
- The replay recorder read git's standard error into recorded patches, so a warning could corrupt a replay. Every package now runs git through `workspace.Git`, which keeps it out.

## v0.14.0 (December 29, 2026)

The fixes the v0.13 benchmark called for.

### Changed
- **Strict evidence is the default.** A satisfied requirement needs a line the change made and a named test seen in a gate's output, or a proof artifact; a passing gate on its own no longer counts, because it says nothing about which behaviour it checked. `"verifier_evidence": "lenient"` restores the old rule. The evidence list now names the tests the gates ran (Go, Vitest, Jest and pytest output), and the example configs and `relay init` use gates that print test names (`go test -v`).
- A requirement marked `[regression]` (existing behaviour that must keep working) is shown by a named test that ran, with no changed line needed.
- `relay eval -cases` gives solvers the case's numbered requirements after the task text, so they see the interface and behaviour the hidden tests check; qualification leak-checks that whole text.

### Added
- **`interface_unstated`.** Qualification flags a case whose hidden tests call a function or import a file the gold fix creates while the text a solver reads never names it: a correct fix with another name would fail.
- **The calc benchmark is reproducible**: `examples/benchmarks/calc/build.sh` builds it with fixed commits, every hidden test checks several values, and its case files ship with it. The old version had two tasks that accepted a hardcoded fix.
- **`relay regrade`** grades recorded patches again under the current rules, with no model calls.
- **ICM for every agent.** `internal/icm` finds a repository's instructions wherever a tool keeps them (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, Copilot, Cursor, Windsurf, `CONVENTIONS.md`), follows `@` imports, and runs the walk test. Models relay drives through its harness now get the entry file in their system prompt and each folder's `CONTEXT.md` contract the first time they touch it, as CLI agents read their files natively. `relay icm check` and `relay icm pointers` bring this to any repository; relay's repository and the vault carry pointers for Claude Code, Gemini CLI, Copilot, Cursor and Windsurf.
- **`scripts/cover.sh`** measures statement coverage across packages and through the binary the CLI tests run, and lists each package's uncovered statements.

### Fixed
- **A planner that never gave a usable plan ended the run with nothing.** One worker now takes the whole goal instead.
- **A solver's own new test file could break grading**: a test named like a hidden one stops Go compiling. Test files a solver creates are now set aside when grading (edits to existing tests still count). Regrading the v0.14 calc results turned two such "failures" into the passes they were.
- **A Line run's team stats were empty.** On the shared floor channel agents join under pool names, so counting by the item's prefix matched nothing, and advisor answers given through `relay team ask` were not charged to the run. Members are now found by the seat they joined for.
- Stopping a panel console session while it was still checking out reported `failed`; it now reports `stopped`.
- Statement coverage rose from 80.5% to about 90%. The test-proof gate is now tested off Apple Silicon with a stand-in worker.

## v0.13.0 (December 29, 2026)

### Added
- Case files record every graded test at base, pre and post. Qualification reruns the base state and marks a case `state_drift` (inconclusive) when a FAIL_TO_PASS test passes without the fix or a PASS_TO_PASS test fails at base.
- Events carry a content-digest `id`, and a verdict can cite `event:<id>`; relay checks it against the events the run recorded.
- When the goal numbers its requirements (`R1:`), each finding carries the goal's exact words, so a verdict cites the instruction itself.
- Reviews take `-confidence high|medium|low` and `-link` to a recording, beside the justification.
- **The vault follows ICM more closely.** Every station note is a contract (Inputs, Process, Outputs, Check), every finished visit has a `check:` line (`pass` or `fail: <why>`), and `CLAUDE.md` and `GEMINI.md` point at `AGENTS.md`.
- **The repository is an ICM workspace.** A root `AGENTS.md` routes each kind of task to a folder, `CLAUDE.md` points at it, and nine working folders carry a `CONTEXT.md` contract. The docs check enforces the structure.

### Changed
- The verifier prompt shows the text of each changed line, and the default evidence mode accepts a citation within two lines of a change (strict mode still wants the line). A benchmark verdict had cited the line after the fix.
- The README is short: what relay does, a quick start, the demo and the docs. Status and benchmark history moved to `docs/STATUS.md`, usage and configuration to `docs/USAGE.md`, layout and testing to `CONTRIBUTING.md`, the comparison and standards to `docs/DESIGN.md`, and agent handoffs to `docs/handoffs/`.

### Fixed
- An attempt interrupted by Ctrl-C was saved as a `harness_error`, so a resumed `relay eval` skipped it. It is no longer saved.

## v0.12.0 (December 29, 2026)

Two things are evaluated now: the agent's solution, and the grading that judges it.

### Added
- **`relay qualify` and case files** (`relay.case/v1`). Each task gets numbered requirements linked to its hidden tests, fixes known to be wrong, and other correct fixes. Qualification grades gold (several runs), an empty patch, the delete-tests oracle, every known-bad fix, every accepted alternative, and gold with each hunk dropped. It checks requirement coverage and whether the task text leaks hidden test names, hidden assertions or gold lines. A case is qualified, rejected (`weak_tests`, `overfits_gold`, `gold_fails`, `empty_resolves`, `tests_deletable`) or inconclusive (`flaky`, `infrastructure`, `statement_leak`, `requirement_untested`, `unknown_test`, `bad_probe`). No model is called.
- **Only qualified cases are scored** with `relay eval -cases` and `relay report -cases`. The report lists every excluded case and why.
- **`relay review`** appends a person's verdict with who, when and the qualification digest reviewed. Qualifications carry input and result digests; a changed requalification keeps the old one in `history`.
- **`relay cases`**, a review page for evaluators: requirements and the probes each caught, gold and hidden-test diffs, probe results, each attempt with relay's verdict against the hidden tests and the disagreement explained, and reviews.
- **Evidence-grounded verifier.** The verifier judges each requirement satisfied, violated or unverified and cites gate, task, file line, proof artifact or test evidence. Relay checks every citation against what the pipeline recorded. A judgement whose evidence does not check out becomes unverified; a pass needs every requirement satisfied; worker messages, unexecuted tests, failed gates and missing artifacts cannot establish success. Verdicts record the commit judged and artifact digests. RUN.md, `relay view` and eval records show the checked requirements. `"verifier_evidence": "strict"` demands a named test or artifact.
- **`proof.expect`** names the evidence files a change must produce; each missing one is reported. Proof records each file's sha256.

### Changed
- Attempts the harness could not grade (`harness_error`) no longer count against a solver's rate or in paired comparisons; the report lists them.
- Verifier false rejects are reported apart from gate rejects, and unsupported ones (no checked evidence) are counted on their own.

## v0.11.0 (December 29, 2026)

### Added
- **`relay mine` and `relay eval` beyond Go.** New parsers: `vitest` and `jest` (the JSON reporter), and `junit` (a JUnit XML report, which covers pytest, Maven, Gradle, cargo nextest, dotnet test, RSpec, PHPUnit and go-junit-report). Test files are recognized by each ecosystem's conventions. `{tests}` in the test command runs only the commit's own test files, `-setup` prepares every checkout (for example by linking one shared `node_modules`), and `-max-files` skips commits too large for one model. Mined 10 tasks from a private Next.js and TypeScript app.

### Fixed
- Test output from stdout and stderr could be interleaved mid-line while being collected. Reports are now read from stdout alone, and the shared buffer is locked.

## v0.10.0 (December 29, 2026)

The first benchmark on hosted open models: Gemma 4 31B, Nemotron 3.5 Super and gpt-oss-20b through OpenRouter, 135 graded attempts. See [docs/benchmark-results](docs/benchmark-results/README.md).

### Added
- **`solo_first`.** Round 1 skips the planner: one worker takes the whole goal, the gates run inside its call, and the verifier checks the result as usual. Only if it does not pass does the planner plan round 2 for the team, seeing the code as it is and the verifier's reasons. On the benchmark, it solved all 45 runs at 41% to 87% of full relay's cost. Records show `team_took_over`.
- Harness stats count `repeats` (a failing call made again unchanged) and a new edit failure reason, `already_applied`.

### Fixed
- **A worker that had already made its edit retried it until its turns ran out.** `edit_file` now says when an edit is already applied, or when the file already holds the text, and a repeated failing call comes back with a note that repeating it will not help.
- **Workers spent turns looking for a way to run the tests.** They are now told that the pipeline runs the checks when they reply. Planners are told not to ask workers to run them.
- **The planner learned `max_tasks` only from a rejected plan,** which cost a second planner call. It is now in the planner's instructions.
- **gpt-oss leaked `<|channel|>` into tool names**, and Amazon Bedrock rejected the follow-up requests with HTTP 400. Tool names are now cleaned before they go back into the conversation, and `search_file` maps to `grep`.

## v0.9.1 (December 29, 2026)

### Added
- **`extra_body` for openai agents** adds fields to every request body, for server options the Chat Completions API does not define. With OpenRouter, `{"provider": {"only": [...], "allow_fallbacks": false}}` pins one host, because OpenRouter runs no models itself and otherwise picks among several hosts whose quantization and limits differ. Relay's own fields (`model`, `messages`, `tools`, `max_tokens`) cannot be overridden, and validation rejects trying. Example: `examples/configs/openrouter-pinned.json`.

## v0.9.0 (December 29, 2026)

Every run now says where it stands and what it established, in two files in its run directory.

### Added
- **RUN.md**, a short view of the run, rebuilt at every checkpoint and at closeout. It shows the goal, base and integration revisions, workflow and policy versions, the phase, what was verified at which revision, blockers, the next safe action, and links to evidence inside the run directory. Relay never reads it, so editing it cannot change a run or what `relay resume` binds to.
- **RunOutcome/v1 records** in `outcomes/`, one per closed-out checkpoint. The ID is a digest of the run and checkpoint. Each record holds the exact base and result revisions, the workflow, relay version, config digest and agents, local evidence with the revision it ran at, what happened on the integration branch, elapsed time and measured cost, and the fields that were unavailable. The disposition is `verified_success`, `verified_regression`, `model_tool_failure`, `harness_failure`, `denied`, `infrastructure_failure`, `interrupted` or `unknown`. A skipped verifier, an empty diff, stale checks or missing proof never counts as verified success, and a failure at relay's own commit or merge step is a harness failure, not a model failure. A resume that finishes later adds a new record linked to the earlier one.
- `relay run`, `relay resume`, the MCP server and the Line's relay station all write these through one writer, `internal/runrecord`, which also replaced two copies of the checkpoint-writing code. The run summary prints the outcome.
- Reports record `started_at`, `checks_at` (the revision the gates, proof and verifier ran at) and, per task, `failed_at`.

## v0.8.3 (December 29, 2026)

### Added
- **Benchmark records say why relay landed nothing.** Relay's `orchestration` record carries `stray_discarded` (paths cleared from the integration checkout before merging) and `task_errors` (each failed task's error, redacted and clipped to 300 characters). Each task's outcome lists its `stray` paths.
- Notes on keeping the model download cheap on rented GPUs, in docs/benchmark-results.

### Security
- **Redaction masks tokens by their published formats** (GitHub, GitLab, `sk-` API keys, AWS access key IDs, Slack), as well as the values of credential-looking environment variables. Text such as a committed benchmark record can carry a token this machine's environment never held.

## v0.8.2 (December 29, 2026)

### Fixed
- **A correct fix could be lost at merge time.** In an RTX 5090 retest, solo fixed the clamp bug while relay's builders made the same fix and landed nothing: an edit left in the integration checkout made Git refuse the merge, and relay treated every failed merge as a conflict and redid the task. Merges now discard uncommitted changes in the integration checkout first and log their paths, report a conflict only when Git left conflicted files, and otherwise show Git's own message.

## v0.8.1 (December 29, 2026)

### Security
- **Builds use Go 1.26.12.** go.mod asked for Go 1.26.0 and named 1.26.12 only as a preferred toolchain. CI and the release builds installed 1.26.0, so the v0.7.0 and v0.8.0 binaries were likely built with a Go that has 45 known standard-library vulnerabilities (in net/http, net/http/httputil, mime/multipart and crypto/x509), and CI's lint check failed on them. Both modules now require Go 1.26.12. Use v0.8.1 or later.

## v0.8.0 (December 29, 2026)

What a run on a rented GPU taught: with Qwen3-Coder 30B and Gemma 4 E4B, every attempt, relay or solo, ended without changing code. See [docs/benchmark-results](docs/benchmark-results/README.md).

### Added
- **A builder that says it is done without changing a file is asked once more** to make the change, or to say why none is needed. Workers, escalations and the eval's solo agent get this; planners, verifiers and advisors do not.
- **Failed edits are counted by reason** (`edit_failures` in the harness stats: text not found, not unique, empty, no change, missing file, bad arguments, outside the checkout, `.git`, blocked by a hook). No paths or code are kept.
- **A builder that runs out of turns keeps its patch.** relay saves it as a private, unverified patch in the run directory, outside the integration branch, and does not retry the same call blindly. The run summary and the eval record point to it.
- **One correction for broken tool arguments** a local model server rejects, inside the same turn limit.
- **Benchmark records say more:** relay's records carry its builders' harness totals as solo's do, the verifier's summary, held patches, and whether verification was skipped.
- Traces record each tool's name and outcome, and why a call failed (turn limit, tool arguments, timeout).

### Changed
- A round where nothing landed on the integration branch skips the verifier instead of asking it to judge an empty diff.

### Fixed
- The line's daily budget read one clock and stamped visits with another. Visits now use the line's clock, so the budget and the visit history always agree.

## v0.7.0 (December 28, 2026)

Proof a fix really fixed the bug, a plan you review before anything runs, signed-in CLIs in one click, and a codebase a person can find their way around.

### Added
- **Required offline test proof.** A check station can require that a trusted test already committed on base fails for a named assertion on base and passes on the fix, with the exact test count and no skips. The line keeps a receipt and holds approvals and publishing when proof is missing, the rule changed, or the branch moved. The panel will not let you remove that check from a running line.
- **The Orchestrator.** Write a brief and acceptance criteria on the Line page. **Review plan** shows the exact base and stations without calling a model; **Send to Line** queues it, and asks for a fresh review if anything changed.
- **Codex login and Claude login** on the Models page add an agent that uses your signed-in `codex` or `claude` CLI.
- **A Verification tab** on each item: run a committed Node test in an offline worker against the item's exact revision, or check a linked pull or merge request's results from a local snapshot.
- **Start here**, a four-step walkthrough of the panel.
- A clearer graph: arrows for the next station, dashed lines for where failures go, a key, and the related nodes listed when you hover.
- A first paired benchmark (relay against a solo agent on one Go bug, same local model), and `scripts/benchmark.sh` to run more.
- **Licensing.** Every source file carries its copyright and Apache-2.0 notice, checked in CI. THIRD_PARTY_NOTICES.md lists the license of every Go module compiled in, and every release and desktop package ships it with LICENSE and NOTICE.

### Changed
- **The code is organized by job.** Large files are split into one file per responsibility: the foreman into dispatch, routing and decisions; the server into one file per API area; the CLI's factory commands into setup, serve and output; the panel's script into one file per page. Shared helpers live in one place (`internal/clip`, `team.Roster`, `team.View`). The README's project layout and each package's `doc.go` map every file.

### Fixed
- The panel could throw an error on first load when the team channel arrived before the line's state.
- The offline verification example's path check now names the rule it broke on every Node version.

## v0.6.0 (December 28, 2026)

Names, the lead's reading of the goal, and the controls an unattended line needs.

### Added
- **Every agent has a name.** Teammates join the channel with a unique name: birds by default, or your own in `team.names`. The roster says who works what, the plan says who builds each task, and the panel shows names with their roles.
- **The lead says the goal back in its own words**, with its assumptions, before splitting it. Every builder gets that reading with its task.
- **Trust before running a config.** A relay.json names commands relay runs as you. `relay run`, `relay serve`, `relay factory run`, `relay agent`, `relay eval` and the desktop app now run one only once it is trusted. They ask at the terminal or in a dialog, refuse when nobody is there to ask, and ask again when the file changes. `relay trust` trusts a config; `RELAY_TRUST=1` trusts everything in CI. Configs relay writes for you are trusted as written.
- **A sandbox.** `"sandbox": {"kind": "bwrap"}` runs gates, proof, check stations and `run_command` in bubblewrap on Linux.
  - The checkout, `/tmp` and build caches are writable; the rest of the machine is read-only.
  - SSH, cloud, registry and git credentials and coding agents' logins are hidden.
  - The network is off unless allowed.
  - A sandbox that cannot start fails the command instead of running it unconfined.
  - `relay doctor` checks that the sandbox starts.
- **A daily budget for the whole line.** `factory.budget_usd_per_day` holds the line once a day's spend reaches it, and caps each build at what is left. The panel says the budget is spent.
- The Agent Spec export includes the proof step and the team, proof and sandbox settings.

### Changed
- Proof is about tests: the examples and docs use the test suite's report as evidence. Browser screenshots are out.

## v0.5.0 (December 28, 2026)

Agents work together as a team. See [TEAM.md](docs/TEAM.md).

### Added
- **The team channel.** With `"team": {"enabled": true}`, the agents of a run share a channel while they work at the same time.
  - The lead posts the plan, and builders post notes, questions and blockers.
  - Editing a file claims it, and a teammate about to touch a claimed file is told who holds it.
  - New messages reach a builder with its next tool result.
  - The verifier reads the whole conversation.
  - On the factory line, every station and every build's agents share one floor channel.
- **Advisors.** `team.advisors` are models any teammate can ask and wait for, read-only and on the run's budget, capped by `team.max_asks`.
- **`relay team`.** `read`, `post`, `claim`, `ask` and `log -follow` let Claude Code, Codex and other CLI agents join from their shell, and let you watch or steer a run.
- **The panel's Team tab.** The Line page shows the conversation live, with how many files are claimed and a box to tell every agent something.
- **No proof, no merge.**
  - A `proof` command runs after the gates with `RELAY_PROOF_DIR` set, for screenshots, a recording or logs. The verifier gets the evidence, and with `required` a round does not pass without it.
  - A gate station with `"proof": true` keeps the evidence on the item, and the item's Proof tab shows the screenshots.
- **The gardener.** `factory.garden` groups the mistakes reviewers keep sending back and queues an item to turn each into a lint rule, a test or a gate. `relay factory garden` lists them.
- `examples/configs/dev-team.json` (lead, builders, advisor, proof station, gardener) and two simulation scenarios, `team-channel` and the control `team-off-control`.

### Fixed
- **A late teammate missed earlier claims.** A teammate that started just after another claimed a file was never told about the claim. Found by the new simulation scenario before release. Every teammate's prompt now lists the files others hold.
- Advisor calls run read-only, like planners and verifiers.

### Security
- `make pentest` now also attacks the team channel and the proof files: 244 attacks, 0 findings.
- Proof files are opened through `os.Root` and served only as images, video or plain text, with a sandboxing CSP.

## v0.4.0 (December 28, 2026)

Security, cost, and a full audit.

### Security
- **Fixed: a symlink into `.git` let the file tools write git hooks.** A committed link such as `gitlink -> .git` resolved inside the checkout, so a prompt-injected model on relay's harness could plant a hook that runs as you on the next git command. Paths that resolve into `.git` are now refused, through links too. See [FINDINGS.md](docs/FINDINGS.md#14-a-symlink-into-git-let-the-file-tools-write-git-hooks).
- **Fixed: factory review stations cut diffs from the top.** A worker could push its real change out of a reviewer's view with a large generated file. Diffs are now shortened per file, as the pipeline's verifier already did.
- `make pentest` makes 221 attacks on a running panel: tokens, cross-site writes, DNS rebinding, traversal, symlinks, ignored files and oversized bodies. CI runs it on every push.
- Added `SECURITY.md`.

### Cost
- Prompt caching for `anthropic` agents, priced at Anthropic's published rates for each model.
- Cached tokens reported by OpenAI, OpenRouter, vLLM, Groq and DeepSeek are now counted and priced at `price_cached_in_per_mtok`. The ledger records `cached_tokens`.
- Station prompts are sized to the agent's `context_tokens`. A 32K local model's prompt dropped from about 129,000 characters to 47,700.
- `read_only_args` gives CLI agents their own read-only mode for planner and verifier calls. `relay init` and the generated Claude Code and Codex harnesses set it.
- Added `docs/COST.md` and `examples/configs/cheap-inference.json`, which cover local models, DeepSeek, Groq, OpenRouter, Together, Fireworks, DeepInfra and Cerebras.

### Fixed
- `relay doctor` skipped agents used only by factory stations, never checked `anthropic` agents, and gave no budget warning for Anthropic-only configs. It also now warns about paid agents without prices and about a `pre_tool_hook` that cannot run.
- `relay version` prints `v0.4.0` from a release build, the same as from `go install`.
- `relay factory run -until-idle` now says when it is waiting for a timed approval, and when that approval will decide.

### Docs
- `scripts/check_docs.py` now checks every `relay` command and flag, and every config key in the docs' JSON examples, against the code.

## v0.3.0 (December 27, 2026)

- **Split stations**: an epic becomes ordered stories, each built and shipped on its own.
- **Schedules** add recurring items, and **timed approvals** decide when nobody answers.
- `relay agent -plan` and the Console's plan mode: read-only plans.
- `pre_tool_hook`: a command that can veto any tool call.
- Planners and verifiers get read-only tools.
- The graph shows splits and dependencies.
- Doctor checks hooks.
- A comparison with OpenHands, Gas Town, BMAD, GSD, OpenCode, Goose and Attractor.
- The spec brought up to date with the code.
- Merged the offline verification prototype. Go 1.26.12.

## v0.2.1 (December 26, 2026)

- The Relay brand and four space themes.
- A live graph with three zoom levels.
- 129 bundled skills.
- GitHub and GitLab intake and publishing.
- Test, coverage, lint and security workflows through CI to a merged change.
- Fixes from an independent review of the panel.
- The harness now reads broken tool calls and shows the lines an edit missed.

## v0.2.0 (December 26, 2026)

- The software factory and its control panel.
- One harness for every API model.
- The Anthropic adapter.
- Obsidian-style Files and Graph pages, and the vault.
- The multi-agent simulation.
- The five-language real-world pack.
- The desktop app for macOS, Windows and Linux.

## v0.1.0 (December 6, 2026)

The pipeline (planner, parallel workers in git worktrees, verifier) over CLI, Bedrock and OpenAI-compatible agents, plus:
- the evaluation harness with hidden tests;
- resilience and chaos scenarios;
- `resume`, `doctor`, `view`, `pr`, `mcp` and `tune`;
- the fixes from the first independent review.
