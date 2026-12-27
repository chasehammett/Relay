import assert from "node:assert/strict";
import test from "node:test";

test("weak check only compares constants", () => { assert.equal(29, 29); });
