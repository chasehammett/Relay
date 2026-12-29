# relay: start here

relay is a Go CLI that runs coding agents as a team and measures the result against hidden tests. This file routes; it holds no content. CLAUDE.md, GEMINI.md and the Copilot, Cursor and Windsurf files point here. Every working folder has a `CONTEXT.md` contract: read it before changing that folder.

## Where things live

| folder | what it holds |
|---|---|
| `cmd/relay/` | the CLI, one `cmd_*.go` per command |
| `internal/` | the packages; each one's first comment says its job ([CONTRIBUTING.md](CONTRIBUTING.md#project-layout) maps them) |
| `docs/` | user docs, design, status, benchmark results |
| `examples/` | keyless demos, ready-made configs, the simulation |
| `scripts/` | benchmark, pentest, and the docs, license and notices checks |
| `desktop/` | the desktop app, its own Go module |

## Where to go for a task

| task | read first |
|---|---|
| add or change a command or flag | `cmd/relay/CONTEXT.md` |
| change how a run plans, builds, merges or verifies | `internal/pipeline/CONTEXT.md` |
| change the agent loop, tools or an API adapter | `internal/agent/CONTEXT.md` |
| change mining, qualification, grading or the report | `internal/eval/CONTEXT.md` |
| change the factory line, stations or the vault | `internal/factory/CONTEXT.md` |
| change the panel's API or web UI | `internal/server/CONTEXT.md` |
| write or fix documentation | `docs/CONTEXT.md` |
| add a demo or a config example | `examples/CONTEXT.md` |
| add a repository check or script | `scripts/CONTEXT.md` |
| a config field | `internal/config/` and [DESIGN.md](docs/DESIGN.md#configuration-reference) |
| how agents find instructions, the ICM walk test, pointer files | `internal/icm/` (`relay icm check`) |

## Rules for every change

- Commits carry the developer's own name as author and one line saying what an agent did. No co-author trailers or tool footers.
- Never write a token, key or private project name into a file, commit or results record. Benchmark records are sanitized before they are committed.
- A behaviour change comes with a test that fails without it. Docs that name code must name code that exists.

## Check

`make check` (gofmt, vet, race tests) and `make lint` (staticcheck, errcheck, govulncheck, complexity 15, docs and license checks) both pass before a commit.
