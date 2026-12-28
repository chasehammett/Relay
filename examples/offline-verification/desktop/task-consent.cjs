// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

function consentDetails(plan, test) {
  const tools = plan.access.tools.join(", ");
  const sites = plan.access.sites?.map(({ url }) => `GET ${url}`) ?? [];
  return [
    plan.repository,
    `Revision: ${plan.revision}`,
    `Test: ${test}`,
    `Tools: ${tools}`,
    sites.length ? "Site access: controller downloads into an offline worker" : "Site access: offline",
    ...sites,
    ...(plan.required ? ["This approval is for one run and expires after 30 minutes."] : []),
  ].join("\n");
}

module.exports = { consentDetails };
