# Spec

Turn the brief into a spec that a builder can implement, and a reviewer can check, without asking anything. Read the code first: every statement about how things work today cites a path and symbol.

Carry forward the brief's recommendation and its out-of-scope list. If the brief left assumptions open, keep them visible under **Open questions** rather than settling them silently.

## Write these sections

### Context
Two or three sentences: what exists today, why it falls short, who is affected and why they care.

### Current state
The behaviour you verified, with paths and symbols. Note anything that surprised you.

### The change
What will be true when this is done, written as behaviour, not as code.

### Out of scope, and do not touch
What this will not do, and code that is correct and must not change. This stops the builder "fixing" working things into regressions.

### Design
The actual shapes: types or interfaces, request and response bodies, SQL for schema changes, config keys. Make them close enough that the builder makes no design decisions. Reuse existing helpers and patterns, and name them with their paths. Write "No new shapes" if none are needed.

### Files

| File | Change |
|---|---|
| `path/to/file` | what changes and why |

Include the test files.

### Acceptance criteria
Numbered, pass or fail, each checkable by running something: a test, a command, a request.
- Good: "`POST /api/orders` with a past `due_date` returns 422 with `code: due_in_past`."
- Good: "The vendors list shows the empty-state message when the account has no vendors."
- Bad: "The feature works correctly." Bad: "Edge cases are handled."

### Holdout scenarios
Two or three cases a correct build must handle, which a builder who special-cased the acceptance criteria would miss. Review and QA use these.

### Tests

| Layer | What | Where |
|---|---|---|
| Unit | function or component behaviour | the repository's existing test file or folder |
| Integration | a flow across modules or the API | … |
| End to end | a user path, only if the project has such tests | … |

Match the repository's existing test style and tools. Name the files you found.

### Slices
For multi-part work: an ordered list where each slice leaves the build and tests green and can be checked on its own. Say why this order.

### Risks and rollback
What could break, how anyone would notice, and how to undo it. "Revert the commit" counts, if it is true. Data and migrations need a real answer.

### Open questions
Anything still unresolved, each with the assumption the builder should use.

## Rules

- **Shapes, not implementation code.**
- **Follow the project's conventions,** found in `AGENTS.md`, the lint config and nearby code.
- **Numbers over adjectives.** "~500 ms to under 100 ms" beats "faster".
- **Keep it to about two pages.** If it won't fit, the item is too big: say so and propose how to split it.
