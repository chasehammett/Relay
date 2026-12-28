// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { realpathSync } from "node:fs";
import { command } from "./process.mjs";
import { verifyTask } from "./task.mjs";

export function prepareOfflineTask(repository, input, worktreeId) {
  assert.equal(typeof input?.objective, "string");
  const objective = input.objective.trim();
  assert.ok(objective && objective.length <= 2000 && !objective.includes("\0"),
    "Describe the task in 1 to 2,000 characters.");
  assert.ok(typeof input.files === "string" && input.files.length <= 2400 &&
    typeof input.test === "string" && input.test.length <= 200, "Enter bounded repository-relative paths.");
  const root = realpathSync(repository);
  const git = (...args) => command("git", ["-c", "core.fsmonitor=false", ...args], { cwd: root }).trim();
  assert.equal(git("rev-parse", "--show-toplevel"), root, "Choose the root of a Git checkout.");
  const test = input.test.trim();
  const task = {
    repository: root,
    revision: git("rev-parse", "HEAD"),
    test,
    files: [...new Set([test, ...input.files.split("\n").map((line) => line.trim()).filter(Boolean)])],
    expectedTests: input.expectedTests,
    ...(worktreeId ? { worktreeId } : {}),
  };
  verifyTask(task);
  for (const file of task.files) {
    assert.match(git("ls-tree", task.revision, "--", file), /^100(?:644|755) blob /,
      `Commit this regular file before running: ${file}`);
  }
  return { objective, task };
}
