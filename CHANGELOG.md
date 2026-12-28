# Changelog

Versions follow [Semantic Versioning](https://semver.org). Before 1.0, a minor release (0.x.0) adds features and may change configuration, and a patch release (0.x.y) only fixes things. The tag drives every build: the command-line binaries, the desktop apps and their installers all print the tag's version.

## v0.6.0 (December 28, 2026)

Names, the lead's reading of the goal, and the controls an unattended line needs.

### Added
- **Every agent has a name.** Teammates join the channel with a unique name: birds by default, or your own in `team.names`. The roster says who works what, the plan says who builds each task, and the panel shows names with their roles.
- **The lead says the goal back in its own words**, with its assumptions, before splitting it. Every builder gets that reading with its task.
- **Trust before running a config.** A relay.json names commands relay runs as you. `relay run`, `relay serve`, `relay factory run`, `relay agent`, `relay eval` and the desktop app now run one only once it is trusted. They ask at the terminal or in a dialog, refuse when nobody is there to ask, and ask again when the file changes. `relay trust` trusts a config; `RELAY_TRUST=1` trusts everything in CI. Configs relay writes for you are trusted as written.
- **A sandbox.** `"sandbox": {"kind": "bwrap"}` runs gates, proof, check stations and `run_command` in bubblewrap on Linux.
  - The checkout, `/tmp` and build caches are writable; the rest of the machine is read-only.
  - SSH, cloud, registry and git credentials and coding agents' logins are hidden.
  - The network is off unless allowed.
  - A sandbox that cannot start fails the command instead of running it unconfined.
  - `relay doctor` checks that the sandbox starts.
- **A daily budget for the whole line.** `factory.budget_usd_per_day` holds the line once a day's spend reaches it, and caps each build at what is left. The panel says the budget is spent.
- The Agent Spec export includes the proof step and the team, proof and sandbox settings.

### Changed
- Proof is about tests: the examples and docs use the test suite's report as evidence. Browser screenshots are out.

## v0.5.0 (December 28, 2026)

Agents work together as a team. See [TEAM.md](docs/TEAM.md).

### Added
- **The team channel.** With `"team": {"enabled": true}`, the agents of a run share a channel while they work at the same time.
  - The lead posts the plan, and builders post notes, questions and blockers.
  - Editing a file claims it, and a teammate about to touch a claimed file is told who holds it.
  - New messages reach a builder with its next tool result.
  - The verifier reads the whole conversation.
  - On the factory line, every station and every build's agents share one floor channel.
- **Advisors.** `team.advisors` are models any teammate can ask and wait for, read-only and on the run's budget, capped by `team.max_asks`.
- **`relay team`.** `read`, `post`, `claim`, `ask` and `log -follow` let Claude Code, Codex and other CLI agents join from their shell, and let you watch or steer a run.
- **The panel's Team tab.** The Line page shows the conversation live, with how many files are claimed and a box to tell every agent something.
- **No proof, no merge.**
  - A `proof` command runs after the gates with `RELAY_PROOF_DIR` set, for screenshots, a recording or logs. The verifier gets the evidence, and with `required` a round does not pass without it.
  - A gate station with `"proof": true` keeps the evidence on the item, and the item's Proof tab shows the screenshots.
- **The gardener.** `factory.garden` groups the mistakes reviewers keep sending back and queues an item to turn each into a lint rule, a test or a gate. `relay factory garden` lists them.
- `examples/configs/dev-team.json` (lead, builders, advisor, proof station, gardener) and two simulation scenarios, `team-channel` and the control `team-off-control`.

### Fixed
- **A late teammate missed earlier claims.** A teammate that started just after another claimed a file was never told about the claim. Found by the new simulation scenario before release. Every teammate's prompt now lists the files others hold.
- Advisor calls run read-only, like planners and verifiers.

### Security
- `make pentest` now also attacks the team channel and the proof files: 244 attacks, 0 findings.
- Proof files are opened through `os.Root` and served only as images, video or plain text, with a sandboxing CSP.

## v0.4.0 (December 28, 2026)

Security, cost, and a full audit.

### Security
- **Fixed: a symlink into `.git` let the file tools write git hooks.** A committed link such as `gitlink -> .git` resolved inside the checkout, so a prompt-injected model on relay's harness could plant a hook that runs as you on the next git command. Paths that resolve into `.git` are now refused, through links too. See [FINDINGS.md](docs/FINDINGS.md#14-a-symlink-into-git-let-the-file-tools-write-git-hooks).
- **Fixed: factory review stations cut diffs from the top.** A worker could push its real change out of a reviewer's view with a large generated file. Diffs are now shortened per file, as the pipeline's verifier already did.
- `make pentest` makes 221 attacks on a running panel: tokens, cross-site writes, DNS rebinding, traversal, symlinks, ignored files and oversized bodies. CI runs it on every push.
- Added `SECURITY.md`.

### Cost
- Prompt caching for `anthropic` agents, priced at Anthropic's published rates for each model.
- Cached tokens reported by OpenAI, OpenRouter, vLLM, Groq and DeepSeek are now counted and priced at `price_cached_in_per_mtok`. The ledger records `cached_tokens`.
- Station prompts are sized to the agent's `context_tokens`. A 32K local model's prompt dropped from about 129,000 characters to 47,700.
- `read_only_args` gives CLI agents their own read-only mode for planner and verifier calls. `relay init` and the generated Claude Code and Codex harnesses set it.
- Added `docs/COST.md` and `examples/configs/cheap-inference.json`, which cover local models, DeepSeek, Groq, OpenRouter, Together, Fireworks, DeepInfra and Cerebras.

### Fixed
- `relay doctor` skipped agents used only by factory stations, never checked `anthropic` agents, and gave no budget warning for Anthropic-only configs. It also now warns about paid agents without prices and about a `pre_tool_hook` that cannot run.
- `relay version` prints `v0.4.0` from a release build, the same as from `go install`.
- `relay factory run -until-idle` now says when it is waiting for a timed approval, and when that approval will decide.

### Docs
- `scripts/check_docs.py` now checks every `relay` command and flag, and every config key in the docs' JSON examples, against the code.

## v0.3.0 (December 27, 2026)

- **Split stations**: an epic becomes ordered stories, each built and shipped on its own.
- **Schedules** add recurring items, and **timed approvals** decide when nobody answers.
- `relay agent -plan` and the Console's plan mode: read-only plans.
- `pre_tool_hook`: a command that can veto any tool call.
- Planners and verifiers get read-only tools.
- The graph shows splits and dependencies.
- Doctor checks hooks.
- A comparison with OpenHands, Gas Town, BMAD, GSD, OpenCode, Goose and Attractor.
- The spec brought up to date with the code.
- Merged the offline verification prototype. Go 1.26.12.

## v0.2.1 (December 26, 2026)

- The Relay brand and four space themes.
- A live graph with three zoom levels.
- 129 bundled skills.
- GitHub and GitLab intake and publishing.
- Test, coverage, lint and security workflows through CI to a merged change.
- Fixes from an independent review of the panel.
- The harness now reads broken tool calls and shows the lines an edit missed.

## v0.2.0 (December 26, 2026)

- The software factory and its control panel.
- One harness for every API model.
- The Anthropic adapter.
- Obsidian-style Files and Graph pages, and the vault.
- The multi-agent simulation.
- The five-language real-world pack.
- The desktop app for macOS, Windows and Linux.

## v0.1.0 (December 6, 2026)

The pipeline (planner, parallel workers in git worktrees, verifier) over CLI, Bedrock and OpenAI-compatible agents, plus:
- the evaluation harness with hidden tests;
- resilience and chaos scenarios;
- `resume`, `doctor`, `view`, `pr`, `mcp` and `tune`;
- the fixes from the first independent review.
