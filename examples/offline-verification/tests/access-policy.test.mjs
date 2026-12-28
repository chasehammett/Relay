// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import test from "node:test";
import { verifyAccess } from "../src/permissions/policy.mjs";

test("binds the existing offline policy even when a manifest omits access", () => {
  const expected = { network: "offline", tools: ["node:test"] };
  assert.deepEqual(verifyAccess(), expected);
  assert.deepEqual(verifyAccess(expected), expected);
});

test("refuses internet or extra tool requests rather than broadening the sandbox", () => {
  assert.throws(() => verifyAccess({ network: "online", tools: ["node:test"] }), /Internet access/);
  assert.throws(() => verifyAccess({ network: "offline", tools: ["node:test", "shell"] }), /Tool access/);
});

test("admits an explicit syntax-check capability without enabling a shell", () => {
  const requested = { network: "offline", tools: ["node:test", "node:check"] };
  assert.deepEqual(verifyAccess(requested), requested);
});
