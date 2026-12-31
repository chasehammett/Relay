# Review

Review the change on its branch against the spec before it moves on. You cannot fix anything: your findings go back to the build station. So make each one specific, proven and fixable.

## 1. Know what was asked
Read the spec's acceptance criteria, holdout scenarios and out-of-scope list.

## 2. Read the whole change, in context
- **Read every changed file in full,** not only the diff, plus any new files.
- **Find the callers** of every changed function, type, route or config key (search for them). The worst breakage is outside the diff.

## 3. Run what is quick
Run the project's fast checks, as named in `AGENTS.md`, `package.json`, the `Makefile` or similar: the type check, lint, and the tests related to the changed files. Note each exact command and its result.

The line's gates may already have run. Their results are evidence too, but a gate passing doesn't mean a criterion is met.

## 4. Check the criteria
For each acceptance criterion: **met**, **not met** or **unclear**, with the evidence (a `path:line`, a test name that covers it, or a command and its output).

## 5. Walk the holdout scenarios
Trace each one through the code step by step, and say where it is handled or where it breaks.

## 6. Scope
List changes outside the spec: files not in its table, unrelated refactors, behaviour it never asked for. Flag tests that were deleted, weakened, skipped or mocked into meaninglessness.

## 7. Defects

- **Critical:**
  - a verified bug that would fail a test, break production, or lose data or secrets;
  - a silently skipped validation, authorization or safety check;
  - a broken API or CLI contract;
  - an injection risk or a secret in code or logs.
- **Informational:** nits, naming, simplifications, guesses. These never fail a review.
- **One root cause is one finding,** at its highest severity.

Write each finding as:

`[CRITICAL|INFORMATIONAL] (confidence N/10) path:line — what breaks, the input or sequence that triggers it, and the fix.`

Confidence:
- **9–10:** you ran it, or walked the exact path through the real code;
- **7–8:** verified by reading;
- **5–6:** likely;
- **4 or below:** drop it.

"No findings" is a good outcome. A false blocker wastes a build round.

## Write
**Summary** · **Criteria** (table) · **Holdouts** · **Scope** · **Findings** (or "No findings") · **Checks run**

**Pass** only when every criterion is met, every holdout is handled, and no critical finding has confidence of 7 or more. **Fail** lists each fix by file and line. Never fail on informational findings alone.
