# Security policy

## Reporting a problem

Please report a vulnerability privately through GitHub's **Report a vulnerability** button on the Security tab, not in a public issue. Include what you did, what happened, and the version (`relay version`). You will get an answer within a week.

## Supported versions

Fixes go into the latest release. Upgrade with `go install github.com/chasehammett/relay/cmd/relay@latest`, or download the newest release.

## What relay protects, and what it does not

relay runs coding agents on your machine. What it enforces:

- **The control panel.** Without a token it answers only on loopback, and refuses another site's writes and DNS-rebinding hosts. Anywhere else it requires a token, generated with 144 bits of randomness when you give none. The page forbids framing and inline script.
- **relay's own file tools.** They stay inside the checkout and out of `.git`, through symlinks too. Planners and verifiers get read-only tools, and a `pre_tool_hook` can veto any call.
- **Secrets.** `run_command`, gates and hooks see a scrubbed environment. Secret values are masked in every file relay writes. API keys come from environment variables, never from `relay.json`.
- **Files the panel serves.** It serves only regular files that git tracks, so an ignored `.env` never leaves the machine.
- **Configs you did not write.** A relay.json names commands relay runs as you. relay runs one only after you trusted it (`relay trust`, a prompt at the terminal, a dialog in the desktop app), and asks again whenever the file changes. Configs relay writes for you are trusted as written.
- **The sandbox.** With `"sandbox": {"kind": "bwrap"}` on Linux, gates, proof, check stations and `run_command` run in bubblewrap. The machine is read-only except the checkout, a private `/tmp` and the build caches. SSH, cloud, registry and git credentials and coding agents' logins are hidden. The network is off unless `"network": true`. If bubblewrap cannot start, the command fails; it never runs unconfined.

What it does not:

- CLI agents (Claude Code, Codex) run as you, outside the sandbox: they need their own logins and network. Use their own permission modes, and for a repository you do not trust, a container or a VM.
- Without a sandbox, `run_command`, gates and hooks get a scrubbed environment but can still read your files.
- Build caches are writable inside the sandbox, so code that runs there could plant something in them.
- A token-less panel on loopback trusts every process on the machine. Use `-token` on a shared machine.

`make pentest` attacks a running panel, and CI runs it on every push. The findings of the last review and security test, and their fixes, are in [docs/FINDINGS.md](docs/FINDINGS.md).
