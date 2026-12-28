// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

"use strict";

const byId = (id) => document.getElementById(id);
const set = (id, value) => { byId(id).textContent = value; };
const buttons = Array.from(document.querySelectorAll("button"));

function renderScope(report) {
  const access = report.access ?? { network: "offline", tools: ["node:test"] };
  const grant = report.approval ? "Approved for this run" : "Default access";
  set("access-scope", `${grant} · ${access.tools.join(", ")} · ${access.network === "offline" ?
    "Offline" : "Approved downloads, offline worker"}`);
  const rows = [
    ...Object.entries(report.sourceHashes ?? {}).map(([file, sha]) => `${file} · ${sha}`),
    ...(report.resources ?? []).map((entry) => `${entry.file} · ${entry.url} · ${entry.sha256}`),
  ];
  byId("review-inputs").replaceChildren(...rows.map((row) => {
    const item = document.createElement("li");
    item.textContent = row;
    return item;
  }));
}

function render(report) {
  renderScope(report);
  set("repository", report.repository);
  set("revision", report.revision);
  set("command", report.runtime.command.join(" "));
  set("worker", `${report.runtime.context} · ${report.baseline.node}`);
  set("base-summary", report.candidate ? "Base regression test failed as expected" : "Offline test passed");
  set("baseline", report.baseline.stdout);
  set("candidate", report.candidate?.stdout ?? "");
  set("cleanup", report.cleanup);
  set("file", report.review?.file ?? "");
  set("diff", report.review ? `− ${report.review.before}\n+ ${report.review.after}` : "");
  set("disposition", report.review?.disposition ?? "");
  byId("candidate-details").hidden = !report.candidate;
  byId("proposal").hidden = !report.review;
  byId("review").hidden = false;
  set("status", report.mode === "regression-proof" ? "Regression proof complete." : "Offline check complete.");
}

async function request(name, pending, input) {
  const previous = byId("status").textContent;
  for (const button of buttons) button.disabled = true;
  set("status", pending);
  try {
    const response = await window.relay[name](input);
    if (response.error) throw new Error(response.error);
    if (response.result && name === "startWorker") {
      set("status", response.result.reused ?
        "Worker already warm. New runs use separate offline containers." :
        "Worker ready. It will stay warm for the next task.");
    } else if (response.result && name === "openHostEvidence") {
      renderHostEvidence(response.result);
      set("status", "Local host evidence loaded for review.");
    } else if (response.result && name === "previewCleanup") {
      const plan = response.result;
      set("preview-disposition", plan.eligible ? "Eligible for explicit retirement." : `Held: ${plan.reason}`);
      set("preview-target", `${plan.branch} · ${plan.tip ?? "unknown tip"}`);
      byId("cleanup-preview").hidden = false;
      set("status", "Preview only. No Git changes applied.");
    } else if (["saveTask", "lastTask", "showHandoff"].includes(name)) {
      if (response.result) renderTaskHandoff(response.result);
      set("status", response.result ? "Saved task loaded." : name === "lastTask" ? "No saved task yet." : previous);
    } else if (response.result) render(response.result);
    else set("status", previous);
  } catch (error) {
    set("status", `Unable to complete action. ${error.message}`);
  } finally {
    for (const button of buttons) button.disabled = false;
    if (["runSavedTask", "resumeSavedTask", "resumeRun"].includes(name) && !byId("task-handoff").hidden) {
      try {
        const saved = await window.relay.lastTask();
        if (saved.result) renderTaskHandoff(saved.result);
        if (saved.error) throw new Error(saved.error);
      } catch (error) {
        set("status", `${byId("status").textContent} Handoff refresh failed. ${error.message}`);
      }
    }
  }
}
byId("open").addEventListener("click", () => request("openReport", "Choose a run report."));
byId("run").addEventListener("click", () => request("runTask", "Choose a task. Relay will start the worker after approval."));
byId("resume").addEventListener("click", () => request("resumeRun", "Checking saved run state…"));
byId("preview").addEventListener("click", () => request("previewCleanup", "Choose a managed worktree."));
byId("worker-start").addEventListener("click", () => request("startWorker", "Preparing the local worker…"));
byId("host-open").addEventListener("click", () => request("openHostEvidence", "Choose a local host snapshot."));
