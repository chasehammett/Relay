// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Readable } from "node:stream";
import test from "node:test";
import { openState, write } from "../src/state.mjs";
import { accessPlan, approve, revoke, verifyGrant } from "../src/permissions/grants.mjs";
import { approvedUrl, maxResponseBytes } from "../src/permissions/policy.mjs";
import { fetchApprovedText, readResponse } from "../src/permissions/fetch.mjs";
import { prepareResources } from "../src/permissions/resources.mjs";

const site = { key: "guide", url: "https://docs.example.test/guide" };
const task = {
  repository: "/fixture", revision: "a".repeat(40), expectedTests: 1,
  access: { network: "brokered", tools: ["node:test", "node:check"], sites: [site] },
};

test("approval binds the task, expires, can be revoked, and serves one run only", () => {
  const path = mkdtempSync(join(tmpdir(), "relay-grant-"));
  const state = openState(path);
  try {
    const plan = accessPlan(task);
    assert.equal(plan.required, true);
    assert.throws(() => verifyGrant(state, task, null, "first"), /explicit approval/);
    assert.throws(() => approve(state, task, "wrong"), /selected task/);
    const grant = approve(state, task, plan.digest);
    assert.throws(() => verifyGrant(state, { ...task, revision: "b".repeat(40) }, grant.id, "first", true),
      /different task/);
    const changedSite = { ...task, access: { ...task.access, sites: [{ ...site, url: "https://other.example.test/" }] } };
    assert.throws(() => verifyGrant(state, changedSite, grant.id, "first", true), /different task/);
    assert.equal(verifyGrant(state, task, grant.id, "first", true).id, grant.id);
    assert.throws(() => verifyGrant(state, task, grant.id, "second", true), /different run/);
    revoke(state, grant.id);
    assert.throws(() => verifyGrant(state, task, grant.id, "first"), /explicit approval/);
    const expired = { ...approve(state, task, plan.digest), expiresAt: "2000-01-01T00:00:00Z" };
    write(state, "grant", expired.id, expired);
    assert.throws(() => verifyGrant(state, task, expired.id, "first", true), /explicit approval/);
  } finally {
    state.db.close();
    rmSync(path, { recursive: true, force: true });
  }
});

test("permits exact HTTPS URLs and rejects ambiguous or sensitive destination forms", () => {
  assert.equal(approvedUrl(site.url).href, site.url);
  for (const value of ["http://docs.example.test/guide", "https://docs.example.test:444/guide",
    "https://docs.example.test/?secret=x", "https://user@docs.example.test/", "https://192.168.1.1/",
    "https://localhost/", "https://server.local/", "https://docs.example.test/#section"]) {
    assert.throws(() => approvedUrl(value));
  }
});

test("rejects private DNS answers before transport and pins the selected public address", async () => {
  let connections = 0;
  const request = (url, address) => {
    connections++;
    assert.equal(url.href, site.url);
    assert.equal(address, "93.184.216.34");
    return { body: "fixture", type: "text/plain", bytes: 7 };
  };
  for (const ip of ["127.0.0.1", "169.254.169.254", "100.64.0.1", "10.0.0.1", "::1"]) {
    await assert.rejects(fetchApprovedText(site.url, {
      resolve: async () => ["93.184.216.34", ip], request,
    }), /public IPv4/);
  }
  assert.equal(connections, 0);
  assert.equal((await fetchApprovedText(site.url, {
    resolve: async () => ["93.184.216.34"], request,
  })).body, "fixture");
  assert.equal(connections, 1);
});

test("refuses redirects, compressed content and oversized bodies", async () => {
  function response(status, headers = {}, chunks = [Buffer.from("fixture")]) {
    return Object.assign(Readable.from(chunks), {
      statusCode: status, headers: { "content-type": "text/plain", ...headers },
    });
  }
  await assert.rejects(readResponse(response(302, { location: "https://other.example.test/" })), /redirect/);
  await assert.rejects(readResponse(response(200, { "content-encoding": "gzip" })), /Compressed/);
  await assert.rejects(readResponse(response(200, {}, [Buffer.alloc(maxResponseBytes + 1)])), /32 KiB/);
  assert.deepEqual(await readResponse(response(200)), { body: "fixture", type: "text/plain", bytes: 7 });
});

test("fetches once and reuses the recorded bytes, while holding an interrupted request", () => {
  const saved = {};
  const states = [];
  let calls = 0;
  const checkpoint = (key, value) => { states.push(value.state); saved[key] = value; };
  const fetch = () => { calls++; return { body: "fixture", type: "text/plain", bytes: 7 }; };
  const first = prepareResources([site], saved, checkpoint, fetch);
  assert.deepEqual(prepareResources([site], saved, checkpoint, fetch), first);
  assert.deepEqual(states, ["requesting", "ready"]);
  assert.equal(calls, 1);
  assert.equal(first.files[".relay-resources/guide.txt"], "fixture");
  assert.throws(() => prepareResources([site], { guide: { state: "requesting" } }, checkpoint, fetch),
    /unresolved/);
  assert.equal(calls, 1);
});
