// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

const { randomUUID } = require("node:crypto");
const { mkdir, rename, unlink, writeFile } = require("node:fs/promises");
const { join } = require("node:path");

async function writeAtomic(path, body) {
  const temporary = `${path}.${randomUUID()}`;
  await writeFile(temporary, body, { mode: 0o600, flag: "wx" });
  try {
    await rename(temporary, path);
  } finally {
    await unlink(temporary).catch((error) => { if (error.code !== "ENOENT") throw error; });
  }
}

function formatContext(entry, run) {
  const { task, objective, id } = entry;
  const status = run?.status ?? "draft";
  const next = {
    draft: "Approve and run this saved task in Relay.",
    pending: "Use Resume saved task to start the saved run.",
    running: "Check whether the controller is active before resuming.",
    failed: "Review the last attempt and use Resume saved task after correcting the runtime issue.",
    rejected: "Review the failure and prepare a new task with corrected inputs.",
    succeeded: "Review the run evidence against the pinned revision and objective.",
  }[status];
  return [
    "# Task context", "", "## Objective", "", objective, "", "## Inputs", "",
    "- Read the applicable repository instructions before acting.",
    `- Checkout: ${JSON.stringify(task.repository)}`,
    `- Pinned commit: ${task.revision}`,
    ...task.files.map((path) => `- \`${path}\``),
    "", "## Process and check", "",
    "- One offline verification worker. Model calls and token budget are zero.",
    `- Run the committed \`${task.test}\` suite. Expect ${task.expectedTests} tests, with zero failures and skips.`,
    "- Use Relay to run or resume. It records receipts in its local ledger.",
    "", "## Status and output", "",
    `- Status: ${status}`, `- Task and run ID: ${id}`,
    `- Ledger directory: ${JSON.stringify(entry.state)}`,
    `- Recorded attempts: ${run?.attempts.length ?? 0}`,
    ...(run?.error ? [`- Last error: ${JSON.stringify(run.error)}`] : []),
    ...(run?.report ? [`- Verified revision: ${run.report.revision}`] : []),
    ...Object.entries(run?.report?.sourceHashes ?? {}).map(([file, hash]) => `- Input SHA-256: ${file} · ${hash}`),
    `- Next action: ${next}`, "",
    "This file is a handoff snapshot. Reopen it in Relay to refresh status from the ledger.",
    "",
  ].join("\n");
}

function taskContext(root, { readJson, runCli }) {
  const tasks = join(root, "tasks");
  const latest = join(tasks, "latest.json");
  async function save(entry) {
    const id = randomUUID();
    const folder = join(tasks, id);
    await mkdir(tasks, { recursive: true, mode: 0o700 });
    await mkdir(folder, { mode: 0o700 });
    await writeAtomic(join(folder, "task.json"), JSON.stringify({ version: 1, ...entry, id }, null, 2) + "\n");
    const view = await load(id, { checkLedger: false });
    await writeAtomic(latest, JSON.stringify({ id }) + "\n");
    return view;
  }

  async function load(id, { checkLedger = true } = {}) {
    if (!/^[a-f0-9-]{36}$/.test(id)) throw new Error("Invalid saved task ID.");
    const folder = join(tasks, id);
    const entry = await readJson(join(folder, "task.json"));
    if (entry.version !== 1 || id !== entry.id) throw new Error("Invalid saved task version or identity.");
    if (entry.task.access !== undefined || entry.task.candidate !== undefined) {
      throw new Error("App-created tasks are limited to offline checks.");
    }
    let run;
    if (checkLedger) {
      try {
        run = await runCli(["status", entry.state, id]);
      } catch (error) {
        if (error.message !== "Relay: Run not found") throw error;
      }
    }
    const path = join(folder, "CONTEXT.md");
    const text = formatContext(entry, run);
    await writeAtomic(path, text);
    return { entry, path, text, status: run?.status ?? "draft" };
  }

  async function last() {
    try {
      const { id } = await readJson(latest);
      return load(id);
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
      return null;
    }
  }
  return { save, last };
}
module.exports = { taskContext, formatContext };
