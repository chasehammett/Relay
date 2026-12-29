# examples: demos and ready-made configs

One job: show relay working without keys, and give configs to copy.

## Inputs

- Working: the example folder you are changing and its own README or `demo.sh`.
- Reference: [docs/USAGE.md](../docs/USAGE.md) lists the configs.

Do not load: other examples.

## Process

1. Demos run with scripted agents and no network; each says what it proves and what it does not.
2. A new config in `configs/` validates (`relay doctor` accepts it) and gets a row in USAGE.md.

## Outputs

- the example and its row in USAGE.md

## Check

the demo runs to completion, and the example tests in `make check` pass.
