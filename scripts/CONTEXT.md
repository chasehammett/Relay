# scripts: repository checks and tools

One job: checks the Makefile and CI run, and tools for benchmarks and pentests.

## Inputs

- Working: the script you are changing, and the Makefile target that runs it.
- Reference: [CONTRIBUTING.md](../CONTRIBUTING.md#testing).

Do not load: the Go packages, except what a check reads.

## Process

1. Scripts use the standard library only and run from the repository root.
2. A check exits non-zero and lists every problem it finds, not just the first.
3. Benchmark scripts read keys from the environment and never write them.

## Outputs

- the script, and its Makefile target

## Check

`make lint` passes, and the script exits non-zero on a deliberately broken input.
