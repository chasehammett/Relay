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

## What it does

- **Orchestrates.** A strong model plans and reviews, cheaper models do most of the building, and your build and test commands decide what passes. Tasks run in dependency waves, each in its own git worktree, and merge into one integration branch. Your checkout is never touched. Workers can be a pool of models, and hard tasks go to a stronger one.
- **Works as a team.** With `"team": {"enabled": true}` the agents share a channel: named teammates, file claims before edits, live notes, and advisors a stuck model can ask. [TEAM.md](docs/TEAM.md)
- **Needs proof.** A `proof` command leaves evidence such as a test report, and the verifier must cite evidence relay can check for every requirement it passes. No proof, no merge. [DESIGN.md](docs/DESIGN.md#2-what-passed-means)
- **Survives failures.** Classified retries with backoff, fallbacks, a circuit breaker, time limits, budgets, crash-safe resume, and merges that never overwrite another task. A failure never becomes a reported success. [RESILIENCE.md](docs/RESILIENCE.md)
- **Measures itself.** `relay mine` turns your git history into tasks with hidden tests; `relay qualify` checks each task's tests can tell right fixes from wrong ones; `relay eval` grades relay, ablations, solo baselines and chaos scenarios with confidence intervals and paired tests. [EVALUATION.md](docs/EVALUATION.md)
- **Runs as a software factory.** A line of stations (brief, spec, review, build, QA, ship) with per-station models, a web control panel and a desktop app, on open-weight models on your own GPU or any API. [FACTORY.md](docs/FACTORY.md)
- **Spends carefully.** Prompt caching, prompts sized to each model's window, and `solo_first`: one agent tries first and the team takes over only if it does not pass. [COST.md](docs/COST.md)
- **Has its own agent harness** for models reached through an API: targeted edits, repaired tool calls, context compaction, read-only judges. `relay agent` runs it in your checkout. [HARNESS.md](docs/HARNESS.md)

## Quick start

```sh
go install github.com/chasehammett/relay/cmd/relay@latest   # or download from Releases
relay init                                  # writes relay.json
relay doctor                                # checks git, agents, credentials, gates, budget
relay trust                                 # allow the commands relay.json runs
relay run "add rate limiting to /login"     # plan, build in parallel, verify
relay view <run-id> -open                   # every call, retry and gate, with cost
```

Desktop apps for macOS, Windows and Linux are on [Releases](https://github.com/chasehammett/relay/releases). Everything else, including agents, routing and configuration, is in [docs/USAGE.md](docs/USAGE.md).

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

## Docs

- [learn/](docs/learn/README.md): start here, from "what is a coding agent?" to measuring relay, in eight short pages
- [USAGE.md](docs/USAGE.md): install, run, agents, routing and configuration
- [STATUS.md](docs/STATUS.md): reviews, security testing, benchmark results so far, and what is unproven
- [DESIGN.md](docs/DESIGN.md): architecture, the reasoning behind each decision, the configuration reference, and how relay compares
- [EVALUATION.md](docs/EVALUATION.md), [RESILIENCE.md](docs/RESILIENCE.md), [HARNESS.md](docs/HARNESS.md), [TEAM.md](docs/TEAM.md), [FACTORY.md](docs/FACTORY.md), [COST.md](docs/COST.md), [MODELS.md](docs/MODELS.md), [SIMULATION.md](docs/SIMULATION.md), [FINDINGS.md](docs/FINDINGS.md)
- [CONTRIBUTING.md](CONTRIBUTING.md): project layout and testing
- [SECURITY.md](SECURITY.md) and [CHANGELOG.md](CHANGELOG.md)

## License

Copyright 2026 Chase Hammett. relay is licensed under the Apache License 2.0: see [LICENSE](LICENSE) and [NOTICE](NOTICE). Every source file carries the same notice. The skill packs and fonts relay bundles keep their own licenses (MIT and the SIL Open Font License, listed in NOTICE), and the Go modules compiled into the binaries are listed with their licenses in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
