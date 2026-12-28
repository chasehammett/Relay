// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import context from "../desktop/task-context.cjs";

test("reopens the same task and refreshes its handoff from the run ledger", async () => {
  const root = await mkdtemp(join(tmpdir(), "relay-context-test-"));
  const revision = "a".repeat(40);
  const testPath = "tests/fixture.test.mjs";
  let run;
  const io = {
    readJson: async (path) => JSON.parse(await readFile(path, "utf8")),
  };
  try {
    assert.equal(await context.taskContext(root, io).last(), null);
    const saved = await context.taskContext(root, io).save({
      objective: "Verify that the fixture passes",
      state: root,
      task: { repository: root, revision, files: [testPath], test: testPath, expectedTests: 1 },
    });
    assert.equal((await context.taskContext(root, {
      ...io, runCli: async () => { throw new Error("Relay: Run not found"); },
    }).last()).status, "draft");
    run = { status: "failed", attempts: [{}], error: "Worker unavailable" };
    const reopened = await context.taskContext(root, {
      ...io,
      runCli: async (args) => {
        assert.deepEqual(args, ["status", root, saved.entry.id]);
        return run;
      },
    }).last();
    assert.equal(reopened.status, "failed");
    assert.equal(reopened.entry.id, saved.entry.id);
    const card = await readFile(saved.path, "utf8");
    assert.ok(card.includes(revision) && card.includes(testPath));
    assert.match(card, /Worker unavailable/);
    assert.match(card, /Resume saved task/);
  } finally {
    await rm(root, { force: true, recursive: true });
  }
});
