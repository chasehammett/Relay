// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import { read, transaction, write } from "../state.mjs";
import { approvalRequired, verifyAccess } from "./policy.mjs";

const lifetimeMs = 30 * 60 * 1000;

export function accessPlan(task) {
  const access = verifyAccess(task.access);
  return { digest: createHash("sha256").update(JSON.stringify(task)).digest("hex"),
    repository: task.repository, revision: task.revision, access, required: approvalRequired(access) };
}

export function approve(state, task, digest) {
  const plan = accessPlan(task);
  assert.ok(plan.required, "Default offline tasks do not require a grant");
  assert.equal(digest, plan.digest, "Approval does not match the selected task");
  const grant = { id: randomUUID(), ...plan, expiresAt: new Date(Date.now() + lifetimeMs).toISOString() };
  write(state, "grant", grant.id, grant);
  return grant;
}

export function revoke(state, id) {
  return transaction(state, () => {
    const grant = read(state, "grant", id);
    assert.ok(grant, "Grant not found");
    grant.revoked = true;
    write(state, "grant", id, grant);
    return grant;
  });
}

export function verifyGrant(state, task, id, runId, claim = false) {
  const plan = accessPlan(task);
  if (!plan.required) {
    assert.ok(!id, "Default offline tasks do not use an access grant");
    return null;
  }
  const grant = id && read(state, "grant", id);
  assert.ok(grant && !grant.revoked && Date.parse(grant.expiresAt) > Date.now(),
    "Task access requires a current explicit approval");
  assert.equal(grant.digest, plan.digest, "Approval belongs to a different task");
  if (claim && !grant.runId) {
    grant.runId = runId;
    write(state, "grant", id, grant);
  }
  assert.equal(grant.runId, runId, "Approval belongs to a different run");
  return { id: grant.id, expiresAt: grant.expiresAt };
}
