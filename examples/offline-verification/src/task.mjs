// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { approvalRequired, verifyAccess } from "./permissions/policy.mjs";
import { command } from "./process.mjs";
import { context, image, runOffline, verifyRuntime } from "./runner.mjs";

const pathPattern = /^(?:[A-Za-z0-9_-]+\/)*[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*\.(?:mjs|json)$/;
const lineRef = /^refs\/heads\/relay\/(?:[A-Za-z0-9][A-Za-z0-9._-]*\/)*[A-Za-z0-9][A-Za-z0-9._-]*$/;
const digest = (text) => createHash("sha256").update(text).digest("hex");

export function verifyTask(task) {
  assert.match(task.revision, /^[0-9a-f]{40}$/);
  if (task.sourceRef !== undefined) {
    assert.match(task.sourceRef, lineRef, "Expected a Relay item branch");
    assert.ok(!task.sourceRef.includes("..") && task.sourceRef.length <= 200);
  }
  assert.ok(Array.isArray(task.files) && task.files.length <= 12 &&
    task.files.every((file) => typeof file === "string" && pathPattern.test(file)),
    "files must be at most 12 relative paths matching pathPattern");
  assert.equal(new Set(task.files).size, task.files.length);
  assert.ok(task.files.includes(task.test) && task.test.endsWith(".test.mjs"), "Test must be admitted");
  assert.ok(task.expectedTests > 0 && Number.isSafeInteger(task.expectedTests));
  if (task.candidate) {
    assert.ok(task.files.includes(task.candidate.file) && task.candidate.file !== task.test,
      "Candidate must be an admitted non-test file");
    assert.equal(typeof task.candidate.before, "string");
    assert.equal(typeof task.candidate.after, "string");
    assert.ok(task.candidate.before && task.candidate.before !== task.candidate.after);
    assert.equal(typeof task.candidate.expectedFailure, "string");
    assert.ok(task.candidate.expectedFailure.trim());
  }
  return verifyAccess(task.access);
}

export function committedFiles(git, revision, paths) {
  return Object.fromEntries(paths.map((file) => {
    const entry = git(["ls-tree", revision, "--", file]);
    assert.match(entry, /^100(?:644|755) blob /, `Expected tracked regular file: ${file}`);
    const source = git(["show", `${revision}:${file}`]);
    assert.ok(Buffer.byteLength(source) <= 64 * 1024 && !source.includes("\u0000") &&
      !source.includes("\uFFFD"), `Only bounded UTF-8 files are supported: ${file}`);
    return [file, source];
  }));
}

function runTask(task, canary, steps, access) {
  const repo = realpathSync(task.repository);
  const git = (args) => command("git", ["-c", "core.fsmonitor=false", ...args], { cwd: repo });
  assert.equal(git(["rev-parse", "--show-toplevel"]).trim(), repo);
  const ref = task.sourceRef ?? "HEAD";
  const worktreeBefore = task.sourceRef ? null : git(["status", "--porcelain=v1"]);
  assert.equal(git(["rev-parse", "--verify", ref]).trim(), task.revision, "Source revision moved");
  const files = committedFiles(git, task.revision, task.files);
  const engine = steps.runtime(verifyRuntime);
  const resources = access.sites ? steps.resources(access.sites) : { files: {}, receipts: [] };
  const workspace = { ...files, ...resources.files };
  const baseline = steps.execute(engine, { files: workspace, test: task.test, outputs: [], canary, access });
  let candidate = null;
  let review = null;
  const expectedTests = new RegExp(`^# tests ${task.expectedTests}$`, "m");
  assert.match(baseline.stdout, expectedTests);
  if (task.candidate) {
    const { file, before, after, expectedFailure } = task.candidate;
    assert.equal(baseline.status, 1, "Regression test must fail on the base");
    assert.match(baseline.stdout, /^# fail 1$/m);
    assert.ok(baseline.stdout.includes(expectedFailure), "Base failed for an unexpected reason");
    assert.equal(files[file].split(before).length, 2, "Proposed replacement must match exactly once");
    const expected = files[file].replace(before, () => after);
    candidate = steps.execute(engine, { files: { ...workspace, [file]: expected }, test: task.test,
      outputs: [file], canary, access });
    assert.deepEqual(candidate.candidates, { [file]: expected }, "Returned bytes differ from the reviewed proposal");
    assert.match(candidate.stdout, expectedTests);
    review = { file, before, after, beforeSha256: digest(files[file]), afterSha256: digest(expected),
      disposition: "Review only. No patch applied to the checkout." };
  }
  const finalResult = candidate ?? baseline;
  assert.equal(finalResult.status, 0, "Final test failed");
  assert.match(finalResult.stdout, /^# fail 0$/m);
  assert.match(finalResult.stdout, /^# skipped 0$/m);
  assert.equal(git(["rev-parse", "--verify", ref]).trim(), task.revision, "Source revision moved during the run");
  if (!task.sourceRef) assert.equal(git(["status", "--porcelain=v1"]), worktreeBefore, "Checkout status changed");
  return { version: 1, mode: review ? "regression-proof" : "offline-check",
    repository: repo, access, resources: resources.receipts, revision: task.revision, sourceHashes: Object.fromEntries(
      Object.entries(files).map(([file, body]) => [file, digest(body)])),
    runtime: { context, engine, image, command: ["node", "--test", "--test-reporter=tap", task.test] },
    baseline, candidate: candidate && { ...candidate, candidates: undefined }, review,
    cleanup: task.sourceRef ? "Owned containers removed. The worker received committed files only." :
      "Owned containers removed and absence verified. Checkout status unchanged." };
}

export function executeTask(task, steps = {
  runtime: (verify) => verify(),
  execute: (engine, input) => runOffline(input, undefined, engine),
}) {
  const access = verifyTask(task);
  if (approvalRequired(access)) {
    assert.ok(steps.authorize, "Use a stateful run with an approved task-access grant");
    steps.authorize();
  }
  return withCanary((canary) => runTask(task, canary, steps, access));
}

export function withCanary(action) {
  const scratch = mkdtempSync(join(realpathSync(tmpdir()), "relay-canary-"));
  try {
    const canary = join(scratch, "host-only");
    writeFileSync(canary, "relay-host-only\n", { flag: "wx", mode: 0o600 });
    return action(canary);
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}
