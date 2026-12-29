# Relay benchmark handoff

The harness fixes are on `codex/line-verification` at `eb9ebef`. They preserve private candidate patches when workers exhaust their turns, stop identical retries, skip the verifier for empty integration diffs, and record tool outcomes. The full Go test suite passed before that push.

## v0.14: strict evidence, stated requirements

December 29, through OpenRouter, one seed per arm, about $1.35 in all. Records: [v014-strict-evidence.json](v014-strict-evidence.json).

What changed since v0.13: the calc tasks were rebuilt with tests that check several values each, so a hardcoded answer no longer passes and all three qualify. Solvers now get the case's numbered requirements and the interface they must provide. The verifier runs in strict mode by default: a requirement counts as satisfied only on a named test seen in a gate's output, or on a proof artifact. Solver-written test files are left out of grading, so a solver test that reuses a hidden test's name cannot break the grade.

**Calc, three models, relay and `solo_first` (v14b run) and solo (v14):** 27 of 27 resolved. Relay accepted 14 of its 18 and rejected 4 correct fixes. All 4 were gpt-oss citing a whole gate instead of a named test, which is what strict mode is meant to refuse. Relay arms cost $0.134 against $0.016 for solo.

**Private TypeScript app, Gemma 4 31B, 10 qualified tasks with written requirements:**

| arm | resolved | relay's own pass | false accepts | false rejects | cost |
|---|---|---|---|---|---|
| solo | 2/10 | n/a | n/a | n/a | $0.18 |
| solo_first | 2/10 | 0/10 | 0 | 2 | $0.89 |

The finding that matters: **the gate passed on 7 relay attempts and the hidden tests reject 5 of them. Strict mode rejected all 5**, where v0.13's default mode accepted 7 such attempts. The price is the 2 correct fixes it also rejected. In every one of the 7 the verifier cited changed lines and the passing gate, but never a test by name, though the gate's Vitest output listed them. So strict mode is holding the line, and the cheap verifier is the weak part. Next: show the verifier the named tests that cover each changed file, and measure whether it then cites them. Do not relax the rule.

Stating the requirements helped the solvers: solo went from 0/10 to 2/10. `solo_first` still costs five times as much as solo for the same result here.

## v0.13: grounded verifier and qualified cases

December 29, through OpenRouter, one seed per arm, $0.75 in all. Records: [v013-grounded.json](v013-grounded.json).

**Qualification first (local, free).**
- The three calc bugs got case files with requirements, a realistic wrong fix and a valid alternative each. Every realistic wrong fix was caught (dropping the lower bound, widening the upper end, rounding down) and every alternative accepted.
- Two of the three tasks are **rejected**: a hardcoded answer passes, because each hidden test checks one value. Only `calc-03badfa31630` (InRange) qualifies.
- Ten tasks mined from a private Next.js and TypeScript app all qualify under the default probes, with no authored requirements yet. Many of their gold hunks (CSS, docs, UI copy) are checked by no test.

**Calc, Gemma 4 31B, Nemotron 3.5 Super, gpt-oss-20b, relay / solo_first / solo:** 26 of 27 resolved. 17 of 18 relay verdicts were grounded: every citation checked out.
- One correct Gemma fix was refused because the verifier cited the line after the change. The verifier prompt now shows each changed line's text, and the default mode accepts a citation within two lines of a change (strict mode still wants the line). A rerun cited the exact line and passed.
- gpt-oss's planner returned an empty plan twice on one task, so relay changed nothing. solo_first, which skips the planner, solved it.

**Private TypeScript app, Gemma 4 31B, commit subject as the task text:**

| arm | resolved | relay's own pass | hidden tests agree | cost |
|---|---|---|---|---|
| solo | 0/10 | n/a | n/a | $0.20 |
| solo_first | 1/10 | 8/10 | 1/8 | $0.48 |

The finding that matters: **relay passed 8 attempts and the hidden tests reject 7 of them, every one with a grounded verdict.** The verifier cited real changed lines and a gate that passed, but the gate (Vitest on tests related to the changed files) never ran the behavior the task asked for. That is the "green unrelated gate" a verdict must not rest on. In the default evidence mode a passing gate counts as a check that ran; with `"verifier_evidence": "strict"`, only a named test seen in a gate's output or a proof artifact counts, so these passes would have been unverified. One-line task texts also leave the models guessing what the hidden tests check. Next: strict mode on this app, a gate that prints test names, and statements with the linked issue or written requirements.

## OpenRouter runs, December 29

