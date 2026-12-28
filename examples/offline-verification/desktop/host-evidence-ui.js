// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

"use strict";

function renderHostEvidence(report) {
  const { providerEvidence: proof, change, target } = report;
  const platform = report.provider === "github" ? "GitHub" : "GitLab";
  const changeType = report.provider === "github" ? "pull request" : "merge request";
  const byHostId = (id) => document.getElementById(id);
  const assign = (id, value) => { byHostId(id).textContent = value; };

  function badge(text, state) {
    const element = document.createElement("span");
    element.className = "host-badge";
    element.dataset.state = state;
    element.textContent = text;
    return element;
  }

  function checkRow(check) {
    const item = document.createElement("li");
    const detail = document.createElement("div");
    const name = document.createElement("strong");
    name.textContent = check.name;
    const note = document.createElement("small");
    note.textContent = check.reason ?? [check.native?.status, check.native?.conclusion]
      .filter(Boolean).join(" · ");
    detail.append(name, note);
    const label = check.reason === "missing exact-revision check" ? "Missing" :
      check.reason === "snapshot is stale" ? "Stale" :
        ({ passed: "Passed", failed: "Failed", pending: "Pending", unknown: "Unknown" })[check.state];
    item.append(detail, badge(label, check.state));
    return item;
  }

  assign("host-context", `${platform} ${changeType} #${change.number}`);
  assign("host-title", report.issue?.title ?? "Repository checks");
  const states = { passed: "Checks passed", failed: "Checks failed",
    incomplete: "Checks incomplete", unknown: "Checks unknown" };
  byHostId("host-assessment").replaceChildren(
    badge(states[proof.requiredChecks], proof.requiredChecks),
  );
  const freshness = proof.freshness === "stale" ? "Stale snapshot" :
    proof.fresh ? "Fresh snapshot" : "Invalid observation time";
  assign("host-freshness", [freshness, report.observedAt,
    proof.exactRevision ? "Exact revisions" : "Revision mismatch", "Local import · Review only"].join("  /  "));
  assign("host-source", change.source ?? "Unknown");
  assign("host-target", target?.sha ?? "Unknown");
  const checks = byHostId("host-checks");
  checks.replaceChildren(...proof.checks.map(checkRow));
  if (!proof.checks.length) {
    const item = document.createElement("li");
    item.textContent = "No required checks in this snapshot.";
    checks.append(item);
  }
  assign("host-reviewers", report.reviews.map(({ actor, state }) =>
    [actor?.name ?? actor?.id ?? "Unknown reviewer", state].filter(Boolean).join(" · ")).join(", ") ||
    "No reviews supplied");
  const merge = report.observedMerge;
  assign("host-merge", merge ? [merge.actor?.name ?? merge.actor?.id ?? "Unknown actor",
    merge.at ?? "Unknown time", merge.revision ?? "Unknown commit"].join(" · ") : "No merge observed");
  byHostId("host-evidence").hidden = false;
}
