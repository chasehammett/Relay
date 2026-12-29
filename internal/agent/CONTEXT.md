# internal/agent: agents and relay's harness

One job: run one agent call, through a CLI, Bedrock, the Anthropic API or any OpenAI-compatible server, with relay's own tool loop for API models.

## Inputs

- Working: `harness.go` (the loop), `tools.go` and `search.go` (the tools), `repair.go` (tool-call repair), or the adapter you are changing.
- Reference: [docs/HARNESS.md](../../docs/HARNESS.md).

Do not load: the pipeline and factory; they only see the `Agent` interface in `agent.go`.

## Process

1. Tools stay confined to the checkout (`containment_test.go`); read-only calls get read-only tools.
2. A repaired call is counted, and repair only accepts names of real tools.
3. Each edit failure records its reason (`edit_failures.go`).
4. Adapters are tested against fake servers that speak the real wire format.

## Outputs

- code and tests; HARNESS.md when behaviour a user sees changes

## Check

`go test -race ./internal/agent/` passes, including the eight scripted failure modes in `harness_scenarios_test.go`.
