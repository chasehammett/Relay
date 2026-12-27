// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { reviewHostEvidence } from "./hosts/evidence.mjs";
import { manageWorker } from "./local-worker.mjs";
import { proveLineRegression } from "./proof.mjs";
import { command } from "./process.mjs";
import { startRun } from "./runs.mjs";
import { openState } from "./state.mjs";
import { verifyTask } from "./task.mjs";

function review(input) {
  const { scope, snapshot } = input.body;
  const evidence = reviewHostEvidence({ scope: { ...scope, sourceSha: input.revision }, snapshot });
  const change = new URL(evidence.change.url);
  const linked = new URL(input.change);
  assert.equal(change.origin + change.pathname.replace(/\/$/, ""),
    linked.origin + linked.pathname.replace(/\/$/, ""), "Snapshot belongs to a different change");
  return evidence;
}

function run(input) {
  const { test, files, expectedTests, revision } = input.body;
  assert.ok(Object.keys(input.body).every((key) => ["test", "files", "expectedTests", "revision"].includes(key)),
    "Line verification only accepts offline test inputs");
  assert.equal(revision, input.revision, "Item revision changed. Refresh before running.");
  assert.ok(Array.isArray(files) && files.length <= 11, "Supply at most eleven admitted dependency paths");
  const task = { repository: input.repository, revision, sourceRef: input.ref, test,
    files: [...new Set([test, ...files])], expectedTests };
  verifyTask(task);
  const tip = command("git", ["rev-parse", "--verify", input.ref], { cwd: input.repository }).trim();
  assert.equal(tip, revision, "Item revision changed. Refresh before running.");
  manageWorker("start");
  const state = openState(join(homedir(), ".relay-milestone-a", "line"));
  try {
    const job = startRun(state, randomUUID(), task);
    return {
      id: job.id, revision, status: job.status, error: job.error,
      output: job.report?.baseline.stdout ?? job.attempts.at(-1)?.checks.at(-1)?.stdout,
      cleanup: job.report?.cleanup,
    };
  } finally {
    state.db.close();
  }
}

try {
  const input = JSON.parse(readFileSync(0, "utf8"));
  const result = input.kind === "proof" ? proveLineRegression(input) :
    input.kind === "host" ? review(input) : run(input);
  process.stdout.write(JSON.stringify(result));
} catch (error) {
  process.stdout.write(JSON.stringify({ error: error.message }));
  process.exitCode = 1;
}
