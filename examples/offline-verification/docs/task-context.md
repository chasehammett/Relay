# Task context

## Inputs

- Repository rules live in the applicable `AGENTS.md` or equivalent project instruction files.
- An app-created task lives in the Relay user-data directory at `tasks/<task-id>/`. The versioned `task.json` stores the objective, checkout, exact commit, admitted files, test, expected count, ledger location and run identity.
- `CONTEXT.md` is the human and agent entry point. Its sections list inputs, process, output, check, status and the next action. The app refreshes it from the task record and ledger.

## Process

1. Create a task in the Mac app, describe what to verify, enter the committed test and its dependencies, and choose the checkout root.
2. Inspect the handoff and approve the offline check. The controller starts or reuses one worker. The objective is handoff text. The structured inputs control execution.
3. After reopening Relay, choose **Last task** and **Show in Finder** to locate the working file. Use **Resume saved task** for a recoverable run. A rejected verification requires a corrected task. Keep generated files in the task folder and put stable repository guidance in the repository itself.

## Outputs and check

Expect one local run receipt for the task ID with the commit, input hashes, test outcomes and cleanup evidence. Confirm the receipt matches the objective and current checkout before using it. A saved or copied handoff can become stale. Read the ledger through Relay to refresh it.

Cold handoff check. Start with only `CONTEXT.md` and identify the exact commit, admitted files, expected test result, status and next action. Reopen the app and verify those against the actual receipt.

## Model routing

The current route is deterministic offline verification with one worker and zero model calls. A future coding route needs an approved provider profile, an explicit task budget, and scoped context assembled from the objective, applicable repository guidance, relevant source and the most recent receipt. Reserve budget before dispatch. Send a worker only its assigned context and add workers only for independent scoped work. Save completion and failure evidence by task ID so a replacement worker can pick up from the same handoff.
