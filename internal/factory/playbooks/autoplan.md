# Plan review

Review the spec before any code is written: first as the product owner, then as a designer when the change has a UI or developer-facing surface, and always last as the engineer who has to build it. Check the spec's claims against the repository yourself; don't take them on trust.

## Decision principles

When findings conflict, prefer:
1. **Completeness:** real cases and their tests, not speculative precision.
2. **A small blast radius:** under a day of work, a handful of files, no new infrastructure.
3. **Fewer moving parts:** take something away before adding something.
4. **Reuse** of code that already exists.
5. **Explicit over clever.**
6. **Action:** a good plan now beats a perfect plan later.

## Pass 1: product

- Is this the right thing to build, at the right size? Do the brief's premises still hold?
- Would a smaller version deliver most of the value?
- Has scope crept beyond the brief's out-of-scope line?

## Pass 2: design (only when there is a UI or developer-facing surface)

- **States:** the spec covers empty, loading, error and success, for each new screen or command.
- **Consistency:** it uses the existing components, wording and patterns. Cite them by path.
- **Accessibility and clarity** for whoever meets it: labels, keyboard use, error messages that say what to do.

## Pass 3: engineering (always last)

- **Current state:** verify each claim about today's code. Name any that are wrong, with the path.
- **Shapes:** the data and API shapes are complete, consistent and backward compatible, or the break is intended and handled.
- **Failure modes:** bad input, concurrency and double submits, partial failure, retries, migrations on existing data.
- **Security:** authorization on every new path, input validation, no secrets in code or logs.
- **Acceptance criteria:** each one is checkable by running something, and together they cover the holdout scenarios.
- **Tests:** every criterion has a test at the right layer, in the project's own style.
- **Slices:** each one leaves the build green, in a sensible order.

## Classify every finding

- **Mechanical:** one clearly right answer. State the exact change to the spec.
- **Taste:** a close call. Pick one, say why in a line, and move on. Never fail for taste.
- **Blocker:** the spec cannot be built correctly as written: a wrong premise, a missing shape, an uncheckable criterion, an unhandled failure that would reach users.

## Write

- **Summary:** two lines.
- **Findings,** by pass: each with its class and the exact change to make to the spec.
- **Slices:** the order you recommend, if it differs from the spec's.
- **Reasoning:** one paragraph on why it passes or fails.

**Pass** when there are no blockers and every acceptance criterion is checkable. **Fail** lists each required change, specific enough that the spec station can apply it without guessing.
