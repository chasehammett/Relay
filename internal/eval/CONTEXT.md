# internal/eval: measuring relay

One job: turn git history into tasks with hidden tests, check those tasks can be trusted, grade solvers on them, and report.

## Inputs

- Working: the stage you are changing; `doc.go` maps files to stages (mine, qualify, grade, solvers, report).
- Reference: [docs/EVALUATION.md](../../docs/EVALUATION.md).

Do not load: the pipeline's internals; solvers reach relay through `solver_relay.go` only.

## Process

1. Solvers never see the gold patch, the hidden tests or a case file; their checkout's history stops at the base.
2. A case that is not qualified, and an attempt the harness could not grade, never count against a solver.
3. Every new rule gets a synthetic fixture test: `fixture_test.go` (Go history) or `qualify_test.go` (the TTL cache case).

## Outputs

- code and tests; EVALUATION.md for any rule a user relies on

## Check

`go test -race ./internal/eval/` passes; the oracles still score gold 100%, empty and delete-tests 0%.
