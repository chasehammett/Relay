# docs: what users read

One job: explain relay to people. Code facts live in code; docs link to them.

## Inputs

- Working: the one doc you are changing.
- Reference: [README.md](../README.md) for the index, and the code each doc names.

Do not load: the other docs, except to link them.

## Process

1. One home per fact: link to it rather than repeating it. Status and benchmark history live in `STATUS.md` and `benchmark-results/`, never in the README.
2. Notes passed between agents go in `handoffs/`.
3. Benchmark records are sanitized: no prompts, model output, provider error bodies, keys or private project names.

## Outputs

- the doc; a CHANGELOG entry when behaviour changed

## Check

`python3 scripts/check_docs.py` passes: every link, path, symbol, test, command, flag and config key a doc names exists.
