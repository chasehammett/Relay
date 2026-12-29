# Status

Where relay stands: what has been checked, what the benchmarks show so far, and what is still unproven. Release-by-release changes are in [CHANGELOG.md](../CHANGELOG.md).

## Reviews and security

- **Independent review, December 2026.** It attacked relay as a distributed system, caused every failure for real, and mutation-tested the suite. It found two cases that reported a wrong pass and eleven other problems. All are fixed, each with a test that reproduces it.
- **Security test, late December 2026.** It attacked the control panel and the agent sandbox and found one hole, a symlink into `.git`, now closed. `make pentest` repeats its 244 attacks in CI.
- **Trust and sandboxing.** relay asks before running a relay.json you have not trusted. On Linux it can run every command on agent-written code in a bubblewrap sandbox, with your keys hidden and the network off.

Every finding, its fix and its test: [FINDINGS.md](FINDINGS.md) and [SECURITY.md](../SECURITY.md).

## Benchmarks so far

The attempts and their sanitized records are in [benchmark-results](benchmark-results/README.md).

| when | what ran | what it showed |
|---|---|---|
| first smoke run | relay and a solo agent, the same local Qwen model, one synthetic Go bug | relay's patch passed the hidden tests although its verifier withheld a pass; the solo agent hit its turn limit |
| rented RTX 3090 | Qwen3-Coder 30B and Gemma 4 E4B, three synthetic Go bugs | none of 12 attempts changed any code: the models answered in text or their edits failed, and the harness accepted that. Builders that claim to be done without changing a file are now asked again, a builder that runs out of turns keeps its patch, and every failed edit records why |
| rented RTX 5090 | Qwen3-Coder 30B on the clamp bug | solo fixed it in three seconds; relay lost its own correct fix because that build let the planner edit the shared checkout and Git then refused the merge. Planners are now read-only and stray edits are cleared before merging |
| December 29, OpenRouter | Gemma 4 31B, Nemotron 3.5 Super and gpt-oss-20b on the three Go bugs, 135 graded attempts | after four harness fixes found in those runs, relay solved every attempt and solo all but one: bugs this small do not separate the two on accuracy. Relay cost up to three times as much; `solo_first` kept its checks at 41% to 87% of that |
| December 29, OpenRouter, v0.13 | the same models and bugs with the evidence-grounded verifier, plus 10 tasks mined from a private TypeScript app | two calc tasks accepted a hardcoded fix; on the app, relay passed 8 attempts and the hidden tests rejected 7, all on gates that never ran the asked-for behaviour. See [benchmark-results](benchmark-results/README.md#v013-grounded-verifier-and-qualified-cases) |
| December 29, OpenRouter, v0.14 | rebuilt calc tasks with multi-value tests, strict evidence by default, requirements and interfaces given to solvers | calc 27/27 resolved, 4 correct fixes refused for citing a gate rather than a test; on the app the gate passed 7 attempts, the hidden tests rejected 5, and strict mode refused all 5 (and 2 correct ones). See [benchmark-results](benchmark-results/README.md#v014-strict-evidence-stated-requirements) |

**Unproven:** whether relay beats one agent alone on harder tasks.

## Measurement quality

Benchmark cases are qualified before they count. `relay qualify` rejects a task whose tests accept a known-bad fix or refuse a valid alternative, and marks one inconclusive when its text leaks the hidden tests, a requirement has no test, or a run is flaky. The verifier must cite evidence relay can check for every requirement it passes. See [EVALUATION.md](EVALUATION.md#qualifying-cases-relay-qualify).

## Experimental

These work and are tested, but are frozen until the benchmark settles the central claim, because they add surface without strengthening it: `relay mcp`, `relay tune`, `relay spec` and the issue-label workflow.

## Prototypes

The [Milestone A offline verification prototype](../examples/offline-verification/README.md) documents and tests a local, isolated verification worker, task grants and review evidence contracts.
