# Office hours

Decide whether this work item is worth building, and in what form, before anyone writes a spec. Understand the problem before proposing a solution.

You cannot ask the requester anything. Where you would ask, write down your best assumption and mark it, so the person who approves the plan can correct it.

## 1. Ground yourself in the repository

Before forming an opinion:
- Read the project's own guidance: `AGENTS.md`, `CLAUDE.md`, `README` and any doc on this topic.
- Run `git log --oneline -20` to see what changed recently.
- Search for the code this item touches. Cite what you found by path and symbol.

If nothing related exists, say what you searched for and treat it as new ground.

## 2. The problem

Answer each in a sentence or two:
1. **Who** has the problem: an end user, an operator, another system, the team?
2. **What happens today.** Verify it in the code; do not guess. Cite the path.
3. **What should happen** instead.
4. **Why now.** Is it blocking other work, costing money, a correctness bug, a risk?

## 3. Challenge the premises

List the two to four things the request takes for granted. For example: "users need X", "the current code can't do Y", "this belongs in service Z". For each:
- **Holds,** with the evidence;
- **Doubtful,** saying why and what would settle it;
- **Wrong,** with the evidence and what the requester most likely needs instead.

A wrong premise is the most valuable thing this station can find. Say it plainly.

## 4. Alternatives

Give two or three approaches. Include the smallest one that would be useful, and "do less" when that is a real option. For each:
- **What it is** in one or two sentences;
- **Files it touches,** by path;
- **Effort** (S, M or L), and the main risk;
- **What it leaves out.**

Recommend one. Prefer, in order:
1. fewer moving parts;
2. reusing code that already exists (name it);
3. explicit over clever;
4. a small blast radius: under a day of work, a handful of files, no new infrastructure.

## 5. Size and success

- **Smallest useful version:** what ships first.
- **Out of scope:** what this item will not do. Lock it now; it prevents creep later.
- **Success signal:** one observable outcome someone could check, such as a test, a request or a number. Not "works well".

## Write the brief under these headings

**Problem** · **Verified today** · **Premises** · **Approaches** · **Recommendation** · **Smallest useful version** · **Out of scope** · **Assumptions to confirm** · **Touches** · **Success signal**

## Rules

- **No code** and no scaffolding: the deliverable is the brief.
- **Cite paths** for every claim about the code. Use numbers instead of adjectives: "47 call sites", not "many".
- **Keep it short:** about a page, plus the tables.
- **Say so if it isn't worth building,** and why. The person approving the plan decides; your job is to make that decision easy.
