// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import test from "node:test";
import { cents } from "./cents.mjs";

test("rounds a decimal dollar amount to the nearest cent", () => {
  assert.equal(cents(0.29), 29, "RELAY_FIXTURE_EXPECTED_CENTS_29");
});

test("keeps whole-dollar amounts intact", () => {
  assert.equal(cents(5), 500);
});
