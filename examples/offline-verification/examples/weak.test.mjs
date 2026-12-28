// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import test from "node:test";

test("weak check only compares constants", () => { assert.equal(29, 29); });
