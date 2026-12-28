// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

const { app, BrowserWindow, dialog, ipcMain, shell } = require("electron");
const { spawn } = require("node:child_process");
const { randomUUID } = require("node:crypto");
const { readFile, mkdir, realpath, rename, stat, unlink, writeFile } = require("node:fs/promises");
const { basename, dirname, join } = require("node:path");
const { consentDetails } = require("./task-consent.cjs");
const { taskContext } = require("./task-context.cjs");

let window;
let active = false;

async function readJson(path) {
  const metadata = await stat(path);
  if (!metadata.isFile() || metadata.size > 512 * 1024) throw new Error("Expected a bounded JSON file.");
  const data = await readFile(path, "utf8");
  if (Buffer.byteLength(data) > 512 * 1024) throw new Error("File changed or exceeded the size limit.");
  return JSON.parse(data);
}

async function chooseJson(title) {
  const choice = await dialog.showOpenDialog(window, {
    title, properties: ["openFile"], filters: [{ name: "Relay JSON", extensions: ["json"] }],
  });
  return choice.canceled ? null : choice.filePaths[0];
}

async function loadReport(path) {
  const result = await readJson(path);
  if (result.version !== 1 || !["regression-proof", "offline-check"].includes(result.mode) ||
      !/^[0-9a-f]{40}$/.test(result.revision) || typeof result.repository !== "string" || !Array.isArray(result.runtime?.command) ||
      typeof result.baseline?.stdout !== "string" || typeof result.cleanup !== "string") {
    throw new Error("This file is not a Relay run report.");
  }
  return result;
}

function runCli(args) {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, [join(__dirname, "../src/cli.mjs"), ...args], {
      env: { HOME: process.env.HOME, PATH: "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin",
        ELECTRON_RUN_AS_NODE: "1" },
      stdio: ["ignore", "pipe", "pipe"],
    });
    let body = "";
    let errors = "";
    let tooLarge = false;
    child.stdout.setEncoding("utf8");
    child.stdout.on("data", (chunk) => {
      if (body.length + chunk.length > 2 * 1024 * 1024) tooLarge = true;
      if (!tooLarge) body += chunk;
    });
    child.stderr.setEncoding("utf8");
    child.stderr.on("data", (chunk) => { errors = (errors + chunk).slice(-4000); });
    child.once("error", reject);
    child.once("close", (code) => {
      if (tooLarge) return reject(new Error("Run evidence exceeds the desktop display limit."));
      try {
        const value = JSON.parse(body);
        if (code === 0) return resolve(value);
        if (value.error) return reject(new Error(`Run ${value.status}. ${value.error}`));
      } catch (error) {
        if (code === 0) return reject(error);
      }
      reject(new Error(errors.split("\n").find((line) => line.startsWith("Relay:")) ??
        `Relay exited with status ${code}.`));
    });
  });
}

async function activeAction(action) {
  if (active) throw new Error("A task is already running.");
  active = true;
  try {
    return await action();
  } finally {
    active = false;
  }
}

function workspacePaths() {
  const root = app.getPath("userData");
  return { state: join(root, "state"), latest: join(root, "latest-run.json") };
}

async function managedCheckout(path) {
  const checkout = await realpath(path);
  const parent = dirname(checkout);
  if (basename(parent) !== "worktrees") throw new Error("Choose a Relay-managed worktree.");
  const state = dirname(parent);
  if (!(await stat(join(state, "relay.sqlite"))).isFile()) throw new Error("Worktree ledger is missing.");
  return { state, id: basename(checkout) };
}

function handle(channel, action) {
  ipcMain.handle(channel, async (event, input) => {
    if (!window || event.sender !== window.webContents ||
        event.senderFrame !== window.webContents.mainFrame) return { error: "Untrusted sender." };
    try {
      return { result: await action(input) };
    } catch (error) {
      return { error: error.message };
    }
  });
}

function createWindow() {
  window = new BrowserWindow({
    width: 1040, height: 820, minWidth: 560, minHeight: 520,
    title: "Relay", backgroundColor: "#f3f5f5",
    webPreferences: { preload: join(__dirname, "preload.cjs"), sandbox: true,
      contextIsolation: true, nodeIntegration: false },
  });
  window.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
  window.webContents.on("will-navigate", (event) => event.preventDefault());
  window.on("close", (event) => { if (active) event.preventDefault(); });
  window.on("closed", () => { window = undefined; });
  return window.loadFile(join(__dirname, "index.html"));
}

