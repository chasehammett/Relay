# relay: design

This document explains how relay is built and why. Each decision lists the alternative considered and the trade-off accepted.

## Problem

Cheap coding models, such as Amazon Ergo at $1/$3 per million input/output tokens, are good enough for well-scoped tasks but weaker on first attempts and long tasks. Frontier models plan and review better but cost far more. The useful shape is a pipeline:

- a strong model plans and reviews,
- a cheap model does most of the typing,
- something objective decides what is correct.

Building that pipeline is the easy part. The hard part is knowing whether it works: whether the orchestration resolves more real tasks per dollar than one strong agent, and what happens when an agent in the middle of it fails. relay is built around both questions.

## Goals and non-goals

Goals:
- **Agent-agnostic.** Any agent fills any role through one small interface.
- **Deterministic referee.** Correctness is decided by the project's own build and tests, not by a model's opinion.
- **Safe workspace.** The user's checkout is never modified. Output lands on a branch to review.
- **Measured.** The claim "the orchestration helps" is tested on hidden tests, with baselines, ablations and statistics.
- **Resilient.** Agent failures are absorbed where possible, and they never become a reported success.
- **Standard.** Traces, workflow description and benchmark formats follow existing standards so other tools can read them.

Non-goals (for now):
- A hosted service or multi-machine scheduling. The control panel and the desktop app are local front ends to one machine's line, not a service.
- Sandboxing CLI agents. That is the agent's job (Claude Code permission modes, Codex sandboxing). relay sandboxes only the tools it provides itself.
- Model-driven merge-conflict resolution.

## Architecture

```
goal ──► Planner ──► Plan (tasks + dependencies, validated)
                        │
                        ▼  waves (topological layers)
              ┌──────────────────────────────┐
              │ per task, in parallel        │
              │ worktree from integration tip│
              │ worker → gates → retry       │
              │ ... → escalation             │
              │ commit → merge               │
              └──────────────────────────────┘
                        │
                        ▼
           gates on merged result + Verifier
                        │
   pass (all tasks landed) ◄──┴──► issues + unlanded tasks → next round

every agent call ─► retries with backoff ─► fallback agent ─► circuit breaker
```

| package | responsibility |
|---|---|
| `pipeline` | planning, wave scheduling, worker routing, the attempt ladder, verification rounds, resilience, tracing |
| `agent` | the `Agent` interface; CLI, Bedrock and OpenAI-compatible adapters; the shared, confined tool loop |
| `workspace` | git worktrees, commits, merges into the integration branch, cleanup |
| `gates` | running build/test/lint commands |
| `config` | `relay.json` schema, defaults, validation, agent construction |
| `eval` | the evaluation harness: mining, grading, solvers, chaos, statistics, report |
| `telemetry` | OpenTelemetry setup and attribute names |
| `agentspec` | export to Oracle's Open Agent Specification |
| `ledger` | append-only JSONL record of every agent call |
| `factory` | the software factory: items, stations, the foreman, splits, schedules, lessons, the vault |
| `server` | the control panel's JSON API and embedded web UI |
| `panel` | opening a repository's line and serving the panel, shared by `relay serve` and the desktop app |
| `forge` | GitHub and GitLab: issues in, pull and merge requests out, CI status |
| `workflows` | ready-made test, coverage, lint and security stations, and CI files |
| `skills` | the bundled skill packs and the skill library |
| `notes` | reading Markdown the way Obsidian does, for the vault and the Files page |
| `models` | hardware detection, the open-weight model catalog, vLLM and Ollama setup |
| `doctor`, `view`, `tune`, `redact` | preflight checks, the HTML run timeline, routing advice, secret masking |

`desktop/` is its own Go module: the native window (Wails) around `panel`.

## Decisions

### 1. Gates decide, models advise

A task passes only when the configured gate commands exit 0 in its worktree. The verifier runs after the gates and sees their results.

*Alternative:* let a model judge alone. Rejected because models confidently approve broken code, and a cheap model in a retry loop will eventually talk its way past a lenient judge.

### 2. What "passed" means

relay reports a run as passed only when all four hold:
1. the gates pass on the merged result;
2. the verifier passes;
3. every planned task in the final round landed;
4. the change is not empty.

