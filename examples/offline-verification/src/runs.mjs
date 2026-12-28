// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { realpathSync } from "node:fs";
import { join } from "node:path";
import { read, records, transaction, write } from "./state.mjs";
import { executeTask, verifyTask } from "./task.mjs";
import { reconcileWorker, runOffline } from "./runner.mjs";
import { verifyGrant } from "./permissions/grants.mjs";
import { prepareResources } from "./permissions/resources.mjs";

function processAlive(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    if (error.code === "ESRCH") return false;
    throw error;
  }
}

export function runState(state, id) {
  assert.match(id, /^[a-f0-9-]{36}$/);
  const job = read(state, "run", id);
  assert.ok(job, "Run not found");
  return job;
}

function validateOwnership(state, task) {
  const repo = realpathSync(task.repository);
  const item = records(state, "worktree").find((worktree) =>
    join(state.root, "worktrees", worktree.id) === repo);
  if (item || task.worktreeId) {
    assert.ok(item?.id === task.worktreeId && item?.status === "active",
      "Managed task requires its active worktree identity");
  }
}

export function startRun(state, id, task, grantId) {
  assert.match(id, /^[a-f0-9-]{36}$/);
  verifyTask(task);
  transaction(state, () => {
    assert.equal(read(state, "run", id), null, "Run already exists");
    validateOwnership(state, task);
    const grant = verifyGrant(state, task, grantId, id, true);
    write(state, "run", id, { id, task, grant, status: "pending", attempts: [], resources: {} });
  });
  return resumeRun(state, id);
}

export function resumeRun(state, id) {
  const job = transaction(state, () => {
    const current = runState(state, id);
    if (current.status === "succeeded") return current;
    validateOwnership(state, current.task);
    verifyGrant(state, current.task, current.grant?.id, id);
    if (current.status === "running") {
      const last = current.attempts.at(-1);
      assert.ok(!processAlive(last.pid), "Run already has a live controller");
      last.outcome = "interrupted";
      last.finishedAt = new Date().toISOString();
    }
    assert.notEqual(current.status, "rejected", "Rejected verification requires a new task");
    const attempt = { pid: process.pid, startedAt: new Date().toISOString(), checks: [] };
    current.attempts.push(attempt);
    current.status = "running";
    write(state, "run", id, current);
    return current;
  });
  if (job.status === "succeeded") return job;
  const attempt = job.attempts.at(-1);
  let runtimeFailure = false;
  const save = () => write(state, "run", id, job);
  try {
    for (const prior of job.attempts.slice(0, -1)) {
      if (prior.worker) {
        runtimeFailure = true;
        reconcileWorker(prior.worker.engine, prior.worker.owner);
        prior.reconciled = prior.worker;
        delete prior.worker;
        save();
      }
    }
    runtimeFailure = false;
    const authorize = () => verifyGrant(state, job.task, job.grant?.id, id);
    job.report = executeTask(job.task, {
      authorize,
      resources(sites) {
        return prepareResources(sites, job.resources, (key, value) => transaction(state, () => {
          if (value.state === "requesting") authorize();
          job.resources[key] = value;
          save();
        }));
      },
      runtime(verify) {
        runtimeFailure = true;
        const engine = verify();
        runtimeFailure = false;
        return engine;
      },
      execute(engine, input) {
        runtimeFailure = true;
        const owner = randomUUID();
        transaction(state, () => {
          authorize();
          attempt.worker = { owner, engine };
          save();
        });
        const result = runOffline(input, owner, engine);
        delete attempt.worker;
        attempt.checks.push({ status: result.status, stdout: result.stdout, stderr: result.stderr });
        save();
        runtimeFailure = false;
        return result;
      },
    });
    job.report.approval = job.grant ?? null;
    job.status = "succeeded";
    delete job.error;
  } catch (error) {
    job.status = runtimeFailure ? "failed" : "rejected";
    job.error = error.message;
  }
  attempt.outcome = job.status;
  attempt.finishedAt = new Date().toISOString();
  save();
  return job;
}
