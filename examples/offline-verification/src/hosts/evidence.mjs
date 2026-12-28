// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { hosts } from "./projections.mjs";

const sha = /^[0-9a-f]{40}$/;
const scopedId = /^[1-9][0-9]{0,19}$/;
const evidenceWindowMs = 5 * 60 * 1000;

function requiredChecks(rules, checks, revision, hold) {
  const keys = new Set();
  return rules.map(({ name, issuer }) => {
    assert.ok(typeof name === "string" && name.trim() && typeof issuer === "string" && issuer.trim(),
      "Required checks must name an exact issuer and check");
    const key = JSON.stringify([issuer, name]);
    assert.ok(!keys.has(key), "Required check is duplicated");
    keys.add(key);
    const matches = checks.filter((check) =>
      check.name === name && check.issuer === issuer && check.revision === revision);
    if (hold || matches.length !== 1) {
      return { name, issuer, state: "unknown", reason: hold ?? (matches.length ? "ambiguous provider results" : "missing exact-revision check") };
    }
    return { name, issuer, state: matches[0].state, native: matches[0].native };
  });
}

export function reviewHostEvidence({ scope, snapshot }, now = Date.now()) {
  assert.ok(Object.hasOwn(hosts, scope.provider), "Unsupported repository host");
  const host = hosts[scope.provider];
  assert.ok(typeof scope.workspace === "string" && scope.workspace.trim(), "Workspace is required");
  assert.ok(scopedId.test(String(scope.repositoryId)) && scopedId.test(String(scope.changeNumber)),
    "Repository and change scope must be stable numeric IDs");
  assert.match(scope.sourceSha, sha);
  assert.match(scope.targetSha, sha);
  assert.ok(Array.isArray(scope.requiredChecks) && scope.requiredChecks.length <= 100,
    "Expected explicitly scoped required checks");
  const data = host.project(snapshot);
  assert.equal(snapshot.workspace, scope.workspace, "Workspace differs from review scope");
  assert.equal(String(data.repositoryId), String(scope.repositoryId), "Repository differs from review scope");
  assert.equal(String(data.targetRepositoryId), String(scope.repositoryId), "Change targets a different repository");
  assert.equal(String(data.change.number), String(scope.changeNumber), "Change differs from review scope");
  const link = new URL(data.change.url);
  assert.ok(link.origin === `https://${host.domain}` && !link.username && !link.password,
    "Review link belongs to a different host");
  const observed = Date.parse(snapshot.observedAt);
  const freshness = !Number.isFinite(observed) || now < observed ? "invalid" :
    now - observed > evidenceWindowMs ? "stale" : "fresh";
  const fresh = freshness === "fresh";
  const exact = data.change.source === scope.sourceSha && data.target?.sha === scope.targetSha &&
    typeof data.target.ref === "string" && data.target.ref === data.change.targetRef;
  const hold = freshness === "stale" ? "snapshot is stale" :
    !fresh ? "snapshot observation time is invalid" : !exact ? "source or target revision changed" : null;
  const checks = requiredChecks(scope.requiredChecks, data.checks, scope.sourceSha, hold);
  const result = !fresh || !exact || !checks.length ? "unknown" :
    checks.some((check) => check.state === "failed") ? "failed" :
      checks.every((check) => check.state === "passed") ? "passed" : "incomplete";
  return { source: "local-provider-snapshot", provider: scope.provider, workspace: scope.workspace,
    repositoryId: String(scope.repositoryId), observedAt: snapshot.observedAt,
    issue: data.issue, change: data.change, target: data.target, reviews: data.reviews,
    providerEvidence: { fresh, freshness, exactRevision: exact, requiredChecks: result, checks },
    observedMerge: data.merge, authority: "review only" };
}
