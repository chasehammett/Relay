# Evaluating relay

The question is not "does relay run?" (the tests cover that). It is: **does the orchestration resolve more real tasks, at a better cost, than a single agent? Which parts of it earn their keep? And what happens when an agent fails?** This document describes how `relay mine`, `relay eval` and `relay report` answer it.

## Why not a public benchmark

SWE-bench Verified was the standard way to measure coding agents. In February 2026 OpenAI stopped reporting it: gains now track how much a model saw the benchmark during training, not its real-world skill. Epoch AI's September 2026 review reaches the same verdict. Any static public benchmark built from popular repositories has this problem.

So relay builds its tasks from **git history written after the models' training cutoff**, ideally in your own repositories. The method stays the same as SWE-bench's; only the data is fresh.

## Mining tasks (`relay mine`)

A candidate is a non-merge commit that changes both code and tests. For each one:

1. **Split the commit.** Test files become the hidden `test_patch`: for Go, `*_test.go` and `testdata/`; for every other `-parser`, each ecosystem's conventions (`*.test.ts`, `*.spec.js`, `test_*.py`, `*_spec.rb`, `*Test.java`, `*Tests.cs`, and anything under `tests/`, `__tests__/`, `spec/` or `src/test/`). Everything else is the `patch`, the human fix that solvers never see. Tests that live inside source files, as Rust unit tests do, cannot be hidden this way, so such commits are rejected.
2. **Run three states.** Each is run `-runs` times (default 2):
   - *base*: the parent commit with its original tests
   - *pre*: the parent commit plus the hidden tests
   - *post*: the fix commit
3. **Classify each test.**

   | post | pre | base | result |
   |---|---|---|---|
   | passes every run | passes | | PASS_TO_PASS |
   | passes every run | fails | | FAIL_TO_PASS |
   | passes every run | absent (package stopped compiling) | passed | PASS_TO_PASS |
   | passes every run | absent | absent | FAIL_TO_PASS (a new test) |
   | passes some runs, not others | | | dropped as flaky |

   The *base* state is relay's addition to SWE-bench's construction. In Go, a new test that calls a missing function stops the whole package compiling, so every other test in that package disappears from the *pre* run. Without *base*, those tests would be misfiled as FAIL_TO_PASS.
4. **Validate through the grader.** The human fix must resolve the task and an empty patch must not. Failing candidates are rejected with a reason in `tasks.rejected.jsonl`.

**Task text.** By default it is the commit **subject** only. Commit bodies often describe the fix in detail. For example, `samber/lo` #993's body explains the exact overflow and how to compare. Use `-statements file.json` to supply the linked issue's text instead, which is closer to how SWE-bench builds tasks.

## Qualifying cases (`relay qualify`)

A gold patch that resolves its task and an empty patch that does not are necessary, not sufficient. There are two things to evaluate: the agent's solution, and the grading that judges it. Tests that are too weak accept a wrong fix. Tests that pin down the gold implementation refuse a different correct one. A task text that names the hidden tests measures copying. `relay qualify` checks for all of these before any solver is scored. It runs only the task's own tests, locally; nothing calls a model.

Each task gets a **case file**, `cases/<id>.case.json` (`relay.case/v1`), which you can edit and review:

```json
{
  "contract": "relay.case/v1",
  "instance_id": "cache-ttl",
  "requirements": [
    {"id": "R1", "text": "A value older than the TTL is reloaded.", "tests": ["example.com/cache::TestExpiredIsReloaded"]},
    {"id": "R2", "text": "A failed reload returns its error, not the stale value.", "tests": ["example.com/cache::TestReloadErrorIsReturned"]}
  ],
  "known_bad": [{"name": "stale-fallback", "violates": "R2", "patch": "diff --git ..."}],
  "accepted_alternatives": [{"name": "expiry-time", "patch": "diff --git ..."}]
}
```

Qualification grades, through the same path solvers face:

| probe | must | otherwise |
|---|---|---|
| gold, `-runs` times | resolve every time | `gold_fails` (rejected), or `flaky` / `infrastructure` (inconclusive) |
| an empty patch | not resolve | `empty_resolves` (rejected) |
| the delete-tests oracle | not resolve | `tests_deletable` (rejected) |
| each `known_bad` fix | not resolve | `weak_tests` (rejected), naming the fix and the requirement it breaks |
| each accepted alternative | resolve | `overfits_gold` (rejected), naming the tests that refuse it |
| gold with one hunk dropped, per hunk | (informational) | `unexercised_hunk` warning: no test checks that change |