app.whenReady().then(async () => {
  handle("relay:open-report", async () => {
    const path = await chooseJson("Open a Relay run report");
    return path ? loadReport(path) : null;
  });
  handle("relay:open-host-evidence", async () => {
    const path = await chooseJson("Open a local GitHub or GitLab snapshot");
    return path ? runCli(["review-host", path]) : null;
  });
  async function runManifest(task, state, id, objective) {
    const paths = workspacePaths();
    const folder = join(app.getPath("userData"), "requests");
    await mkdir(folder, { recursive: true, mode: 0o700 });
    const packet = join(folder, `${id}.json`);
    const pointer = `${paths.latest}.${id}`;
    await writeFile(packet, JSON.stringify(task), { flag: "wx", mode: 0o600 });
    try {
      const plan = await runCli(["plan", packet]);
      const choice = await dialog.showMessageBox(window, {
        type: "question",
        message: plan.required ? "Approve these task permissions and run?" : "Run this offline task?",
        detail: [objective, consentDetails(plan, task.test)].filter(Boolean).join("\n\n"),
        buttons: ["Cancel", plan.required ? "Approve and run" : "Run task"],
        defaultId: 0,
        cancelId: 0,
      });
      if (choice.response !== 1) return null;
      await runCli(["worker", "start"]);
      const grant = plan.required ? await runCli(["approve", state, packet, plan.digest]) : null;
      await writeFile(pointer, JSON.stringify({ state, id }), { flag: "wx", mode: 0o600 });
      await rename(pointer, paths.latest);
      const args = ["run", state, packet, id];
      if (grant) args.push(grant.id);
      return (await runCli(args)).report;
    } finally {
      await unlink(packet);
    }
  }

  const contexts = taskContext(app.getPath("userData"), { readJson, runCli });
  handle("relay:save-task", (input) => activeAction(async () => {
    const choice = await dialog.showOpenDialog(window, {
      title: "Choose the root of a Git checkout", properties: ["openDirectory"],
    });
    if (choice.canceled) return null;
    const checkout = await realpath(choice.filePaths[0]);
    const parent = dirname(checkout);
    const ledger = basename(parent) === "worktrees" ?
      await stat(join(dirname(parent), "relay.sqlite")).catch((error) => {
        if (error.code !== "ENOENT") throw error;
      }) : null;
    const owned = ledger ? await managedCheckout(checkout) : null;
    const { prepareOfflineTask } = await import("../src/task-intake.mjs");
    const entry = prepareOfflineTask(checkout, input, owned?.id);
    return contexts.save({ ...entry, state: owned?.state ?? workspacePaths().state });
  }));
  handle("relay:last-task", () => contexts.last());
  handle("relay:show-handoff", async () => {
    const saved = await contexts.last();
    if (!saved) throw new Error("Save a task first.");
    shell.showItemInFolder(saved.path);
    return saved;
  });
  handle("relay:run-saved-task", () => activeAction(async () => {
    const saved = await contexts.last();
    if (!saved || saved.status !== "draft") throw new Error("Choose an unrun task or resume its existing run.");
    const { task, state, id, objective } = saved.entry;
    try {
      return await runManifest(task, state, id, objective);
    } finally {
      await contexts.last();
    }
  }));
  handle("relay:run-task", () => activeAction(async () => {
    const path = await chooseJson("Choose a trusted local task manifest");
    if (!path) return null;
    const task = await readJson(path);
    const state = task.worktreeId ? (await managedCheckout(task.repository)).state : workspacePaths().state;
    return runManifest(task, state, randomUUID());
  }));
  handle("relay:resume-saved-task", () => activeAction(async () => {
    const saved = await contexts.last();
    if (!saved || !["pending", "running", "failed"].includes(saved.status)) {
      throw new Error("No resumable saved task.");
    }
    const { state, id } = saved.entry;
    try {
      return (await runCli(["resume", state, id])).report;
    } finally {
      await contexts.last();
    }
  }));
  handle("relay:resume-run", () => activeAction(async () => {
    const { state, id } = await readJson(workspacePaths().latest);
    return (await runCli(["resume", state, id])).report;
  }));
  handle("relay:preview-cleanup", async () => {
    const choice = await dialog.showOpenDialog(window, {
      title: "Choose a Relay-managed worktree", properties: ["openDirectory"],
    });
    if (choice.canceled) return null;
    const { state, id } = await managedCheckout(choice.filePaths[0]);
    return runCli(["worktree", state, "preview", id]);
  });
  handle("relay:start-worker", () => activeAction(() => runCli(["worker", "start"])));
  await createWindow();
});
app.on("activate", () => { if (!window) void createWindow(); });
app.on("before-quit", (event) => { if (active) event.preventDefault(); });
app.on("window-all-closed", () => app.quit());
