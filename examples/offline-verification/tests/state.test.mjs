// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { randomUUID } from "node:crypto";
import test from "node:test";
import { openState, write } from "../src/state.mjs";
import { resumeRun } from "../src/runs.mjs";
import { preview } from "../src/worktrees.mjs";

test("refuses unknown worktrees and never adopts a repo", () => {
  const root = mkdtempSync(join(tmpdir(), "relay-state-test-"));
  const state = openState(root);
  try {
    assert.throws(() => preview(state, "native-main"), /Unknown worktree/);
  } finally {
    state.db.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test("reads completed evidence without redispatch and holds live attempts", () => {
  const root = mkdtempSync(join(tmpdir(), "relay-state-test-"));
  const id = randomUUID();
  const active = randomUUID();
  let state = openState(root);
  try {
    const completed = { id, status: "succeeded", task: { repository: "/no-recheck-on-readback" },
      attempts: [{ outcome: "succeeded" }], report: { source: "fixture" } };
    write(state, "run", id, completed);
    write(state, "run", active, { id: active, status: "running",
      task: { repository: root }, attempts: [{ pid: process.pid }] });
    state.db.close();
    state = openState(root);
    assert.deepEqual(resumeRun(state, id), completed);
    assert.throws(() => resumeRun(state, active), /live controller/);
  } finally {
    state.db.close();
    rmSync(root, { recursive: true, force: true });
  }
});
