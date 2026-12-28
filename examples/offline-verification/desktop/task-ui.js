// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

"use strict";

function renderTaskHandoff(view) {
  set("task-context", view.text);
  byId("run-saved-task").hidden = view.status !== "draft";
  byId("resume-saved-task").hidden = !["pending", "running", "failed"].includes(view.status);
  byId("task-handoff").hidden = false;
  byId("task-intake").hidden = true;
}

byId("new-task").addEventListener("click", () => {
  byId("task-intake").hidden = false;
  byId("task-handoff").hidden = true;
  byId("objective").focus();
});
byId("last-task").addEventListener("click", () => request("lastTask", "Reading the last saved task…"));
byId("show-handoff").addEventListener("click", () => request("showHandoff", "Opening the handoff folder…"));
byId("run-saved-task").addEventListener("click", () => request("runSavedTask", "Waiting for approval and worker…"));
byId("resume-saved-task").addEventListener("click", () => request("resumeSavedTask", "Checking the saved run…"));

byId("task-form").addEventListener("submit", (event) => {
  event.preventDefault();
  request("saveTask", "Choose the repository for this task.", {
    objective: byId("objective").value,
    test: byId("test-path").value,
    files: byId("input-paths").value,
    expectedTests: byId("test-count").valueAsNumber,
  });
});
