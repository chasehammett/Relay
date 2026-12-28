// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import test from "node:test";
import { reviewHostEvidence } from "../src/hosts/evidence.mjs";
import { hostFixture, observedAt } from "./fixtures/host-snapshots.mjs";

const now = Date.parse(observedAt) + 1000;

for (const provider of ["github", "gitlab"]) {
  test(`${provider} preserves issue, reviewer, native failed check, and observed merge`, () => {
    const input = hostFixture(provider);
    const before = reviewHostEvidence(input, now);
    assert.equal(before.issue.number, 4);
    assert.equal(before.reviews[0].actor.id, "7");
    assert.equal(before.authority, "review only");
    assert.equal(before.providerEvidence.requiredChecks, "failed");
    assert.equal(before.providerEvidence.checks[0].native.status, provider === "github" ? "completed" : "failed");
    assert.equal(before.observedMerge, null);

    const merger = { id: 81, login: "fixture-merger", username: "fixture-merger" };
    Object.assign(input.snapshot.change, { merged: true, state: "merged",
      merge_user: merger, merged_by: merger, merged_at: observedAt, merge_commit_sha: "c".repeat(40) });
    const after = reviewHostEvidence(input, now);
    assert.equal(after.observedMerge.actor.id, "81");
    assert.equal(after.observedMerge.revision, "c".repeat(40));
    assert.equal(after.providerEvidence.requiredChecks, "failed");
  });

  test(`${provider} holds missing, stale, and wrong-revision checks despite a local pass`, () => {
    const input = hostFixture(provider);
    const check = provider === "github" ? input.snapshot.checks[0] : input.snapshot.jobs[0];
    if (provider === "github") check.conclusion = "success";
    else check.status = "success";
    assert.equal(reviewHostEvidence(input, now).providerEvidence.requiredChecks, "passed");
    const stale = reviewHostEvidence(input, now + 301000).providerEvidence;
    assert.equal(stale.requiredChecks, "unknown");
    assert.equal(stale.freshness, "stale");
    assert.equal(stale.checks[0].reason, "snapshot is stale");
    const wrongTarget = structuredClone(input);
    wrongTarget.snapshot.target.sha = "d".repeat(40);
    assert.equal(reviewHostEvidence(wrongTarget, now).providerEvidence.requiredChecks, "unknown");
    if (provider === "github") check.head_sha = "f".repeat(40);
    else check.pipeline.id = 55;
    input.snapshot.localRun = { result: "passed" };
    const absent = reviewHostEvidence(input, now).providerEvidence;
    assert.equal(absent.requiredChecks, "incomplete");
    assert.equal(absent.checks[0].reason, "missing exact-revision check");
  });
}

test("rejects cross-project evidence and keeps spoofed or duplicate checks from passing", () => {
  const input = hostFixture("github");
  input.snapshot.repository.id = 43;
  assert.throws(() => reviewHostEvidence(input, now), /Repository differs/);
  input.snapshot.repository.id = 42;
  input.snapshot.change.base.repo.id = 43;
  assert.throws(() => reviewHostEvidence(input, now), /different repository/);
  input.snapshot.change.base.repo.id = 42;
  input.snapshot.checks[0].app.id = 99;
  assert.equal(reviewHostEvidence(input, now).providerEvidence.requiredChecks, "incomplete");
  input.snapshot.checks[0].app.id = 51;
  input.snapshot.checks.push({ ...input.snapshot.checks[0], conclusion: "success" });
  assert.equal(reviewHostEvidence(input, now).providerEvidence.checks[0].reason, "ambiguous provider results");
});
