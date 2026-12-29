# cmd/relay: the command line

One job: parse flags and call into `internal/`. Commands hold no logic a test of the package could not reach.

## Inputs

- Working: the `cmd_<name>.go` you are changing, and `main.go` (the command table and usage text).
- Reference: [docs/USAGE.md](../../docs/USAGE.md) for how commands are described to users.

Do not load: other commands' files, `internal/` packages you are not calling.

## Process

1. A new command is a `cmd_<name>.go` file plus one line in the `commands` map and one in `usage` in `main.go`.
2. Flags are defined in the command's own `flag.NewFlagSet`; the docs checker verifies every flag a doc names.
3. Logic goes in the package; the command only wires it. End-to-end behaviour is tested in `main_test.go` against the built binary.

## Outputs

- the command file; `main.go` usage; the doc that describes it

## Check

`go test ./cmd/relay/` passes, and `python3 scripts/check_docs.py` finds every command and flag the docs name.
