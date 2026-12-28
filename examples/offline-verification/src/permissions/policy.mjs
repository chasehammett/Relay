// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { isIP } from "node:net";

const host = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
export const resourceKey = /^[a-z][a-z0-9-]{0,31}$/;
export const maxResponseBytes = 32 * 1024;

export function approvedUrl(value) {
  assert.ok(typeof value === "string" && value.length <= 220 &&
    /^https:\/\/[\x21-\x7e]+$/.test(value) && !/[?#@\\]/.test(value),
  "Site must be an HTTPS URL without credentials, query, or fragment");
  const url = new URL(value);
  assert.ok(url.protocol === "https:" && !url.port && !url.username && !url.password &&
    !isIP(url.hostname) && host.test(url.hostname) &&
    !/\.(?:localhost|local|internal|home|lan)$/.test(url.hostname),
  "Site must use a public DNS name on the default HTTPS port");
  return url;
}

export function verifyAccess(request) {
  if (request === undefined) return { network: "offline", tools: ["node:test"] };
  assert.ok(request && typeof request === "object" && !Array.isArray(request),
    "Expected an exact task access profile");
  assert.ok(["offline", "brokered"].includes(request.network),
    "Internet access requires the brokered profile");
  assert.ok(Object.keys(request).length === (request.network === "brokered" ? 3 : 2),
    "Expected an exact task access profile");
  assert.ok(Array.isArray(request.tools) && request.tools[0] === "node:test" &&
    (request.tools.length === 1 || (request.tools.length === 2 && request.tools[1] === "node:check")),
  "Tool access is limited to Node tests and optional syntax checks");
  if (request.network === "offline") return { network: "offline", tools: [...request.tools] };

  assert.ok(Array.isArray(request.sites) && request.sites.length >= 1 && request.sites.length <= 3,
    "Approve between one and three exact URLs");
  const sites = request.sites.map((site) => {
    assert.ok(site && Object.keys(site).length === 2 &&
      typeof site.key === "string" && resourceKey.test(site.key), "Invalid resource name");
    return { key: site.key, url: approvedUrl(site.url).href };
  });
  assert.equal(new Set(sites.map(({ key }) => key)).size, sites.length, "Resource names must be unique");
  assert.equal(new Set(sites.map(({ url }) => url)).size, sites.length, "Approved URLs must be unique");
  return { network: "brokered", tools: [...request.tools], sites };
}

export function approvalRequired(access) {
  return access.network === "brokered" || access.tools.includes("node:check");
}
