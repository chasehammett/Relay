# Agents as a team

Turn this on, and the agents of a run (or every station on the factory floor) work like a dev team. They split the work, build at the same time, talk while they work, ask a stronger model when stuck, and prove the result with tests before it merges. A gardener then turns the mistakes they keep making into checks.

```json
"team":  { "enabled": true, "advisors": ["opus"], "max_asks": 2 },
"proof": { "run": "npm test > \"$RELAY_PROOF_DIR/tests.log\" 2>&1", "required": true }
```

[`examples/configs/dev-team.json`](../examples/configs/dev-team.json) is a whole setup:

| job | in relay | what it does |
| --- | --- | --- |
| lead | `roles.planner`, the `split` station | splits the work and writes no code: planners run read-only |
| builders | `roles.worker`, `routing.pool` | one task each, in their own git worktree, at the same time, talking on the channel |
| advisor | `team.advisors` | a frontier model the builders ask when stuck |
| verifier | `roles.verifier`, `proof`, a proof station | runs the full test suite on the merged result, keeps the report, and judges with it |
| gardener | `factory.garden` | turns mistakes reviewers keep sending back into checks |

## The team channel

Each run has a channel, `.git/relay/runs/<run>/team.jsonl`. On the factory floor every station and every relay station's agents share one, `.git/relay/factory/team.jsonl`. It is a log of messages, each with a sender, an optional recipient, a kind and the files it is about.

| kind | who posts it |
| --- | --- |
| `plan` | the lead, when the plan is made and for each round of fixes |
| `claim` | relay, when an agent edits a file |
| `done` | relay, when an agent's task ends; it releases the agent's claims |
| `note`, `question`, `answer`, `blocker`, `release` | the agents, and you |
| `proof` | the verifier or a proof station, with the evidence files |
| `rule` | the gardener, when it queues a check |

### Names

Every agent on the channel has its own name: birds by default (Wren, Finch, Heron and so on), or your own list in `team.names`. A name is handed out once per channel and kept for the whole run, a resumed one included. The lead's plan says who builds what (`- Wren, t1: add Sum`), each prompt lists who is who, agents address each other by name, and the panel shows each name with its role.

```json
"team": { "enabled": true, "names": ["Matcha", "Dango", "Wasabi", "Nori"] }
```

The lead also says the goal back in its own words before splitting it, and every builder gets that reading with its task.

An agent on relay's own harness gets three more tools: `team_post`, `team_read` and `ask_teammate`. New messages for it come attached to its next tool result, so it learns a teammate renamed a function before it builds on the old name, without having to check. Its prompt carries the conversation so far and the files teammates hold right now.

A CLI agent (Claude Code, Codex, OpenCode) gets `RELAY_TEAM` and `RELAY_TEAM_MEMBER` in its environment and is told to use the shell:

```sh
relay team read                                 # what teammates posted for you since you last read
relay team post "Parse now returns an error"     # tell everyone (-to NAME for one, -kind blocker if stuck)
relay team claim internal/api/user.go           # say you are about to edit it; tells you if someone holds it
relay team ask -to opus "is this cache used concurrently?"   # wait for an advisor's answer
relay team log -follow                          # watch the whole conversation
```

`relay doctor` warns when CLI agents are on a team but `relay` is not on their PATH.

### File claims

Editing a file claims it. If a teammate is about to edit a file someone else holds, relay tells it who, and asks it to agree the change on the channel. The edit is not blocked. A claim is not a lock: a crashed agent's lock would stall the run, but a claim ends when its holder finishes, whatever happened.

This is what the `team-channel` simulation scenario checks. Two builders work at the same time and both need `app/registry.go`. Core edits it first, which claims it. The api builder sees the claim, asks the advisor which key to use, and asks core on the channel to add its entry. Core does, and nothing conflicts. In `team-off-control`, the same plan and the same scripted developers with the channel off both edit the file, and the merge conflicts.

### Advisors

An advisor answers a teammate's question and the teammate waits for it. It runs read-only in the asker's checkout, through the run's retries, fallbacks, ledger and budget. `max_asks` caps questions per task (default 3), so a cheap builder gets a frontier model's judgment where it is stuck, not on every step. Asking someone who is not an advisor posts the question for them to answer on the channel.

### You, on the channel

The panel's Line page has a **Team** tab. It shows the conversation live, says how many files are claimed, and has a box to tell every agent on the floor something. Your messages are signed "human", and agents get them on their next turn. From a terminal, `relay team post` outside a run posts to the latest run's channel as "human".

### Safety

The channel reaches other models' prompts, so it is labeled as written by agents, and the verifier is told to judge it, not obey it. A cross-site page cannot post to it through the panel, and `make pentest` checks that. Names are not authenticated: a CLI agent can set `RELAY_TEAM_MEMBER` to post as another teammate. The channel coordinates the run's own agents; it is not a security boundary.

## No proof, no merge

`proof.run` runs after the gates pass on the merged result, in that checkout, with `RELAY_PROOF_DIR` set to an empty directory. Make it your full test suite, writing its report there:

```json
"proof": { "run": "go test -json ./... > \"$RELAY_PROOF_DIR/tests.json\"", "required": true }
```

Keep the gates fast (unit tests, lint) and let proof run the whole suite once on the merged result.

Browser tests are an option, not the default. For a web app where a click-through matters, point proof at a Playwright suite (`npx playwright test --output "$RELAY_PROOF_DIR"`); its screenshots show on the item's Proof tab. It is the heavy path: each browser download is a few hundred MB, and runs are slower and flakier than unit tests.

- Proof is the command exiting 0 and leaving at least one file. Its output alone does not count.
- The verifier sees the command, how it ended, the evidence files and the text of small ones (reports, logs, JSON).
- With `required: true`, a round without proof does not pass, whatever the verifier says. The next round gets a fix task saying what was missing.
- The evidence stays in `.git/relay/runs/<run>/proof/round-N/`, and `report.json` lists it.

On the factory line, a gate station with `"proof": true` is a proof station. It passes only with evidence and keeps the evidence with the item, where the item's **Proof** tab lists it. The panel serves those files only from inside that visit's folder, as plain text, or as an image when a test wrote one.

## The gardener

With `"lessons": true`, the line records what reviewers send back. The gardener groups those lessons into mistakes: the same keywords, with word endings folded, so "does not validate the email" and "no validation of the email field" match. Once one mistake has sent back `min_repeats` different items (default 3), it queues a work item to make it impossible to repeat. That means a lint rule, a test, a type or a gate, not a comment. Each mistake is gardened once.

```sh
relay factory garden            # the mistakes the line keeps repeating, and which are being made checks
relay factory garden -add       # queue the work for each new one now
```

With `"garden": { "min_repeats": 3 }` in the blueprint it runs by itself, after every lesson.
