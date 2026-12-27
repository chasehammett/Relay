# Offline verification prototype

This standalone Milestone A prototype exercises an offline verification boundary on Apple Silicon. The repository's [native app](../../docs/FACTORY.md#desktop-app) remains the entry point for running a software factory. The prototype's small Electron window supports its local fixtures and is independent of the native app.

## Verify the contracts

Use Node 24.4 or newer. From this directory:

```sh
npm run verify
node src/cli.mjs review-host examples/host-evidence-demo.json
```

The unit tests use temporary state and synthetic fixtures. They do not start Docker, contact a provider, or run a model. The dated review snapshot intentionally becomes stale.

## Run the local worker

The CLI uses only the dedicated `relay-milestone-a` Colima profile, with host mounts disabled. It boots or reuses the owned VM, then uses a fresh offline container for each execution. Runs require a pinned arm64 Node 24.4.1 image already available locally. The image ID is recorded in `src/runner.mjs`.

If the owned VM does not have that image yet, name a local Docker context that already contains the exact image and run `RELAY_IMAGE_SOURCE_CONTEXT=<context> node src/cli.mjs worker start` from this directory. The copier reads the pinned image from that context and checks its ID again in the dedicated worker. The CLI does not pull an image. Stop only the owned worker with `node src/cli.mjs worker stop`.

Prepare a manifest with an absolute Git checkout root in `repository`, the full committed `revision`, the admitted relative `files`, the `.test.mjs` path in `test`, and the exact `expectedTests` count. Only committed test bytes and admitted inputs reach the worker. `node src/cli.mjs plan TASK.json` previews access. Run a default offline task with `node src/cli.mjs run STATE TASK.json`, where `STATE` is an owner-only directory. The CLI returns an ID for `status` and `resume`. See [task context](docs/task-context.md) for the app's ICM-style handoff.

A regression-proof manifest also carries `candidate.file`, `candidate.before`, `candidate.after`, and `candidate.expectedFailure`. The test must fail on the base for that reason, pass with the proposed replacement, and return matching candidate bytes. The checkout stays unchanged. The `cents` and `weak` examples illustrate tests for the two paths.

## Handoff to the native app

The native Relay factory already has its own agent loop, routing, worktrees, recovery and ICM vault. This prototype contributes separate, testable mechanisms for an offline worker, scoped tool and download approvals, regression proof, managed worktree retirement and restoration, and exact-revision GitHub and GitLab snapshot review. Its access grants, receipts and task ledger remain local and are not yet wired into the native Line. Local snapshot evidence cannot replace authenticated provider checks.

For local prototype UI development, run `npm ci` and `npm start`. Use `npm run package:mac` to produce an ad-hoc signed Apple Silicon prototype build. Start the owned worker with the CLI above if this is a fresh environment.
