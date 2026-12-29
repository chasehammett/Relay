# Contributing

How the code is laid out, how it is tested, and the checks every change must pass.

The repository is an ICM workspace (Interpretable Context Methodology): [AGENTS.md](AGENTS.md) is the small entry file that routes a person or an agent to the right folder, `CLAUDE.md` points at it, and each working folder (`cmd/relay/`, `internal/pipeline/`, `internal/agent/`, `internal/eval/`, `internal/factory/`, `internal/server/`, `docs/`, `examples/`, `scripts/`) has a `CONTEXT.md` contract: what to read, what to do, what to produce, and the check that decides it is done. `scripts/check_docs.py` fails if a contract loses a section or the entry file stops routing to it, and `relay icm check` (tested on this repository in `internal/icm`) runs the same walk test on any repository. Commits carry the developer's own name as author, with one line saying what an agent did, if one helped.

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

docs/                   learn/ (start here), USAGE.md, DESIGN.md, STATUS.md and one file per subsystem;
                        benchmark-results/, samples/, handoffs/ (notes passed between agents), brand/, img/
examples/               keyless demos (script-agents, eval-demo, factory-demo, fakemodel), the multi-agent simulation (sim),
                        the real-world pack, configs, a GitHub Actions workflow, the offline verification prototype
scripts/                benchmark.sh, recorded-run.sh, the pentest, the docs, license-header and notices checks
```

`internal/pipeline/doc.go` and `internal/eval/doc.go` map each file to its stage.

## Testing

```sh
make check     # gofmt, go vet, go test -race -cover
make cover     # the real figure: every package's tests plus the CLI binary, merged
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
