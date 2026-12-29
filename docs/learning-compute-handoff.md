# Relay engineering handoff

## Build A1 first

This is the first slice of Relay's learning and compute design. Use the existing Go pipeline, local CLI and Line entry points. Ship the two artifacts below for one disposable Git fixture. Keep provider calls, remote provisioning, new UI, training, and routing changes outside this slice.

Start from `main`. This handoff was written against `bba34cf`, which includes merge failure diagnostics and redaction. Keep the [RTX 5090 clamp benchmark](benchmark-results/README.md) as historical evidence and run a fresh fixture on the implementation revision.

## 1. Generate a private RUN.md

Use the existing per-run directory and the authoritative report, checkpoint, ledger and artifact references. Render on durable checkpoint and at closeout. Use one renderer for the CLI and the Line's pipeline path. Write atomically. A missing or stale view can be regenerated from authoritative state.

Keep the view short. Include task and run ID, workspace/repo and pinned base, worktree or integration ref, workflow and policy version where available, current phase, verified check and revision references, unresolved blockers or approvals, and the next safe action. Link to evidence by scoped reference. Omit secrets, raw prompts, unnecessary absolute paths and private source content. A person can read the file, but its text grants no permissions and cannot advance the run. Existing runs without the view keep their existing resume behavior.

## 2. Persist RunOutcome/v1

Derive the record from durable evidence at a finished, failed, denied or interrupted checkpoint. Keep it in the same private run area. Use a stable outcome identity based on the run and checkpoint identity or digest. A retry of the same checkpoint must reuse the identity. A later checkpoint can produce a new record that references the earlier one.

| Field group | Minimum contents |
| --- | --- |
| Identity | Contract version, outcome identity, run and checkpoint references, workspace/repo, exact base and result revision if one exists |
| Execution | Workflow and policy versions where known, model/harness/worker identity, and ended or observed time |
| Evidence | Exact check and revision references, integration result, and sanitized reason. Keep local and provider evidence distinct. |
| Disposition and usage | Verified success, verified regression, model/tool failure, harness failure, denied, infrastructure failure, interrupted, or unknown. Record elapsed time, measured versus estimated cost, and unavailable fields explicitly. |

A skipped verifier, empty integration diff, stale evidence or missing required test proof cannot yield verified success. A known model output and a failed merge can coexist. Use the confirmed failure boundary from the evidence so a merge failure does not become a model-quality result by default.

## Acceptance

- **RLY-LC-01.** Extend the disposable CLI interruption/resume fixture. Stop after a saved checkpoint, reopen from `RUN.md` and the actual checkpoint without chat history, and finish. Verify that completed work or an admitted effect does not repeat. Corrupt the Markdown and confirm it cannot change authority or the resume binding.
- **RLY-LC-02.** Exercise completed, failed, denied and interrupted dispositions, plus stale or missing evidence. Re-export a checkpoint and prove it does not duplicate the record. Confirm that an interrupted record can remain available after a later success. Verify redaction with a synthetic canary. Retain the exact revision, fixture ID, commands and artifact paths with the check results.

Start with [CLI run](../cmd/relay/cmd_run.go), [CLI resume](../cmd/relay/cmd_resume.go), [pipeline resume](../internal/pipeline/resume.go), [factory runner](../internal/factory/relay.go) and the [existing interruption test](../cmd/relay/main_test.go). Favor the current checkpoint and write helpers. Run the focused tests, then the applicable Go suite. The implementation handoff should state which path generated the records and show sanitized sample outputs.

## Design references for later slices

- Infinitary's decision card presents one question with evidence and approve, decline, and defer actions. Use that interaction for a Relay decision tied to a run and exact revision. Deferral leaves mandatory checks blocked. [Decision cards](https://docs.getinfinitary.com/cards-and-decisions/)
- T3 Code keeps the project/thread list visible and puts worktree, changes and child-task lineage beside the run. Use that approach for a Line attention queue and evidence drawer with clear stale, missing, and blocked states. Keep Relay's own visuals and keyboard interactions. [Desktop and mobile examples](https://t3.codes/)
- Start the compute selector in shadow mode after A1. Show an explainable recommendation over only eligible profiles. Test the remote reconnect and optional NOCA desktop QA slices separately. Required test proof, approvals and execution boundaries remain in force.
