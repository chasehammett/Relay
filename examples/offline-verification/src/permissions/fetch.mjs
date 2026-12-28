// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { resolve4 } from "node:dns/promises";
import { request } from "node:https";
import { BlockList, isIPv4 } from "node:net";
import { checkServerIdentity } from "node:tls";
import { approvedUrl, maxResponseBytes } from "./policy.mjs";

const privateAddresses = new BlockList();
for (const [address, prefix] of [
  ["0.0.0.0", 8], ["10.0.0.0", 8], ["100.64.0.0", 10], ["127.0.0.0", 8],
  ["169.254.0.0", 16], ["172.16.0.0", 12], ["192.0.0.0", 24], ["192.0.2.0", 24],
  ["192.88.99.0", 24], ["192.168.0.0", 16], ["198.18.0.0", 15],
  ["198.51.100.0", 24], ["203.0.113.0", 24], ["224.0.0.0", 3],
]) privateAddresses.addSubnet(address, prefix, "ipv4");

function requestText(url, address) {
  return new Promise((resolve, reject) => {
    const client = request({
      hostname: address, port: 443, servername: url.hostname, path: url.pathname,
      method: "GET", headers: { host: url.hostname, "accept-encoding": "identity",
        accept: "text/plain, text/markdown, text/html, application/json" },
      agent: false, rejectUnauthorized: true, maxHeaderSize: 8192,
      checkServerIdentity: (_, cert) => checkServerIdentity(url.hostname, cert),
      signal: AbortSignal.timeout(5000),
    }, (response) => {
      readResponse(response).then(resolve, reject).finally(() => response.destroy());
    });
    client.on("error", reject);
    client.end();
  });
}

export async function readResponse(response) {
  assert.equal(response.statusCode, 200, "Site must return HTTP 200; redirects are refused");
  const type = (response.headers["content-type"] ?? "").split(";")[0].trim().toLowerCase();
  assert.ok(["text/plain", "text/markdown", "text/html", "application/json"].includes(type),
    "Site did not return supported text");
  assert.ok(!response.headers["content-encoding"] || response.headers["content-encoding"] === "identity",
    "Compressed responses are refused");
  if (response.headers["content-length"] !== undefined) {
    assert.ok(/^\d+$/.test(response.headers["content-length"]) &&
      Number(response.headers["content-length"]) <= maxResponseBytes, "Site response exceeds 32 KiB");
  }
  const chunks = [];
  let size = 0;
  for await (const chunk of response) {
    size += chunk.length;
    assert.ok(size <= maxResponseBytes, "Site response exceeds 32 KiB");
    chunks.push(chunk);
  }
  const body = new TextDecoder("utf-8", { fatal: true }).decode(Buffer.concat(chunks));
  return { body, type, bytes: size };
}

export async function fetchApprovedText(value, dependencies = { resolve: resolve4, request: requestText }) {
  const url = approvedUrl(value);
  const addresses = await dependencies.resolve(url.hostname);
  assert.ok(addresses.length && addresses.every((address) =>
    isIPv4(address) && !privateAddresses.check(address, "ipv4")),
  "Site did not resolve exclusively to public IPv4 addresses");
  return dependencies.request(url, addresses[0]);
}
