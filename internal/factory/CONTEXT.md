# internal/factory: the software factory line

One job: move work items through stations, and write the line out as the vault.

## Inputs

- Working: `doc.go` lists which file does what (`foreman.go` runs the line, `dispatch.go` starts items, `routing.go` decides where a visit goes, `vault.go` writes the vault).
- Reference: [docs/FACTORY.md](../../docs/FACTORY.md).

Do not load: the panel UI and the pipeline's internals.

## Process

1. The store under `.git/relay/factory` is the truth; the vault is a mirror rebuilt from it.
2. The vault is an ICM workspace: a small `AGENTS.md`, pointer files, a contract on every station, a check line on every visit, and links that resolve (`TestVaultIsAWalkableWorkspace`).
3. Line behaviour is tested end to end on real repositories in the factory tests; the multi-agent simulation (`make sim`) drives the built binary.

## Outputs

- code and tests; FACTORY.md for station or panel behaviour

## Check

`go test -race ./internal/factory/` passes, and `make sim` when the line's flow changes.