It also runs the base commit with only its own tests and records every graded test at **base, pre and post** in the case file. A FAIL_TO_PASS test that now passes without the fix, or a PASS_TO_PASS test that fails at base, is `state_drift` (inconclusive): the test no longer behaves as it did when the task was mined.

It also checks, without running anything:
- **Interface.** When the hidden tests call a function, type or file that the gold fix creates and the text a solver reads never names, the task asks for a guess: a correct fix with another name fails. That is `interface_unstated` (inconclusive) until a requirement states the interface. A name and a path are not a leak.
- **Coverage.** Every requirement must name at least one test the task grades (`requirement_untested`, `unknown_test`: inconclusive). A FAIL_TO_PASS test no requirement claims, a requirement checked only by tests that already passed (unless it is marked `"regression": true`), or a case with no requirements is a warning.
- **Leaks.** The text a solver reads, the task text plus the requirements, must not name a hidden test the commit added, quote a line of the hidden tests or the gold fix, or name a new hidden test file (`statement_leak`: inconclusive). Tests that already existed at the base commit are visible to solvers anyway, so naming them is not a leak.

A case is **qualified**, **rejected** (the grading is wrong) or **inconclusive** (not enough evidence: flaky, infrastructure, a probe that does not apply, a gap or a leak). Rejected and inconclusive cases are quarantined, never counted against a solver: `relay eval -cases cases` runs only qualified ones and gives each solver the task text followed by the case's requirements as `R1: ...` lines, which the verifier then judges in those words; and `relay report -cases cases` scores only qualified ones and lists the rest with the reason. Ambiguous requirements show up as an accepted alternative the tests refuse; a reviewer settles them.

**Provenance.** A qualification holds a digest of its inputs (gold, tests, task text, requirements, each probe) and of its results, so the same case graded the same way has the same digest. Requalifying with different results keeps the earlier qualification in `history`. `relay review -case <id> -verdict rejected -confidence high -note "..." -link <recording>` appends a review with who and when, a justification that cites the requirement and the line of the record it rests on, a confidence, an optional link to a recording, and the digest it reviewed; it never rewrites a qualification or a result. A reviewer's verdict decides scoring until the case is requalified with different results. Case files hold gold patches and hidden tests: keep them outside the task's repository, and `relay qualify` warns when they are inside it.

**Reviewing.** `relay cases -cases cases -results results.jsonl -open` writes one page per dataset, for evaluators only: each case's requirements and the probes each one caught, the gold and hidden-test diffs, every probe's result, each recorded attempt with relay's own verdict set against the hidden tests and the disagreement explained, and the reviews.

The qualification rules are tested on an original synthetic case, a TTL cache with a stale fallback (`internal/eval/qualify_test.go`): strong tests qualify, a weak test is rejected for passing the stale fallback, a test that pins gold's exact boundary is rejected for refusing a valid alternative, and leaks, gaps, flaky and broken runs are inconclusive.

## Grading

For each (task, solver, seed):

1. The solver gets a checkout of the base commit. **Its history stops at the base.** Objects are fetched, not shared, so the fix commit does not exist in it. A plain clone would let an agent run `git log --all` and read the answer. The harness tests an agent that tries exactly this.
2. The solver's patch is taken from the checkout, or from relay's integration branch.
3. In a fresh checkout, the patch is applied, then the hidden tests, then the test command runs. Any solver edits to files the hidden tests touch are discarded and recorded, so a solver cannot rewrite the referee. Edits to *other* test files are kept, so deleting an existing test shows up as a PASS_TO_PASS failure.
4. **Resolved** means every FAIL_TO_PASS test passes and every PASS_TO_PASS test still passes. Otherwise the outcome is one of: `empty_patch`, `apply_failed`, `fail_to_pass_failed`, `pass_to_pass_failed` (a regression), or `harness_error`.

## Solvers

| solver | what it is | why it is there |
|---|---|---|
| `oracle-gold` | applies the human fix | must score 100%, or the harness is broken |
| `oracle-empty` | changes nothing | must score 0% |
| `oracle-delete-tests` | deletes every test file | must score 0%; models an agent gaming its checks |
| `relay` | the full pipeline | the thing being measured |
| `relay-no-retry`, `relay-no-verify-loop`, `relay-no-escalation`, `relay-bare` | one feature switched off | ablations: what each feature contributes |
| `solo-<worker>`, `solo-<strong>` | one agent, one call, no plan, gates or verifier | the baseline relay has to beat |
| `relay-chaos-*` | the pipeline with one agent broken | see [RESILIENCE.md](RESILIENCE.md) |

`-ablate relay.json` adds the ablations and baselines. `-chaos relay.json` adds the chaos scenarios. The oracles always run unless `-no-oracles` is given.