Points 3 and 4 were added after the evaluation harness caught relay passing runs that violated them (see [Bugs the evaluation found](#bugs-the-evaluation-found)). The verifier and the gates only see what was merged. They cannot notice work that is missing.

**The verifier's pass must stand on evidence.** The verifier splits the goal into numbered requirements (or uses the goal's own `R1:`, `R2:` lines, in which case each finding carries the goal's exact words, not the verifier's paraphrase) and judges each one satisfied, violated or unverified, citing evidence from a list the pipeline builds: `gate:<name>`, `task:<id>`, `event:<id>` (a recorded task state change, named by a digest of its content), `file:<path>:<line>` in the merged checkout, `artifact:<path>` from the proof directory, and `test:<name>` for a test named in a gate's output. Relay checks every citation itself. "Satisfied" needs a line the merged change made plus a named test seen in a gate's output or a proof artifact, and nothing cited that failed. A gate that passed is not enough on its own, because it says nothing about which behaviour it checked: in a benchmark on a TypeScript app, gates that ran only unrelated tests passed seven wrong changes. The verifier's evidence list names the tests the gates ran (Go, Vitest, Jest and pytest output is read), so it can cite one; gates should print test names (`go test -v`, `vitest --reporter=verbose`). `"verifier_evidence": "lenient"` accepts any passing gate and a line within two of a change, for gates that cannot name tests. "Violated" needs a citation that can show a fault. A judgement whose evidence does not check out becomes **unverified**, whichever way the verifier leaned: a worker's message, the team channel, a test that never ran, an artifact that was never produced or an invented line cannot establish anything. A pass needs every requirement satisfied. An unverified requirement becomes a fix task asking for proof (a test or the expected artifact), not a blind fix, and the gate is never weakened to turn a rejection into a pass. The verdict records the integration commit its citations refer to and each artifact's sha256, and `RUN.md` and `relay view` show each requirement with its citations. A verifier that judges no requirement is marked `"evidence": "none"` and cannot pass; in lenient mode its verdict counts as before. (`TestExportWorkersFalseCompletionClaim`, `TestUnsupportedRejectionIsUnverified`, `TestSettleRules`, `TestEvidenceResolution`)

### 3. One git worktree per task, one integration branch per run

Each task gets a fresh worktree branched from the current integration tip. Passing work is committed there and merged with `--no-ff`, so every task is one reviewable merge. The user's branch and working tree are never touched. A dirty tree is refused, because relay starts from `HEAD`.

Where relay's files go matters, because a project's own checks scan its checkout. Records (run reports, events, ledgers, the factory line, surveys) live in `.git/relay/`, which no build, test, lint or format tool reads; a formatter run over `.` once failed on relay's JSON when they lived in the tree. Worktrees cannot go there: Jest ignores any path through `.git/` or `node_modules/`, and Node and TypeScript need a worktree inside the repository to find its `node_modules`. So worktrees go in `.relay/wt/`, a dot-folder that TypeScript's and Vitest's globs skip, listed in `.git/info/exclude`, and removed when their task ends. A checkout from an older version has its line moved to `.git/relay/` the first time the panel opens it; old runs are read where they are.

### 4. Waves instead of a free-running scheduler

Tasks are grouped into topological layers (Kahn's algorithm). Each layer runs in parallel, and the next layer branches from a tip that contains everything before it. A free-running scheduler would be slightly faster, but each task's base commit would depend on timing, and runs would stop being reproducible.

### 5. Attempt ladder, then escalation

A failing attempt's gate output goes to the next attempt in the same worktree, so the agent fixes forward. After `max_attempts` the task moves to the escalation agent. Workers are told not to weaken tests. **An attempt that changes nothing counts as a failed attempt.** An agent that reports success without doing anything is a silent failure, and silent failures are the most dangerous kind.

### 6. Merge conflicts: redo once on the new tip

On conflict, relay aborts the merge and redoes the task once from the updated integration tip. Asking a model to resolve conflict markers is a harder task that is easy to get subtly wrong.

### 7. Verification rounds

Verifier issues and unlanded tasks become the next round's tasks. Gate failures become tasks too when the verifier did not list them. Fix tasks run in sequence, because they usually touch the same code.

### 8. Resilience on every agent call

Retries with exponential backoff and jitter, then the agent's configured fallback, then a per-agent circuit breaker. See [RESILIENCE.md](RESILIENCE.md). The attempt ladder and the resilience layer handle different failures. Resilience absorbs *infrastructure* failures: crashes, timeouts, 5xx. The ladder absorbs *quality* failures: the agent answered, but the gates rejected the work.

### 9. Worker pools and routing

The worker role can be a pool of models:
- **Round robin.** Tasks are spread across the pool in plan order. Assignment happens before tasks start in parallel, so the same plan always gives the same assignment.
- **Rotation.** With `rotate_on_retry`, each retry goes to the next pool member. Different models fail differently, so a second model often lands what the first was stuck on.
- **Difficulty routes.** The planner tags each task easy, medium or hard, and `by_difficulty` sends a tier straight to a specific agent. Without routes, the strong model is only reached through escalation, after the cheap model has already failed.

None of this is assumed to help. `-ablate` adds `-single-worker`, `-no-rotation` and `-no-routing` variants, so the report shows each one's effect on hidden tests.

### 10. Agent-agnostic by a one-method interface

```go
type Agent interface {
    Name() string
    Run(ctx context.Context, req Request) (Result, error)
}
```

- **CLI adapter.** Runs any headless agent. `{prompt}` is substituted only as a whole argv element, so prompt text can never reach a shell.
- **Bedrock adapter.** Runs any Converse model.
- **OpenAI-compatible adapter.** Runs any Chat Completions server. It uses plain HTTP, with no SDK, so OpenAI, OpenRouter, Groq and local Ollama or vLLM all work. API keys come from environment variables, never from the config file.
- **Anthropic adapter.** Runs the Messages API, or any server that speaks it.

Every API adapter drives the same provider-neutral tool loop (`list_files`, `find_files`, `grep`, `read_file`, `edit_file`, `write_file`, and opt-in `run_command`), confined to the worktree. Absolute paths, `..` escapes, `.git` and symlinks that leave the checkout are rejected. HTTP errors such as 429 or 5xx are returned as errors, so the resilience layer retries them or falls back. See decision 21 and [HARNESS.md](HARNESS.md).

### 11. Structured output with tolerant parsing and one retry

Planner and verifier replies are parsed from the first decodable JSON object, so prose or code fences around the JSON don't matter. Invalid plans are rejected with a specific reason and retried once: empty, duplicate ids, unknown dependencies, cycles, or ids that are not safe as branch names.

### 12. Measure with hidden tests, not with relay's own verdict

The evaluation harness grades relay the way SWE-bench grades any solver. See [EVALUATION.md](EVALUATION.md). Relay's own pass/fail is recorded and scored against the hidden tests: a false accept is relay claiming success on work the maintainers' tests reject. Agreement with hidden tests is a first-class metric.

### 13. Standards over invention

- **Tracing:** OpenTelemetry GenAI agent conventions (`invoke_workflow`, `plan`, `invoke_agent`, with `gen_ai.*` attributes). relay-specific facts use the `relay.*` namespace so they never collide with the standard attributes. The conventions are still in Development status, so the version relay targets is pinned in `telemetry.SemconvVersion`.
- **Workflow description:** Oracle's Open Agent Specification. Settings with no Agent Spec field go in `metadata["relay"]`. Retry settings map onto Agent Spec's own `retry_policy`.
- **Benchmarks:** SWE-bench instance and prediction field names, so datasets and patches move to the official harness unchanged.

### 14. Concurrency

Plain goroutines, a semaphore per wave, a mutex around merges, and a mutex around resilience state. An actor framework, such as Ergo Framework (Erlang/OTP-style supervision for Go), would pay off only if workers moved to separate machines.

### 15. Commits

Commits are authored by the repository's configured git identity, so the developer is the author. One `Agent:` line names the agent that actually did the work, which after a fallback may not be the agent originally asked. There is no shared bot identity and no co-author trailer.

### 16. Checkpoints and resume

After every task and verification round, the report is written to `report.json` through a temporary file and a rename, so an interruption never leaves half a checkpoint. A task cut off by cancellation is recorded as `interrupted`, not `failed`. `relay resume` reopens the run's integration worktree, keeps landed tasks, and runs the rest in their original waves. A task whose dependency failed stays skipped, and its dependents are skipped too. The ledger and trace are reopened in append mode, so the budget counts what the run already spent. CLI agents run in their own process group, and cancelling kills the whole group, so an agent's children cannot keep the run alive.

### Run records

Every checkpoint also rebuilds `RUN.md` in the run directory, a short view for a person: the goal, base and integration revisions, workflow and policy versions, the phase, what was verified at which revision, blockers, and the next safe action, with evidence linked by paths inside the run directory. Relay never reads it back, so editing it cannot change a run's authority or what `relay resume` binds to; the next checkpoint rebuilds it. At closeout (a pass, a failure, a budget stop or Ctrl-C) relay writes a `RunOutcome/v1` record to `outcomes/`, derived from the checkpoint and the integration branch. Its ID is a digest of the run ID and that checkpoint, so closing out the same checkpoint twice writes one record, and a resume that finishes later adds a second that names the first as `previous`. Its disposition is one of `verified_success`, `verified_regression`, `model_tool_failure`, `harness_failure`, `denied`, `infrastructure_failure`, `interrupted` or `unknown`. Verified success needs the gates and the verifier to pass at the exact result revision, a result that differs from the base, and passing proof when the config has a proof command, so a skipped verifier, an empty diff, stale evidence or missing proof never counts. A task that failed at relay's own commit or merge step makes the run a harness failure, not a model failure, and a patch the model produced is still counted beside it. Text in both files is redacted (secret environment values and known token formats), absolute paths are replaced with `<repo>` or `~`, and both files are private to their owner. `relay run`, `relay resume`, the MCP server and the Line's relay station write them through one writer, `internal/runrecord`. [Samples](samples/run-record/).

### 17. Scoped gates

A gate with `scope: "changed"` sees only the task's own changes: `{packages}` expands to the Go packages containing changed files, `{files}` to the files themselves, and a gate with nothing in scope is skipped. Scoping is for speed on attempts only. The merged result is always gated in full, so a task cannot pass by breaking code it did not touch.

### 18. Tools around the pipeline

- **`relay doctor`** fails fast on what would otherwise fail ten minutes into a run: not a repository, no git identity, a missing CLI, a placeholder Bedrock model ID, missing credentials, an OpenAI-compatible endpoint that rejects the key, a `pre_tool_hook` that cannot run. It checks every agent a role, a route, a fallback or a factory station uses. Every check takes injected lookups, so it is tested without a network.
- **`relay view`** reads only what a run already wrote (trace, ledger, report) and renders one static HTML file with no scripts or external assets, so it opens anywhere and can be attached to a PR. Goal text is escaped by `html/template`.
- **`relay pr`** pushes the integration branch as `relay/<run-id>` and opens a pull request on GitHub or a merge request on GitLab through their REST APIs. A run that did not pass is opened as a draft. The body is built from the report and carries no tool footer.
- **`relay mcp`** exposes relay to other agents through the official MCP Go SDK. The repository and config are fixed when the server starts, so a client cannot point relay elsewhere. Runs take minutes, longer than a tool call should block, so `relay_run` starts the run in the background and `relay_status` reads its checkpoint. One run at a time, because a run owns the repository's worktrees.
- **`relay tune`** turns solo baselines into routing advice (see the README). It never changes a config in place: it writes a new file, and only after that file loads and validates.

## Bugs the evaluation found

None of these were caught by the original unit tests. The first two were caught by tests written for the evaluation and chaos harness, the third by the routing tests running under the race detector at full load, the last two by the interruption tests. All are fixed, and all have regression tests.

1. **Unlanded tasks were ignored.** One task failed every attempt. The untouched code still built, and a lenient verifier approved it, so relay reported success. The fix: every planned task must land before a run can pass. Unlanded tasks are requeued in the next round. (`TestVerifierPassDoesNotHideUnlandedTask`)
2. **Silent no-ops counted as done.** A worker that returned success without editing anything was recorded as "landed, no changes needed". The fix: a no-change attempt is a failed attempt, so it is retried and escalated, and an empty change can never pass. (`TestSilentNoopWorkerNeverPasses`, chaos scenario `worker-noop`)
3. **Parallel worktree creation raced.** `git worktree add` and `remove` take lock files in the shared repository. With several workers starting at once, some calls failed at random, the task never started, and it was requeued, sometimes on a different worker. It appeared as an intermittent routing test failure under load. The fix: every operation that changes git metadata goes through one mutex in `workspace.Repo`. These take milliseconds; agents still run in parallel. (`TestConcurrentWorktrees`)
4. **Interrupted tasks looked failed.** Ctrl-C during a task recorded it as failed, and resume skips failed tasks and their dependents. The fix: a task cancelled before it merged is `interrupted`, and resume runs it again. (`TestResumeAfterInterruption`, `TestCtrlCThenResume`)
5. **Cancelled agents left children behind.** Killing a CLI agent killed only the agent, not the processes it started, and those still held its output pipe, so shutdown waited about seven seconds. The fix: each CLI agent gets its own process group, cancellation kills the group, and a two-second `WaitDelay` caps the wait. (`TestCLICancelKillsChildren`)

## Configuration reference

| key | default | meaning |
|---|---|---|
| `agents.<name>.type` | | `cli`, `bedrock`, `openai` or `anthropic` |
| `command`, `stdin`, `env` | | CLI agent; `./` paths resolve against the config file |
| `timeout_minutes` | 30 | wall-clock limit on one call, for every agent type |
| `model_id`, `region`, `profile`, `max_turns`, `max_tokens`, `allow_shell`, `price_*_per_mtok` | | Bedrock agent |
| `shell_env` | none | extra environment variables `run_command` may see; by default only PATH, HOME, locale, proxy and toolchain variables |
| `model_id`, `base_url`, `api_key_env`, `provider`, `headers`, plus the tool and price fields | `base_url` defaults to OpenAI; `api_key_env` defaults to `OPENAI_API_KEY` there | OpenAI-compatible agent |
| `harness`, `context_tokens`, `max_checks` | `relay`, 32768 (128000 Bedrock), 2 | the agent loop for an `openai` agent, the model's window, in-loop check runs; see [HARNESS.md](HARNESS.md) |
| `model_id`, `base_url`, `api_key_env`, `headers`, `max_tokens`, plus the tool and price fields | `base_url` defaults to Anthropic; `api_key_env` defaults to `ANTHROPIC_API_KEY` there; `max_tokens` 8192 | Anthropic Messages API agent |
| `max_concurrency` | none | calls to this agent in flight at once, across every role and station |
| `price_cached_in_per_mtok` | input price (`openai`); Anthropic's published rate (`anthropic`) | price of a prompt token served from the provider's cache; see [COST.md](COST.md) |
| `prompt_cache` | on for Anthropic's own API | mark an `anthropic` agent's requests for the prompt cache |
| `read_only_args` | none | flags a CLI agent gets on read-only calls (planner, verifier, plan mode): `["--permission-mode", "plan"]` for Claude Code, `["--sandbox", "read-only"]` for Codex; a flag already in `command` has its value swapped |
| `pre_tool_hook` | none | a command that sees every tool call relay's harness is about to run and blocks it with a non-zero exit; `openai`, `anthropic` and `bedrock` agents on relay's harness only; see [HARNESS.md](HARNESS.md#tool-hooks) |
| `routing.pool` | `[roles.worker]` | workers to spread tasks across |
| `routing.rotate_on_retry` | false | each retry goes to the next pool member |
| `routing.by_difficulty` | none | `{"hard": "agent"}`; levels are easy, medium, hard |
| `roles.planner` / `worker` / `verifier` | required | which agent fills each role |
| `roles.escalation` | none | stronger agent after the worker gives up |
| `gates[]` | none | `{name, run, timeout_minutes, scope}`; all must exit 0 |
| `gates[].scope` | full | `changed` runs the gate on the task's changes only (`{packages}`, `{files}`); the merged result is always gated in full |
| `agents.<name>.output` | text | `claude-json` reads Claude Code's `--output-format json` reply, including its cost and tokens |
| `max_attempts` | 3 | worker attempts per task |
| `escalation_attempts` | 1 if escalation is set | escalation attempts per task |
| `parallel` | 3 | concurrent workers per wave |
| `max_rounds` | 2 | verify → fix cycles |
| `budget_usd` | none | stop when metered spend reaches this |
| `resilience.call_retries` | 2 | extra tries for a failed agent call; 0 disables |
| `resilience.backoff_seconds` | 2 | first retry delay; doubles each retry, plus up to 50% jitter |
| `resilience.max_backoff_seconds` | 60 | cap on any one retry delay, `Retry-After` included |
| `resilience.breaker_threshold` | 3 | consecutive failures that take an agent out of the run; plain failures must span two tasks |
| `max_tasks` | 30 | largest plan accepted; a bigger one goes back to the planner |
| `max_fix_tasks` | 10 | fix tasks per verifier round; further issues fold into the last |
| `verifier_evidence` | strict | a satisfied requirement needs a changed line and a named test or proof artifact, and a verdict that judges no requirement cannot pass; `"lenient"` accepts any passing gate |
| `proof.expect` | none | evidence files the change must produce (paths or patterns under `RELAY_PROOF_DIR`); each missing one is named |
| `resilience.fallbacks` | none | `{"agent": "fallback-agent"}`; chains are followed and cycles rejected |
| `team.enabled` | false | put the agents of a run (and every station on the factory floor) on a shared team channel; see [TEAM.md](TEAM.md) |
| `team.advisors` | none | agents any teammate can ask and wait for: read-only, on the run's budget |
| `team.max_asks` | 3 | questions each teammate may put to advisors per task |
| `team.names` | bird names (Wren, Finch, Heron, ...) | what teammates are called; each name is handed out once per channel |
| `sandbox.kind`, `sandbox.network`, `sandbox.hide`, `sandbox.write` | none, false, none, none | run gates, proof, check stations and `run_command` in bubblewrap (Linux); see [SECURITY.md](../SECURITY.md) |
| `factory.budget_usd_per_day` | none | what the whole line may spend in a local calendar day; once reached nothing new starts until midnight |
| `proof.run`, `proof.required`, `proof.timeout_minutes`, `proof.env` | none, false, 15, none | the command that shows the merged change works, run after the gates with `RELAY_PROOF_DIR` set; required: no evidence, no pass |
| `factory.stages[].proof` | false | a gate station that must leave evidence in `RELAY_PROOF_DIR`; the item keeps it and the panel shows it |
| `factory.garden.min_repeats` | 3 | the gardener queues an item to turn a mistake into a check once it has sent back this many different items; needs `factory.lessons` |

### 19. Correctness after the independent review

The review is in [FINDINGS.md](FINDINGS.md). The design changes it led to:

- **Git is the source of truth for what landed.** Merge commits carry a `Relay-Task: <round>/<id>` trailer. Resume reads them, because a checkpoint can lag behind a merge and a commit cannot.
- **A task's change must survive its wave.** Tasks in one wave are independent, so none should remove another's lines. After each wave, each merged task's added lines are looked for at the integration tip, and a task whose change is gone is redone.
- **Errors are classified before they are retried** (retryable or not; transport or not), and the breaker counts transport failures, not hard tasks.
- **Limits hold inside a call:** a timeout for every agent type, and the budget after every model turn.
- **Explicit state.** Run and task states have a transition table (`internal/pipeline/state.go`). Every change goes to `events.jsonl` with run, trace and span ids, and every test fails on an illegal transition.
- **Record and replay.** A recorded run (`-record`) holds each call's result and the git patch it made. Replay (`-replay`) needs no agents, so a real run becomes an offline regression test.
- **Untrusted text.** Worker-written text reaches the verifier labelled as untrusted. Long diffs are shortened per file, not cut at the end. Secret values from the environment are masked in every file relay writes and every retry prompt.

### 20. The software factory is a layer, not a rewrite

The factory (`internal/factory/`) runs work items through stations. One station kind, `relay`, is the whole existing pipeline, unchanged. The other kinds stay small on purpose: one agent call, one shell command, or one human decision. Five choices:
- **Items as files.** Items are JSON files under `.git/relay/factory/`, with a lock file instead of a database, so the factory adds no dependency and a crash loses at most the station that was running. A running item is put back in the queue on restart.
- **Failures are data.** A station's failure is the feedback for the station it sends the item back to. This is the same loop relay uses inside a run (gate output into the retry prompt), one level up.
- **Errors are not failures.** A crashed agent or a missing verdict is retried and never counted as the work failing. A missing verdict is never a pass.
- **The cascade is per visit.** It is not per task difficulty: the cheapest model gets the first attempt, and a rejection is the evidence that a stronger one is needed. This is FrugalGPT's cascade with the downstream station as the scorer.
- **Shared limits.** Concurrency limits belong to agents, not stations, because the scarce resource is the model server. One shared `Builder` (`internal/config/build.go`) gives every role and station that names an agent the same instance and the same limit.

The workspace's git lock moved from one run to the whole repository (`rootLock` in `internal/workspace/repo.go`), because the factory runs several items' pipelines on one checkout at once.

### 21. One harness for every API model

Before, the Bedrock and OpenAI adapters each had their own tool loop. Now there is one (`run` in `internal/agent/harness.go`), and an adapter only translates a turn. Every improvement therefore reaches every provider, and the loop can be tested without any API (`TestHarnessRecoversAndFinishes` drives it with a scripted model). Four choices:
- **Repair is narrow on purpose.** Text is only taken as a tool call when it names a real tool, so a JSON answer from the planner or verifier is never mistaken for one. A repaired call is counted, so the stats show how often a model needed it.
- **Compaction keeps the structure.** Eliding output in place keeps every call paired with its result, which every provider requires. Summarizing is the second resort, and dropping old exchanges the third.
- **The in-loop check is advice.** The pipeline runs the gates again after the call, and only that run decides. A harness bug can cost time but can never land bad work.
- **Other harnesses are CLI agents.** Claude Code and Codex on a local model are CLI agents with generated commands and environment. The model server is unchanged, and cost comes from relay's own prices.

### 22. The line is a graph, and it remembers

Graph engineering, as the term was used through 2026, means designing an agent system's topology as an explicit artifact (agents, deterministic checks, humans as nodes; the allowed transitions as edges) instead of letting one loop decide everything. The factory already was that: stations are nodes and `on_fail` edges are conditional transitions. This release makes it inspectable and adds the two patterns the line lacked:
- **The graph is checked.** `Lint` in `internal/config/factory_graph.go` finds topologies that run but defeat their purpose, such as a rework loop that skips the build. It is advice, not validation, because each shape can be intended.
- **Fan-out and fan-in.** A panel is a parallel fan-out to several agents with a quorum as the join. Errors are not votes, so a flaky panelist cannot turn into a pass.
- **Memory across items.** Lessons are the line's own durable state. Feedback used to reach only the item it was about; now the reasons reach the station for the next item too. They are kept as data and shown in the prompt after the playbook, never written into the playbook, so a bad lesson is visible and drops off the end of the list.
- **The vault is a projection.** The ICM vault is derived from the store, never read back. It can be wrong only until the next write, and deleting it loses nothing.

### 23. Judges cannot write

Planner and verifier calls are read-only (`Request.ReadOnly`): relay's harness offers them only the tools that read. The verifier runs in the integration worktree, so before this a verifier on an API model held write tools over the very code it was judging, and could have edited it into passing. Workers keep every tool. `relay agent -plan` uses the same switch. CLI agents ignore it, because their own permission modes govern what they may touch; for them the prompt asks, and the gates on the merged result still decide. (`TestPlannerAndVerifierCallsAreReadOnly`)

### 24. Policy at the tool call, not in the prompt

A prompt can ask a model not to touch migrations; it cannot make it. `pre_tool_hook` runs before every tool call in relay's harness and can refuse it, and its reason goes back to the model so it can choose another way. Three choices:
- **It fails closed.** A hook that cannot start, or that runs past 30 seconds, blocks the call. A policy that silently stopped applying is worse than a stuck call.
- **It sees what the model sent**, after relay's repairs and renames, so a hook written for `edit_file` also catches the model that said `str_replace`.
- **It runs with the scrubbed environment of `run_command`**, because the arguments it parses were written by a model.

This is Attractor's `tool_hooks.pre` and Claude Code's PreToolUse hook, for every model relay drives itself. (`TestPreToolHookBlocksACallAndTellsTheModelWhy`, `TestPreToolHookFailsClosed`)

### 25. Big work splits into items, not into a bigger run

A relay run already decomposes a goal into tasks, but every task lands in one change and one review. An epic needs more: several changes, each reviewed and shipped on its own. A `split` station asks an agent whether the item fits one build; if not, the stories become ordinary items at the next station, so every later station, the cascade, panels, lessons and the andon apply to each one. This is BMAD's story sharding and Gas Town's convoys on relay's line. Four choices:
- **Stories are items.** No new scheduler: the foreman holds a story until everything in its `after` list is done.
- **A story builds on what it waited for.** Before its first station, its base moves to the branch of its latest finished dependency, so the API story starts from the core story's code. A story that waits on several builds starts from the last to finish; the split playbook tells the agent to chain stories that touch the same code.
- **A dead dependency ends the story, quietly.** A story whose dependency failed or was canceled can never start. It fails with that reason, and it does not count toward the andon, so one broken story does not stop the line twice.
- **The parent is never half split.** The stories are created before the parent's visit is recorded. If they cannot all be made, the visit becomes a station error and is retried; if the parent was stopped meanwhile, the stories are canceled.

(`TestSplitMakesItemsThatShipInOrder`, `TestStoryFailsWhenWhatItWaitsOnFails`, simulation scenario `epic-split`)

### 26. The line moves on its own

Two things kept an unattended line from running unattended:
- **Recurring work needed a person to queue it.** `schedules` add items on a timetable (Gas City's orders, OpenHands' scheduled workflows). A schedule's clock starts when the line first sees it, never firing on startup by surprise; its last turn is kept on disk so a restart keeps the timetable; after downtime it fires once, not once per missed turn; and it skips a turn while its last item is still on the line, so a slow line is not buried.
- **A human gate stalled overnight.** A human station with `on_timeout` decides for a person who has not answered in `timeout_minutes` (Attractor's interviewer default). The decision says it was the default, in the item's history and the vault. `relay factory run -until-idle` waits for such a gate instead of exiting, because it will move on its own.

(`TestScheduleAddsItemsOnItsTimetable`, `TestHumanStageDecidesAfterItsTimeout`)

### 27. Tokens are a budget, not a byproduct

Three costs were invisible before this release. First, a station's prompt had fixed caps that could add up to more than a small model's whole window. Second, every turn of relay's loop resent the whole conversation at full price, though every major provider now caches repeated prefixes. Third, cached tokens, where a provider reported them, were priced as fresh ones. The changes:
- **Prompts are sized to the reader.** A station's playbook, documents, diff and feedback share half of the agent's `context_tokens`. Diffs are shortened per file, which also closes the padding hole decision 19 closed for the verifier. (`TestStationPromptFitsTheModelsWindow`, `TestReviewPromptCannotBePaddedPastTheRealChange`)
- **relay asks for caching where it must and reads it where it is automatic.** Anthropic needs `cache_control` markers, so relay sets three: after the tools, and on the two newest user messages, so each turn reads the previous turn from the cache. OpenAI-compatible servers cache on their own; relay reads what they report.
- **The window is tracked on the whole prompt.** Anthropic's `input_tokens` leaves out the cached part. Counting only that would have made compaction start far too late, so `InTokens` is the whole prompt and the cached parts are kept separately, for pricing only. (`TestAnthropicPromptCache`, `TestOpenAICachedTokensArePriced`)

### 28. Agents that work at once must talk while they work

Every agent in relay already worked at the same time, but each alone: a task's worker saw its own prompt and nothing else until the merge, where two workers that touched one file found out by conflicting. Dev teams solve this with a chat and a board, not a stricter plan. So the agents of a run share one:
- **An append-only file, not a service.** The channel is a JSON-lines file in the run's directory, so it survives a crash, `relay resume` picks it up, and a CLI agent in another process joins with `relay team` from its shell. IDs are line numbers, assigned on read; writers only append, each message in one write, so writers never fight over an ID. (`TestConcurrentWritersNeverTearALine`)
- **Delivery rides on the tool loop.** New messages for an agent are appended to its next tool result. No extra turn, and nothing for the model to remember to check. (`TestHarnessTeamTools`)
- **Claims, not locks.** Editing a file claims it; a teammate about to edit a claimed file is told who holds it and asked to agree the change, not stopped. A lock that a crashed agent never releases would stall the run; a claim is released when its holder finishes, whatever the outcome. A teammate who starts after a claim gets the current claims in its prompt, since its cursor starts past them. (`TestClaimsAreHeldUntilDone`, `TestLateTeammateSeesEarlierClaims`)
- **Advisors are asked, not consulted on every turn.** A question to an advisor is a read-only call on the run's budget, capped per task. Cheap workers get a frontier model's judgment where they are stuck, not on everything.
- **What agents say is data.** The channel reaches other models' prompts, so it is labeled as written by agents, the verifier is told to judge it rather than obey it, and the panel's own posts are the only ones signed "human".

The simulation shows the difference: the same plan, the same scripted developers, with the channel on and off. On, the builder that needs the shared file asks its owner to add its entry and nothing conflicts; off, both edit it and the merge conflicts. (`team-channel`, `team-off-control`)

### 29. No proof, no merge

A gate says pass or fail and keeps nothing. Reviewers, a model or a person, judged a change from its diff and a one-word result. A `proof` command, usually the full test suite, runs after the gates in the merged checkout with `RELAY_PROOF_DIR` pointing at an empty directory, and writes its report there: a JUnit file, coverage, a log. Proof is the command exiting 0 and leaving at least one file, and every file `proof.expect` names, so one missing export is named instead of hidden by the others. Each evidence file's sha256 is recorded. The verifier reads the evidence with the diff, a required proof that is missing fails the round with a fix task, and a proof station keeps the evidence on the item for the panel. Evidence files are served through `os.Root`, so neither `..` nor a link reaches outside the visit's folder, and only as plain text, or as images and video when a test produced them. Browser screenshots were considered and left out: a test suite already proves behavior, and driving a UI from the line costs more than it tells a reviewer. (`TestRequiredProof`, `TestProofStation`, `TestProofFilesStayInTheirFolder`)

A **gardener** closes the other loop. Lessons record what reviewers send back; the gardener groups them into mistakes (same keywords after folding word endings), and once one has sent back enough different items, queues an item to make it impossible to repeat: a lint rule, a test or a gate, not another comment. Each mistake is gardened once. (`TestGardenerGroupsRepeatedMistakes`, `TestGardenerRunsOnTheLine`)

### 30. Every agent has a name

A task ID says what is being built, not who is building it, and a channel where `f-1228-1110/t2` talks to `review#f-1228-1110` is hard to follow. Every teammate now joins the channel with a name from a pool (birds by default, or `team.names`), once per channel, and the roster says what each one works on. Agents address each other by name, the panel shows names with their roles, and `RELAY_TEAM_MEMBER` carries the name to a CLI agent. Names are handed out under a lock and recorded as join messages, so two agents never share one and a resumed run keeps its names. (`TestEveryTeammateGetsAUniqueName`)

The lead also says the goal back in its own words, with its assumptions (pstack's `in-your-own-words`). Every builder's prompt carries that reading, and it is the first line of the lead's plan on the channel: when a run builds the wrong thing, this is where it shows. (`TestPlannerRestatesTheGoal`)

### 31. Models propose; fixed controls decide

NVIDIA's NOCA puts this rule at the center of computer-use agents, and relay's review found three places where it did not hold:
- **A config is code.** A cloned repository's relay.json can name any command. relay now runs a config only once it is trusted, per file and per content, like direnv; a changed config is asked about again. (`TestTrustIsPerFileAndContent`, `TestUntrustedConfigIsRefused`)
- **Agent-written code ran with your files in reach.** Gates and `run_command` had a scrubbed environment but could read `~/.ssh`. With `sandbox`, they run in bubblewrap: read-only machine, writable checkout and caches, credentials hidden, network off by default, and a sandbox that cannot start fails the command instead of running it unconfined. (`TestSandboxConfinesCommands`)
- **An unattended line had no ceiling.** `budget_usd` capped one run, but a line runs many. `factory.budget_usd_per_day` holds the whole line once a day's spend reaches it, and each build gets at most what is left as its budget. (`TestDailyBudgetHoldsTheLine`)

## Known limitations

- The factory has one operator token and one process per line; see [FACTORY.md](FACTORY.md#known-limitations).
- A story that waits on several others starts from the branch of the last one to finish, not from a merge of all of them.
- `pre_tool_hook` applies to relay's own harness. CLI agents use their own hooks. Read-only calls reach a CLI agent only through `read_only_args`, which `relay init` and the generated Claude Code and Codex harnesses set; a CLI agent without it gets the instruction only.
- The team channel trusts its members' names: a CLI agent can set `RELAY_TEAM_MEMBER` to post as another teammate. It is a coordination channel among the run's own agents, not an authenticated one.
- The sandbox is bubblewrap, so Linux only. On macOS and Windows, run relay in a container or a VM for a repository you do not trust.
- Advisor answers a CLI agent gets through `relay team ask` are charged to the ledger when the run ends, not checked against `budget_usd` while it runs.
- `{packages}` scoping understands Go. Other languages can use `{files}`, or keep gates at full scope.
- relay has not been benchmarked against a single agent with real models. `scripts/benchmark.sh` does that.
- CLI agents other than Claude Code report no cost, so they count as $0 against `budget_usd`. The budget can overshoot by one model turn per call in flight.
- `run_command` is not a sandbox: it runs as you, with a scrubbed environment. CLI agents keep your full environment, because they need their own credentials.
- Whether a real verifier resists prompt injection in agent-written code is untested; the gates on the merged result apply whatever it says.
- On Windows, cancelling an agent does not kill its child processes.
- `relay tune` does not suggest `by_difficulty` routes: solo baselines have no planner difficulty tags. Use `-ablate` for that.
- The MCP server runs one relay run at a time.
- The mining test parser understands `go test -json`. Other languages use the whole-suite `exit` parser, which is coarser.
- Agent CLI flags were checked against installed versions (Claude Code 2.1.334, Codex 0.173.0, OpenCode 1.19.6): each parses its flags, runs headless in a git worktree, and exits non-zero when not logged in, so relay retries or falls back. Codex dropped `--full-auto`; relay's example uses `--sandbox workspace-write`. These CLIs change often, so recheck after upgrading.

## How relay compares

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
| [OpenTelemetry GenAI semantic conventions](https://github.com/open-telemetry/semantic-conventions-genai) | every run emits `invoke_workflow` / `plan` / `invoke_agent` spans to `.git/relay/runs/<id>/trace.jsonl`, and to any OTLP backend when `OTEL_EXPORTER_OTLP_ENDPOINT` is set |
| [Oracle Open Agent Specification](https://blogs.oracle.com/ai-and-datascience/post/introducing-open-agent-specification) | `relay spec` exports the pipeline as an Agent Spec Flow; CI checks that Oracle's `pyagentspec` SDK loads it |
| [SWE-bench](https://www.swebench.com) task and prediction formats | `relay mine` writes SWE-bench-shaped instances; `relay export` writes predictions the official harness can grade |