Three open models from three labs, each pinned to one host through OpenRouter (Gemma 4 31B and gpt-oss-20b on Amazon Bedrock, Nemotron 3.5 Super on Together). Every role used the same model. The three synthetic Go bugs (upper-bound clamp, inclusive singleton range, already-aligned round-up) were rebuilt as fix commits and mined with `relay mine`, one hidden failing test each. Each model ran every bug 5 times per arm: 135 graded attempts for about $0.27, and $0.56 for the whole session with the diagnostic runs. Relay's own metering came within 2% of what OpenRouter billed ($0.548 against $0.556). Relay revision `b5cf2531e617`.

| model | solo | relay | relay `solo_first` |
| --- | --- | --- | --- |
| Gemma 4 31B | 15/15, $0.0021 | 15/15, $0.0024 | 15/15, $0.0010 |
| Nemotron 3.5 Super | 15/15, $0.0017 | 15/15, $0.0035 | 15/15, $0.0025 |
| gpt-oss-20b | 14/15, $0.0007 | 15/15, $0.0022 | 15/15, $0.0019 |

Average cost per attempt. The oracles behaved: all 15 reference fixes passed, and all 30 empty or test-deleting patches were rejected.

- **On bugs this small, the models solve them alone.** Relay matched or beat solo on every model, but cost up to three times as much. These bugs do not separate the arms on accuracy. Harder tasks will, such as the ones `relay mine` takes from real commits.
- **`solo_first` keeps relay's checks at close to solo's cost.** It cost 41% to 87% of full relay. On Gemma it cost less than plain solo, because a worker told that the pipeline runs the tests stops when the fix is in, while solo Gemma spent 9 to 15 turns re-reading and re-editing on two of the bugs. The team never had to take over.
- **Most of the work was fixing relay, found by reading transcripts through a logging proxy.** In the first Gemma runs, relay lost to solo (4 of 5 against 5 of 5 on the clamp bug) and its builders used 15 to 20 turns to solo's 4. Four harness bugs caused it, all fixed in `b5cf2531e617`, and all of them apply to both arms:
  1. A worker that had already made its edit retried it until its turns ran out. `edit_file` now says when an edit is already applied, and a repeated failing call is called out.
  2. The planner told workers to "run `go test`", and workers with no command tool spent 10 to 15 turns hunting for a way. Workers are now told that the pipeline runs the checks, and planners are told not to ask.
  3. The planner learned `max_tasks` only from a rejected plan, which cost a second planner call per run. It is now stated up front.
  4. gpt-oss leaked `<|channel|>` into tool names, and Amazon Bedrock rejected the next request with HTTP 400. Names are now cleaned before they go back into the history. That took relay from 2 to 15 of 15 and solo from 8 to 14 of 15.
- **Pin the host.** Nemotron on Crusoe hit that host's shared rate limit (HTTP 429) before most calls, so it measured the host. The same model on Together solved everything. `extra_body` pins one host, so both arms always reach the same deployment.

[Per-attempt results, settings and exclusions](openrouter-calc.json). Error bodies are left out, because OpenRouter's include the account's user ID.

## Latest retest on RTX 5090

At Relay revision `7da4609`, Qwen3-Coder 30B ran the clamp case through both arms with the same file hints, 12 turns, 4,096-token context, one planned task, and transport retries disabled.

- **Solo passed**, with 1/1 hidden regressions and 3/3 existing tests in about 3 seconds. The patch changes the upper-bound branch to return `upper`.
- **Relay produced an empty integration patch** in about 28 seconds. The planner made two successful `edit_file` calls despite its read-only instruction. Both worker invocations made two edits and passed their task gates. Relay recorded one merge redo, no landed task, and skipped the verifier. The trace has no merge stderr, so the exact merge failure remains unconfirmed.
- **Confirmed fixture reproduction for the suspected cause.** On the same disposable base, an uncommitted edit to the fixture's clamp.go caused Git to refuse a merge of the reference fix with “Your local changes … would be overwritten by merge.” The index had no unmerged entries. `PlanOnly` runs the planner in the integration checkout, and `workspace.Repo.Merge` wrapped every merge command failure as a conflict (fixed in v0.8.2). Together these explain a plausible failure path for the live run.
- **Timing and spend.** Median tunneled HTTP was 344 ms. The first inference probe took 50.5 seconds and warm probes took about 356 ms each. Vast showed zero instances after teardown. The balance fell by $0.58 ($9.71 to $9.13). Most of the estimate came from roughly 20 GB of inbound Ollama and model bytes, with about five minutes of compute. No new rental is open.

[Retest rows, passing solo patch, and timing](rtx5090-clamp.json)

## Evidence

