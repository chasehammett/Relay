// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync, statSync, writeFileSync } from "node:fs";
import { reviewHostEvidence } from "./hosts/evidence.mjs";
import { openState } from "./state.mjs";
import { manageWorker } from "./local-worker.mjs";
import { accessPlan, approve, revoke } from "./permissions/grants.mjs";
import { executeTask, verifyTask } from "./task.mjs";
import { resumeRun, runState, startRun } from "./runs.mjs";
import { createWorktree, inventory, markReady, preview, restore, retire } from "./worktrees.mjs";

const manifest = (path) => JSON.parse(readFileSync(path, "utf8"));
function show(value) { process.stdout.write(JSON.stringify(value, null, 2) + "\n"); }
function publicRun(run) {
  const { resources, ...result } = run;
  return result;
}
function showRun(run) {
  show(publicRun(run));
  if (run.status !== "succeeded") process.exitCode = 1;
}

try {
  const args = process.argv.slice(2);
  const [action, directory, ...rest] = args;
  if (action === "worker") {
    assert.equal(args.length, 2, "Usage: node src/cli.mjs worker start|status|stop");
    show(manageWorker(directory));
  } else if (action === "review-host") {
    assert.equal(args.length, 2, "Usage: node src/cli.mjs review-host SNAPSHOT.json");
    const info = statSync(directory);
    assert.ok(info.isFile() && info.size <= 512 * 1024, "Expected a bounded local snapshot file");
    const snapshot = readFileSync(directory, "utf8");
    assert.ok(Buffer.byteLength(snapshot) <= 512 * 1024, "Snapshot changed or exceeded the size limit");
    show(reviewHostEvidence(JSON.parse(snapshot)));
  } else if (action === "plan") {
    assert.equal(args.length, 2, "Usage: node src/cli.mjs plan TASK.json");
    const task = manifest(directory);
    verifyTask(task);
    show(accessPlan(task));
  } else if (["run", "resume", "status", "worktree", "approve", "revoke"].includes(action)) {
    const count = { run: [1, 2, 3], resume: [1], status: [1], approve: [2], revoke: [1] };
    const counts = { create: 4, list: 2, ready: 2, preview: 2, retire: 3, restore: 2 };
    assert.ok(directory && (action === "worktree" ? counts[rest[0]] === rest.length :
      count[action].includes(rest.length)), "Invalid state command arguments");
    const state = openState(directory);
    try {
      if (action === "approve") {
        const task = manifest(rest[0]);
        verifyTask(task);
        show(approve(state, task, rest[1]));
      }
      if (action === "revoke") show(revoke(state, rest[0]));
      if (action === "run") showRun(startRun(state, rest[1] ?? randomUUID(), manifest(rest[0]), rest[2]));
      if (action === "resume") showRun(resumeRun(state, rest[0]));
      if (action === "status") show(publicRun(runState(state, rest[0])));
      if (action === "worktree") {
        const [operation, id, third, fourth] = rest;
        if (operation === "list") show(inventory(state, id));
        if (operation === "create") show(createWorktree(state, id, third, fourth));
        if (operation === "ready") show(markReady(state, id));
        if (operation === "preview") show(preview(state, id));
        if (operation === "retire") show(retire(state, id, third));
        if (operation === "restore") show(restore(state, id));
      }
    } finally {
      state.db.close();
    }
  } else {
    assert.equal(args.length, 2, "Usage: node src/cli.mjs TASK.json REPORT.json");
    const report = executeTask(manifest(action));
    writeFileSync(directory, JSON.stringify(report, null, 2) + "\n", { flag: "wx", mode: 0o600 });
    process.stdout.write(`${report.mode} passed at ${report.revision}\n`);
  }
} catch (error) {
  process.stderr.write(`Relay: ${error.message}\n`);
  process.exitCode = 1;
}
