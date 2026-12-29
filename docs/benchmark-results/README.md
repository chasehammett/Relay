# Relay benchmark handoff

The harness fixes are on `codex/line-verification` at `eb9ebef`. They preserve private candidate patches when workers exhaust their turns, stop identical retries, skip the verifier for empty integration diffs, and record tool outcomes. The full Go test suite passed before that push.

## Latest retest on RTX 5090

At Relay revision `7da4609`, Qwen3-Coder 30B ran the clamp case through both arms with the same file hints, 12 turns, 4,096-token context, one planned task, and transport retries disabled.

- **Solo passed**, with 1/1 hidden regressions and 3/3 existing tests in about 3 seconds. The patch changes the upper-bound branch to return `upper`.
- **Relay produced an empty integration patch** in about 28 seconds. The planner made two successful `edit_file` calls despite its read-only instruction. Both worker invocations made two edits and passed their task gates. Relay recorded one merge redo, no landed task, and skipped the verifier. The trace has no merge stderr, so the exact merge failure remains unconfirmed.
- **Confirmed fixture reproduction for the suspected cause.** On the same disposable base, an uncommitted edit to `clamp.go` caused Git to refuse a merge of the reference fix with “Your local changes … would be overwritten by merge.” The index had no unmerged entries. `PlanOnly` runs the planner in the integration checkout, and `workspace.Repo.Merge` currently wraps every merge command failure as a conflict. Together these explain a plausible failure path for the live run.
- **Timing and spend.** Median tunneled HTTP was 344 ms. The first inference probe took 50.5 seconds and warm probes took about 356 ms each. Vast showed zero instances after teardown. The balance fell by $0.58 ($9.71 to $9.13). Most of the estimate came from roughly 20 GB of inbound Ollama and model bytes, with about five minutes of compute. No new rental is open.

[Retest rows, passing solo patch, and timing](rtx5090-clamp.json)

## Evidence

- **Cloud run at `c4aa2b0`**. Qwen3-Coder 30B Q4_K_M and NVIDIA Gemma 4 E4B Q4_K_M each ran three synthetic Go cases in Relay and solo. All 12 attempts produced empty patches. The fixtures covered upper-bound clamp, singleton inclusive range, and already-aligned round-up. All three reference patches passed and all six empty or test-deletion controls were rejected.
- **Verifier**. Qwen correctly held the empty diffs and accepted a separately supplied known-good clamp patch. Gemma exhausted its turns on the same replay and returned no verdict.
- **Harness reproduction**. A scripted worker made a valid edit on turn five. The old Relay pipeline dropped the patch while the solo grader accepted it. A sixth turn passed both arms. The patched harness preserves the five-turn candidate outside integration and skips the empty verifier call.
- **Post-fix local run**. Qwen2.5 Coder 3B ran the clamp case at 12 turns, with file hints and automatic call retries disabled. Both arms produced empty patches. The worker's trace showed one successful grep and two failed `edit_file` calls, followed by completion before the turn cap. The trace recorded tool outcomes but did not establish why the edits failed.
- **Timing and spend**. Both Vast RTX 3090 rentals were destroyed. Estimated combined usage was $0.28. Median fresh HTTP calls through the two SSH tunnels took 209 ms and 797 ms. The second host was too slow to install Ollama, so both models were evaluated on the faster host. Gemma's first probe took 81.3 s, of which Ollama reported 81.2 s inside the server.

[Sanitized attempt results](attempts.jsonl)

## Resume here

1. Check current `main` before implementing. This retest used `7da4609`, and `main` had advanced by ten commits at handoff.
2. Reproduce the planner edit inside the real pipeline. Enforce read-only planner and verifier tool permissions at the executor boundary or isolate their workspaces. Assert the integration checkout stays clean before the merge.
3. Classify a real Git conflict using unmerged index entries and preserve a bounded, redacted Git error for other failures. Add regression coverage for a planner trying to edit, a dirty integration checkout, and an actual conflict. Keep the held candidate and required test-proof boundaries intact.
4. Rerun just this clamp pair on the revised code before renting for the full batch. Codex handled the SSH and cleanup for the recorded run. Claude can pick up the engineering from this benchmark without access to the rental.
