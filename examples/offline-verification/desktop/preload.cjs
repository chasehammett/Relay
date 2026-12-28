// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

const { contextBridge, ipcRenderer } = require("electron");

contextBridge.exposeInMainWorld("relay", {
  startWorker: () => ipcRenderer.invoke("relay:start-worker"),
  openHostEvidence: () => ipcRenderer.invoke("relay:open-host-evidence"),
  openReport: () => ipcRenderer.invoke("relay:open-report"),
  resumeRun: () => ipcRenderer.invoke("relay:resume-run"),
  previewCleanup: () => ipcRenderer.invoke("relay:preview-cleanup"),
  runTask: () => ipcRenderer.invoke("relay:run-task"),
  saveTask: (input) => ipcRenderer.invoke("relay:save-task", input),
  lastTask: () => ipcRenderer.invoke("relay:last-task"),
  showHandoff: () => ipcRenderer.invoke("relay:show-handoff"),
  runSavedTask: () => ipcRenderer.invoke("relay:run-saved-task"),
  resumeSavedTask: () => ipcRenderer.invoke("relay:resume-saved-task"),
});
