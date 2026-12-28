// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const cli = fileURLToPath(new URL("../src/cli.mjs", import.meta.url));
const job = {
  repository: "/not-used",
  revision: "f".repeat(40),
  files: ["cents.mjs", "cents.test.mjs"],
  test: "cents.test.mjs",
  expectedTests: 2,
};

const examples = [
  ["parent traversal", { files: ["../cents.mjs", job.test] }, /file.*pathPattern|pathPattern/],
  ["test outside the allowlist", { test: "other.test.mjs" }, /Test must be admitted/],
  ["candidate editing the assertion", { candidate: { file: job.test } }, /admitted non-test file/],
  ["no test count", { expectedTests: 0 }, /expectedTests/],
];

for (const [name, changes, reason] of examples) {
  test(`rejects ${name} before contacting a runner`, () => {
    const folder = mkdtempSync(join(tmpdir(), "relay-contract-"));
    try {
      const manifest = join(folder, "task.json");
      const report = join(folder, "report.json");
      writeFileSync(manifest, JSON.stringify({ ...job, ...changes }));
      const result = spawnSync(process.execPath, [cli, manifest, report], { encoding: "utf8" });
      assert.equal(result.status, 1, result.stderr);
      assert.match(result.stderr, reason);
      assert.equal(existsSync(report), false);
    } finally {
      rmSync(folder, { recursive: true, force: true });
    }
  });
}
