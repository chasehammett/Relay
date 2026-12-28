// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import { lstatSync, mkdirSync, realpathSync } from "node:fs";
import { join } from "node:path";
import { command } from "./process.mjs";
import { read, records, transaction, write } from "./state.mjs";

const env = {
  ...Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith("GIT_"))),
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_CONFIG_GLOBAL: "/dev/null",
};
const hash = (value) => createHash("sha256").update(JSON.stringify(value)).digest("hex");
const headPattern = /^[0-9a-f]{40}$/;

function git(cwd, ...args) {
  return command("git", ["-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
    "-c", "submodule.recurse=false", ...args], { cwd, env }).trimEnd();
}

function repository(path) {
  const cwd = realpathSync(path);
  assert.equal(git(cwd, "rev-parse", "--show-toplevel"), cwd, "Run from a checkout root");
  assert.ok(!/^filter\./mi.test(git(cwd, "config", "--list", "--name-only")),
    "Repository checkout filters are outside the local pilot boundary");
  return { path: cwd, branch: git(cwd, "symbolic-ref", "HEAD"),
    common: realpathSync(git(cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")) };
}

function repoFor(record) {
  const current = repository(record.repo.path);
  assert.deepEqual(current, record.repo, "Repository location or controlling branch changed");
  return current.path;
}

function worktreeList(cwd) {
  return git(cwd, "worktree", "list", "--porcelain", "-z").split("\0\0").filter(Boolean)
    .map((block) => Object.fromEntries(block.split("\0").filter(Boolean).map((field) => {
      const space = field.indexOf(" ");
      return space < 0 ? [field, true] : [field.slice(0, space), field.slice(space + 1)];
    })));
}

function refs(cwd) {
  return new Map(git(cwd, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/relay")
    .split("\n").filter(Boolean).map((line) => line.split(" ")));
}

function pathsFor(state, record) {
  const parent = join(state.root, "worktrees");
  const path = join(parent, record.id);
  assert.equal(realpathSync(parent), parent, "Worktree parent must be managed");
  return path;
}

function validateId(id) {
  assert.match(id, /^[A-Za-z0-9][A-Za-z0-9_-]{0,47}$/);
}

function managed(state, id) {
  validateId(id);
  const record = read(state, "worktree", id);
  assert.ok(record, "Unknown worktree. Relay never adopts or retires an existing worktree.");
  return record;
}

export function inventory(state, source) {
  const repo = repository(source);
  const tasks = records(state, "worktree").filter((task) => task.repo.common === repo.common);
  const worktrees = worktreeList(repo.path).map((row) => ({
    path: row.worktree, tip: row.HEAD, branch: row.branch ?? null,
    locked: Boolean(row.locked), prunable: Boolean(row.prunable),
    relayTask: tasks.find((task) => task.branch === row.branch &&
      join(state.root, "worktrees", task.id) === row.worktree)?.id ?? null,
  }));
  return { repository: repo.path, worktrees, tasks };
}

export function createWorktree(state, id, source, base) {
  validateId(id);
  assert.match(base, headPattern);
  const repo = repository(source);
  assert.equal(git(repo.path, "rev-parse", "HEAD"), base, "Base is not the selected checkout HEAD");
  const record = { id, repo, base, branch: `refs/heads/relay/${id}`, archive: `refs/relay/archive/${id}`,
    status: "creating" };
  mkdirSync(join(state.root, "worktrees"), { recursive: true, mode: 0o700 });
  const path = pathsFor(state, record);
  transaction(state, () => {
    assert.ok(!read(state, "worktree", id), "Task already exists");
    const existing = refs(repo.path);
    assert.ok(!existing.has(record.branch) && !existing.has(record.archive) &&
      !lstatSync(path, { throwIfNoEntry: false }), "Worktree path or ref already exists");
    write(state, "worktree", id, record);
  });
  git(repoFor(record), "worktree", "add", "-b", `relay/${id}`, path, base);
  const row = worktreeList(repo.path).find((entry) => entry.worktree === path);
  assert.ok(row?.branch === record.branch && row.HEAD === base, "Worktree creation could not be verified");
  record.status = "active";
  write(state, "worktree", id, record);
  return { ...record, path };
}

function inspect(state, record) {
  const cwd = repoFor(record);
  const path = pathsFor(state, record);
  const trees = worktreeList(cwd);
  const worktree = trees.find((entry) => entry.worktree === path);
  const existing = refs(cwd);
  const tip = existing.get(record.branch);
  const archive = existing.get(record.archive);
  let reason = null;
  if (!worktree || worktree.branch !== record.branch || worktree.HEAD !== tip ||
      !lstatSync(path, { throwIfNoEntry: false })?.isDirectory() || realpathSync(path) !== path) {
    reason = "expected worktree or branch changed";
  } else if (worktree.locked || worktree.prunable) {
    reason = "worktree is locked or prunable";
  } else {
    const status = git(path, "status", "--porcelain=v1", "--ignored", "--untracked-files=all",
      "--ignore-submodules=none");
    if (status) reason = "worktree has dirty, untracked, or ignored files";
  }
  return { cwd, path, trees, worktree, tip, archive, reason };
}

export function markReady(state, id) {
  return transaction(state, () => {
    const record = managed(state, id);
    assert.equal(record.status, "active", "Only an active task can be marked ready");
    const observed = inspect(state, record);
    assert.ok(!records(state, "run").some((run) => run.status === "running" &&
      (run.task.worktreeId === id || run.task.repository === observed.path)),
    "An active run still owns this worktree");
    assert.ok(!observed.reason, observed.reason);
    assert.ok(!observed.archive, "Recovery ref already exists");
    record.status = "ready";
    record.readyTip = observed.tip;
    write(state, "worktree", id, record);
    return record;
  });
}

export function preview(state, id) {
  const record = managed(state, id);
  const observed = inspect(state, record);
  const reason = record.status !== "ready" ? `task is ${record.status}` :
    observed.reason ?? (observed.tip !== record.readyTip ? "tip changed after handoff" :
      observed.archive ? "recovery ref already exists" : null);
  const result = { id, path: observed.path, branch: record.branch, archive: record.archive,
    tip: observed.tip ?? null, eligible: !reason, reason };
  return { ...result, token: reason ? null : hash({ ...result, repo: record.repo }) };
}

export function retire(state, id, token) {
  const record = transaction(state, () => {
    const task = managed(state, id);
    const plan = preview(state, id);
    assert.ok(plan.eligible && plan.token === token, plan.reason ?? "Cleanup preview changed");
    task.status = "retiring";
    write(state, "worktree", id, task);
    return task;
  });
  const observed = inspect(state, record);
  assert.ok(!observed.reason && observed.tip === record.readyTip && !observed.archive,
    "Worktree changed before retirement");
  git(observed.cwd, "update-ref", record.archive, observed.tip, "0".repeat(40));
  assert.equal(refs(observed.cwd).get(record.archive), observed.tip, "Recovery ref was not verified");
  git(observed.cwd, "worktree", "remove", observed.path);
  assert.ok(!worktreeList(observed.cwd).some((row) => row.branch === record.branch ||
    row.worktree === observed.path), "Worktree removal could not be verified");
  command("git", ["-c", "core.hooksPath=/dev/null", "update-ref", "--stdin"], {
    cwd: repoFor(record), env,
    input: `start\nverify ${record.archive} ${observed.tip}\ndelete ${record.branch} ${observed.tip}\nprepare\ncommit\n`,
  });
  const ending = refs(observed.cwd);
  assert.ok(!ending.has(record.branch) && ending.get(record.archive) === observed.tip,
    "Retirement readback failed");
  record.status = "retired";
  write(state, "worktree", id, record);
  return { id, tip: observed.tip, archive: record.archive, branch: record.branch, status: record.status };
}

export function restore(state, id) {
  const record = transaction(state, () => {
    const task = managed(state, id);
    assert.equal(task.status, "retired", "Only definitively retired tasks can be restored");
    const cwd = repoFor(task);
    const existing = refs(cwd);
    assert.ok(!existing.has(task.branch) && existing.get(task.archive) === task.readyTip,
      "Branch or recovery ref changed");
    task.status = "restoring";
    write(state, "worktree", id, task);
    return task;
  });
  const cwd = repoFor(record);
  // Verify the preserved ref and create the branch as one Git reference transaction.
  command("git", ["-c", "core.hooksPath=/dev/null", "update-ref", "--stdin"], {
    cwd, env, input: `start\nverify ${record.archive} ${record.readyTip}\ncreate ${record.branch} ${record.readyTip}\nprepare\ncommit\n`,
  });
  assert.equal(refs(cwd).get(record.branch), record.readyTip);
  record.status = "restored";
  write(state, "worktree", id, record);
  return { id, tip: record.readyTip, archive: record.archive, branch: record.branch, status: record.status };
}
