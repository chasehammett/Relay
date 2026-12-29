# internal/server: the control panel

One job: the panel's JSON API and its web UI.

## Inputs

- Working: the API file for the area (`items.go`, `team.go`, `explorer.go`, ...) and its page in `ui/`.
- Reference: [docs/FACTORY.md](../../docs/FACTORY.md#the-control-panel) and [SECURITY.md](../../SECURITY.md).

Do not load: the factory's internals beyond its exported API.

## Process

1. It binds to loopback by default and needs a token anywhere else; cross-site and DNS-rebinding requests are refused (the pentest attacks both).
2. Files are served only if git shows them, and never through `..` or a link out of the checkout.
3. UI: `core.js` plus one file per page; no build step.

## Outputs

- code, UI files and HTTP tests

## Check

`go test -race ./internal/server/` passes, and `make pentest` for anything touching auth, files or the team channel.
