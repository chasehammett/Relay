// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { fileURLToPath } from "node:url";
import { command } from "../process.mjs";

function fetchText(url) {
  const local = fileURLToPath(new URL("./fetch-process.mjs", import.meta.url));
  return JSON.parse(command(process.execPath, [local, url], {
    env: { PATH: "/usr/bin:/bin", ELECTRON_RUN_AS_NODE: "1" },
    timeout: 8000, maxBuffer: 256 * 1024,
  }));
}

export function prepareResources(sites, saved, checkpoint, fetch = fetchText) {
  const files = {};
  const receipts = [];
  for (const site of sites) {
    let cached = saved[site.key];
    assert.ok(!cached || (cached.state === "ready" && cached.url === site.url),
      "An earlier site request is unresolved. Start a freshly reviewed run to retry.");
    if (!cached) {
      checkpoint(site.key, { state: "requesting", url: site.url });
      cached = { state: "ready", url: site.url, ...fetch(site.url) };
      checkpoint(site.key, cached);
    }
    const { body, type, bytes } = cached;
    const file = `.relay-resources/${site.key}.txt`;
    files[file] = body;
    receipts.push({ file, url: site.url, type, bytes,
      sha256: createHash("sha256").update(body).digest("hex") });
  }
  return { files, receipts };
}