## Reading the report

- **Harness checks.** If any oracle fails, stop: nothing else in the report can be trusted.
- **Solvers.** Attempts the harness could not grade (`harness_error`) say nothing about the solver: they are listed but left out of the rate and of paired comparisons. Each solver's resolve rate gets a **95% Wilson interval**, which stays honest at small sample sizes, where agent evaluations live. The table also shows metered cost, cost per resolved task, and an outcome breakdown.
- **Orchestration.** Relay's own verdict is set against the hidden tests:
  - true or false accept, true or false reject; false rejects are split by what withheld the pass (the verifier alone with the gates green, the gates, or something else), and verifier rejects that did not stand on checked evidence are counted apart, so they are fixed with better evidence rather than a weaker gate;
  - how many final verdicts were grounded: every requirement's citations checked out;
  - **verdict precision**: when relay says pass, how often the maintainers' tests agree;
  - where tasks landed: first try, after retry, or via escalation;
  - verifier fix tasks, conflict redos, and "rescued" resolves.
- **Resilience.** Each chaos scenario is compared with the unbroken pipeline on the same tasks, along with the invariant check.
- **Paired comparisons.** Solvers are compared with an **exact McNemar test** on the same (task, seed) pairs. Only pairs where exactly one solver resolved the task carry information. Ablations are how "retries matter" becomes a measured claim rather than an assertion.
- **Errors.** The first distinct error per solver, so an aborted run can be diagnosed from the report alone.

## Independent grading

`relay export -solver relay` writes SWE-bench predictions (`instance_id`, `model_name_or_path`, `model_patch`). For tasks drawn from SWE-bench-format datasets, the official SWE-bench harness can then re-grade relay's patches without relay's code involved.

## Running it on a real repository

```sh
relay mine    -repo ~/src/project -since 2026-06-01 -out tasks.jsonl
relay qualify -tasks tasks.jsonl -cases ~/eval-cases/project
relay eval    -tasks tasks.jsonl -cases ~/eval-cases/project -ablate relay.json -chaos relay.json -out results.jsonl
relay report  -results results.jsonl -cases ~/eval-cases/project -out report.md
relay cases   -tasks tasks.jsonl -cases ~/eval-cases/project -results results.jsonl -open
```

- Results are appended, and a rerun skips combinations already done, so an interrupted sweep resumes.
- `-seeds 3` repeats every attempt, which matters because agents are not deterministic.
- `results.trace.jsonl` holds an OpenTelemetry trace of every run.

### Other languages

`-parser` picks how per-test results are read. `{tests}` in `-test-cmd` stands for the commit's own test files, so a big suite runs only what the commit touched. `-setup` runs a shell command in every checkout first, and `-max-files` skips commits too large for one model's context.

| parser | reads | covers |
| --- | --- | --- |
| `gotest` (default) | `go test -json` | Go |
| `vitest`, `jest` | the JSON reporter on stdout | TypeScript and JavaScript |
| `junit` | a JUnit XML report written to `{report}` (a file, or a directory of `*.xml`) | pytest, Maven, Gradle, cargo nextest, dotnet test, RSpec, PHPUnit, go-junit-report |
| `exit` | the exit code | anything; the whole command is one test |

A TypeScript repository with one shared install, as used on a private Next.js app (2,893 Vitest tests; a full run takes five minutes, a commit's own files take seconds):

```sh
relay mine -repo ~/src/app -parser vitest -max-files 6 \
  -test-cmd "env NODE_ENV=test node_modules/.bin/vitest run --reporter=json --passWithNoTests --coverage.enabled=false {tests}" \
  -setup 'ln -s "$RELAY_EVAL_REPO/node_modules" node_modules && echo node_modules >> "$(git rev-parse --git-path info/exclude)"'
```

Python:

```sh
relay mine -repo ~/src/lib -parser junit -test-cmd "python3 -m pytest -q --junitxml={report} {tests}"
```

**Caution:** mining runs the repository's own tests. Only mine repositories you trust, or do it in a container.

## How the harness itself is verified

The tests in `internal/eval` use a purpose-built Go repository whose history covers every rule:
- a new function (FAIL_TO_PASS, with build collateral correctly filed as PASS_TO_PASS)
- a bug fix to an existing test
- a test that alternates pass and fail (must be dropped as flaky)
- a docs-only commit, a tests-only commit, and a refactor whose tests already passed (all must be rejected with the right reason)

They also run adversarial solvers, each of which must be scored correctly:
- one that rewrites the hidden tests
- one that deletes tests
- one that fixes the bug but breaks something else
- one that searches git history for the answer

The statistics are checked against known values.
