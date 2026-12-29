# Run 20261229-082935-6bf7ab

> A view of this run's checkpoint (`report.json`), rebuilt each time the run saves one. Relay never reads this file: editing it changes nothing, grants nothing and cannot advance the run.

| | |
| --- | --- |
| Goal | two files |
| Repository | repo |
| Base | `3bb02df7748d` |
| Integration | `relay/20261229-082935-6bf7ab/integration` at `94e6b5a712d9` |
| Workflow | cli resume · v0.9.0 |
| Policy | relay.json sha256:5365c49a8d4164a2 |
| Phase | passed, round 1 |
| Updated | 2026-12-29T08:29:36Z |

## Verified

- gates: pass at `94e6b5a712d9`
- verifier: pass at `94e6b5a712d9`
- proof: not configured
- outcome: **verified_success**, `outcomes/ro-4b1aeab19a4fd534a6cb.json`

## Tasks

- r1 `a` merged (1 attempt(s))
- r1 `b` merged (1 attempt(s))

## Next safe action

Review the change: `git diff 3bb02df7748d..relay/20261229-082935-6bf7ab/integration`. Merge it or open a pull request (`relay pr 20261229-082935-6bf7ab`).

## Evidence

Paths are relative to this run's directory.

- `report.json`: the checkpoint, which resume reads
- `ledger.jsonl`, `events.jsonl`: every agent call's cost, every state change
- `outcomes/`: outcome records, one per closed-out checkpoint