- **Cloud run at `c4aa2b0`**. Qwen3-Coder 30B Q4_K_M and NVIDIA Gemma 4 E4B Q4_K_M each ran three synthetic Go cases in Relay and solo. All 12 attempts produced empty patches. The fixtures covered upper-bound clamp, singleton inclusive range, and already-aligned round-up. All three reference patches passed and all six empty or test-deletion controls were rejected.
- **Verifier**. Qwen correctly held the empty diffs and accepted a separately supplied known-good clamp patch. Gemma exhausted its turns on the same replay and returned no verdict.
- **Harness reproduction**. A scripted worker made a valid edit on turn five. The old Relay pipeline dropped the patch while the solo grader accepted it. A sixth turn passed both arms. The patched harness preserves the five-turn candidate outside integration and skips the empty verifier call.
- **Post-fix local run**. Qwen2.5 Coder 3B ran the clamp case at 12 turns, with file hints and automatic call retries disabled. Both arms produced empty patches. The worker's trace showed one successful grep and two failed `edit_file` calls, followed by completion before the turn cap. The trace recorded tool outcomes but did not establish why the edits failed.
- **Timing and spend**. Both Vast RTX 3090 rentals were destroyed. Estimated combined usage was $0.28. Median fresh HTTP calls through the two SSH tunnels took 209 ms and 797 ms. The second host was too slow to install Ollama, so both models were evaluated on the faster host. Gemma's first probe took 81.3 s, of which Ollama reported 81.2 s inside the server.

[Sanitized attempt results](attempts.jsonl)

## Since the RTX 3090 run

- A builder (and the solo arm) that says it is done without changing a file is told so once and asked to make the change or say why none is needed. Both arms get the same follow-up, so the comparison stays fair.
- Failed `edit_file` and `write_file` calls are counted by reason in the harness stats (`edit_failures`: `old_not_found`, `old_not_unique`, `old_empty`, `no_change`, `missing_file`, `bad_arguments`, `path_outside_checkout`, `git_dir`, `hook_blocked`, `other`). No paths or code are kept.
- Relay's records now carry the total harness stats of its builders under `harness`, as solo's always did, so both arms show turns, edits, nudges and edit failures side by side.

These address resume step 1 without a GPU. The next run should show whether the empty patches came from models quitting early or from edits that failed, and which kind.

## Since the RTX 5090 retest

- **The planner edit came from old code.** The retest ran `7da4609`, whose pipeline predates read-only planners. On `main`, planner, verifier and advisor calls are read-only, and relay's harness refuses `edit_file`, `write_file` and their aliases in those calls (tested under five tool names). CLI agents get their own read-only flags where the CLI has one.
- **Merges no longer lose a fix to a dirty checkout.** `workspace.Repo.Merge` discards uncommitted changes in the integration checkout before merging and logs their paths. That covers anything that still edits it in place, such as a CLI agent without a read-only mode. It reports a conflict only when Git left conflicted files, and otherwise returns Git's own message, clipped to 800 characters.
- **Regression tests** cover a stray edit in the integration checkout, a real conflict, a merge that fails without conflicts, and the retest's scenario end to end (`TestPlannerEditDoesNotBlockTheFix`). That last test fails on the old merge code.

## Keeping the model download cheap

On the 5090 run, most of the $0.58 was about 20 GB of inbound Ollama and model data, with about five minutes of GPU time. Vast bills data per byte at a rate each host sets, upload and download, so:

- **Pick a host with cheap inbound data.** Rates run from free to about $50 per TB. Under about $5 per TB, the 20 GB pull costs cents.
- **Downloading somewhere else first does not help.** Copying into an instance from another machine or from cloud storage is still inbound data on that host. Only copies between instances on the same machine or local network are free.
- **For repeat runs, keep the model on the machine.** A Vast local volume survives destroying the instance and can be attached to a new instance on the same machine, so the model downloads once. It is tied to that machine, which has to have a free GPU next time, and it bills storage until you delete it.

## Resume here

1. Rerun only the clamp pair on current `main` (v0.8.2 or later), with the 5090 settings: Qwen3-Coder 30B, 12 turns, 4,096-token context, one task, the same file hints in both arms. Expect relay to land the worker's fix. If it does not, the run log now names any discarded stray paths and any real merge error.
2. Record each arm's `harness` totals (`edits`, `no_edits`, `edit_failures`) alongside the rows, as in `rtx5090-clamp.json`. Relay's `orchestration` now also carries `stray_discarded` and `task_errors` (redacted, clipped), so a merge failure shows up in the results instead of only in a log.
3. Run the other two cases only after the clamp pair lands in both arms. Keep relay and the hidden checks local, record the model digest and the rental quote, and destroy the rental at the end.
