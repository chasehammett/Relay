// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { performance } from "node:perf_hooks";
import { command } from "./process.mjs";
import { withWorkerLock } from "./worker-state.mjs";

export const profile = "relay-milestone-a";
export const context = "colima-relay-milestone-a";
export const image = "sha256:36ae19f59c91f3303c7a648f07493fe14c4bd91320ac8d898416327bacf1bbfa";
const worker = readFileSync(new URL("./worker.cjs", import.meta.url), "utf8");

export function docker(args, options) {
  return command("docker", ["--context", context, ...args], options);
}

export function verifyWorkerBoundary() {
  assert.equal(docker(["info", "--format", "{{.Name}}"]).trim(), context);
  assert.equal(command("colima", ["ssh", "--profile", profile, "--", "findmnt", "-rn", "-o", "FSTYPE"])
    .split(/\s+/).some((type) => ["virtiofs", "9p", "fuse.sshfs"].includes(type)), false,
  "Unexpected host filesystem mount");
  const engine = docker(["info", "--format", "{{.ID}}"]).trim();
  assert.ok(engine, "Runtime identity is unavailable");
  return engine;
}

export function verifyRuntime() {
  const engine = verifyWorkerBoundary();
  assert.equal(docker(["image", "inspect", "--format", "{{.Id}}", image]).trim(), image);
  return engine;
}

export function reconcileWorker(engine, owner) {
  return withWorkerLock(() => reconcileOwnedWorker(engine, owner));
}

function reconcileOwnedWorker(engine, owner) {
  assert.match(owner, /^[0-9a-f-]{36}$/);
  assert.equal(verifyRuntime(), engine, "Prior worker engine changed; effects cannot be reconciled");
  const ids = docker(["ps", "-aq", "--filter", `label=relay.owner=${owner}`]).trim().split(/\s+/).filter(Boolean);
  for (const id of ids) {
    assert.match(id, /^[0-9a-f]{12,64}$/);
    const [record] = JSON.parse(docker(["inspect", id]));
    assert.equal(record.Name, `/relay-a-${owner}`);
    assert.equal(record.Config.Labels["relay.owner"], owner);
    assert.ok(!record.State.Running && !record.State.Restarting, "Previous worker is still active");
    docker(["rm", id]);
  }
  assert.equal(docker(["ps", "-aq", "--filter", `label=relay.owner=${owner}`]).trim(), "");
}

export function runOffline(input, owner = randomUUID(), engine) {
  return withWorkerLock(() => {
    if (engine) assert.equal(docker(["info", "--format", "{{.ID}}"]).trim(), engine,
      "Worker engine changed before dispatch");
    return runContainer(input, owner);
  });
}

function runContainer(input, owner) {
  const start = performance.now();
  const name = `relay-a-${owner}`;
  const id = docker(["create", "-i", "--name", name, "--label", `relay.owner=${owner}`,
    "--pull=never", "--network=none", "--user=65532:65532", "--read-only", "--cap-drop=ALL",
    "--security-opt=no-new-privileges", "--memory=256m", "--memory-swap=256m", "--cpus=1",
    "--pids-limit=48", "--log-driver=none", "--tmpfs", "/work:rw,nosuid,nodev,noexec,size=16m,mode=1777",
    "--entrypoint=node", image, "-e", worker]).trim();
  assert.match(id, /^[0-9a-f]{64}$/);
  try {
    const [observed] = JSON.parse(docker(["inspect", id]));
    const config = observed.HostConfig;
    assert.equal(observed.Name, `/${name}`);
    assert.equal(observed.Config.Labels["relay.owner"], owner);
    assert.equal(observed.Config.User, "65532:65532");
    assert.equal(config.NetworkMode, "none");
    assert.equal(config.ReadonlyRootfs, true);
    assert.equal(config.Privileged, false);
    assert.deepEqual(config.CapDrop, ["ALL"]);
    assert.ok(config.SecurityOpt.some((entry) => entry.startsWith("no-new-privileges")));
    assert.equal(config.Memory, 256 * 1024 * 1024);
    assert.equal(config.MemorySwap, config.Memory);
    assert.equal(config.NanoCpus, 1_000_000_000);
    assert.equal(config.PidsLimit, 48);
    assert.equal(observed.Mounts.length, 0);
    assert.deepEqual(Object.keys(config.Tmpfs), ["/work"]);
    const result = JSON.parse(docker(["start", "-ai", id], { input: JSON.stringify(input) }));
    assert.ok(Object.keys(result.boundary).length === 6 &&
      Object.values(result.boundary).every((check) => check === true), "Boundary receipt is incomplete");
    return { ...result, workerId: owner, elapsedMs: Math.round(performance.now() - start) };
  } finally {
    const label = docker(["inspect", "--format", '{{index .Config.Labels "relay.owner"}}', id]).trim();
    assert.equal(label, owner, "Refusing cleanup of a container not owned by this run");
    docker(["rm", "-f", id]);
    assert.equal(docker(["ps", "-aq", "--filter", `id=${id}`]).trim(), "",
      "Owned container remains after cleanup");
  }
}
