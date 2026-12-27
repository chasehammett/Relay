// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { realpathSync } from "node:fs";
import { manageWorker } from "./local-worker.mjs";
import { command } from "./process.mjs";
import { image, runOffline } from "./runner.mjs";
import { committedFiles, verifyTask, withCanary } from "./task.mjs";

const sha = (value) => createHash("sha256").update(value).digest("hex");

function totals(result, expected) {
  const read = (metric) => Number(result.stdout.match(new RegExp(`^# ${metric} (\\d+)$`, "m"))?.[1]);
  return read("tests") === expected && read("skipped") === 0 &&
    read("cancelled") === 0 && read("todo") === 0 ? read("fail") : NaN;
}

function failedFor(stdout, marker) {
  const assertion = new RegExp(`^([ \\t]+)error: (?:'${marker}'|\\|[-+]?\\r?\\n\\1[ \\t]+${marker})[ \\t]*$`, "m");
  return [...stdout.matchAll(/^[ \t]+---\r?\n([\s\S]*?)^[ \t]+\.\.\.[ \t]*$/gm)]
    .some(([, details]) => assertion.test(details) && /^[ \t]+code: 'ERR_ASSERTION'[ \t]*$/m.test(details));
}

export function proveLineRegression({ repository, base, revision, ref, proof }) {
  const { test, expected_tests: expectedTests, expected_failure: marker } = proof;
  const paths = [test, ...(proof.files ?? [])];
  verifyTask({ test, files: paths, expectedTests, revision, sourceRef: ref });
  assert.match(base, /^[0-9a-f]{40}$/);
  assert.match(marker, /^[A-Z][A-Z0-9_]{7,79}$/);
  const git = (args) => command("git", ["-c", "core.fsmonitor=false", ...args], { cwd: realpathSync(repository) });
  assert.equal(git(["rev-parse", "--verify", ref]).trim(), revision, "Item revision changed");
  git(["merge-base", "--is-ancestor", base, revision]);
  const old = committedFiles(git, base, paths);
  const next = committedFiles(git, revision, paths);
  if (old[test] !== next[test]) return { passed: false, summary: "The trusted base test changed on the fix." };
  const runtime = manageWorker("start");
  return withCanary((canary) => {
    const run = (files) => runOffline({ files, test, outputs: [], canary }, undefined, runtime.engine);
    const baseline = run(old);
    if (baseline.status !== 1 || totals(baseline, expectedTests) !== 1 || !failedFor(baseline.stdout, marker)) {
      return { passed: false, summary: "Base did not fail one assertion with the configured marker.", baseline: baseline.stdout };
    }
    const candidate = run(next);
    const passed = candidate.status === 0 && totals(candidate, expectedTests) === 0;
    assert.equal(git(["rev-parse", "--verify", ref]).trim(), revision, "Item revision changed during proof");
    return {
      passed, summary: passed ? `Base failed with ${marker}; all ${expectedTests} checks passed on the fix.` : "Fix did not pass the same test suite.",
      base, revision, test, testHash: sha(old[test]), image, baseline: baseline.stdout, candidate: candidate.stdout,
      baseHashes: Object.fromEntries(Object.entries(old).map(([file, bytes]) => [file, sha(bytes)])),
      fixHashes: Object.fromEntries(Object.entries(next).map(([file, bytes]) => [file, sha(bytes)])),
    };
  });
}
