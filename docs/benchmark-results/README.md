# Relay benchmark handoff

The harness fixes are on `codex/line-verification` at `eb9ebef`. They preserve private candidate patches when workers exhaust their turns, stop identical retries, skip the verifier for empty integration diffs, and record tool outcomes. The full Go test suite passed before that push.

## Evidence

- **Cloud run at `c4aa2b0`**. Qwen3-Coder 30B Q4_K_M and NVIDIA Gemma 4 E4B Q4_K_M each ran three synthetic Go cases in Relay and solo. All 12 attempts produced empty patches. The fixtures covered upper-bound clamp, singleton inclusive range, and already-aligned round-up. All three reference patches passed and all six empty or test-deletion controls were rejected.
- **Verifier**. Qwen correctly held the empty diffs and accepted a separately supplied known-good clamp patch. Gemma exhausted its turns on the same replay and returned no verdict.
- **Harness reproduction**. A scripted worker made a valid edit on turn five. The old Relay pipeline dropped the patch while the solo grader accepted it. A sixth turn passed both arms. The patched harness preserves the five-turn candidate outside integration and skips the empty verifier call.
- **Post-fix local run**. Qwen2.5 Coder 3B ran the clamp case at 12 turns, with file hints and automatic call retries disabled. Both arms produced empty patches. The worker's trace showed one successful grep and two failed `edit_file` calls, followed by completion before the turn cap. The trace recorded tool outcomes but did not establish why the edits failed.
- **Timing and spend**. Both Vast RTX 3090 rentals were destroyed. Estimated combined usage was $0.28. Median fresh HTTP calls through the two SSH tunnels took 209 ms and 797 ms. The second host was too slow to install Ollama, so both models were evaluated on the faster host. Gemma's first probe took 81.3 s, of which Ollama reported 81.2 s inside the server.

[Sanitized attempt results](attempts.jsonl)

## Since this run

- A builder (and the solo arm) that says it is done without changing a file is told so once and asked to make the change or say why none is needed. Both arms get the same follow-up, so the comparison stays fair.
- Failed `edit_file` and `write_file` calls are counted by reason in the harness stats (`edit_failures`: `old_not_found`, `old_not_unique`, `old_empty`, `no_change`, `missing_file`, `bad_arguments`, `path_outside_checkout`, `git_dir`, `hook_blocked`, `other`). No paths or code are kept.
- Relay's records now carry the total harness stats of its builders under `harness`, as solo's always did, so both arms show turns, edits, nudges and edit failures side by side.

These address resume step 1 without a GPU. The next run should show whether the empty patches came from models quitting early or from edits that failed, and which kind.

## Resume here

1. Reproduce a failed `edit_file` call with a deterministic fixture and add safe, actionable error categories or feedback. Preserve the patch review and test-proof boundaries in `eb9ebef`.
2. Rerun the clamp alone with the same budget and file hints in both arms. Record attempted edits, edit failure reasons, verified fixes, and cold versus warm timing. Run the other two cases only after the smoke test yields actionable evidence.
3. Use one verified on-demand GPU with more headroom if the next remote test is approved. Keep Relay and hidden checks local, capture the model digest and actual rental quote, and remove the rental at finish. No follow-up GPU is running.
