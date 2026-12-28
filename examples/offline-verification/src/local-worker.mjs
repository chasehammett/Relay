// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { randomUUID } from "node:crypto";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { command } from "./process.mjs";
import { context, docker, image, profile, verifyRuntime, verifyWorkerBoundary } from "./runner.mjs";
import { withWorkerLock } from "./worker-state.mjs";

const workerArgs = [
  "--profile", profile, "--cpus", "2", "--memory", "2", "--disk", "8", "--root-disk", "8",
  "--mount", "none", "--activate=false", "--ssh-agent=false", "--ssh-config=false",
  "--kubernetes=false", "--port-forwarder=none",
];

function observedProfile() {
  return command("colima", ["list", "--json"]).trim().split("\n").filter(Boolean)
    .map((line) => JSON.parse(line)).find((item) => item.name === profile) ?? null;
}

function ownership(root) {
  try {
    return JSON.parse(readFileSync(join(root, "ownership.json"), "utf8"));
  } catch (error) {
    if (error.code === "ENOENT") return null;
    throw error;
  }
}

function recordOwner(root, owner) {
  const temporary = join(root, `owner-${randomUUID()}.tmp`);
  writeFileSync(temporary, JSON.stringify(owner) + "\n", { flag: "wx", mode: 0o600 });
  try {
    renameSync(temporary, join(root, "ownership.json"));
  } finally {
    rmSync(temporary, { force: true });
  }
}

function loadCachedImage(root) {
  const sourceContext = process.env.RELAY_IMAGE_SOURCE_CONTEXT;
  assert.ok(sourceContext && sourceContext !== context,
    "Preload the pinned image in the owned worker, or set RELAY_IMAGE_SOURCE_CONTEXT for this CLI invocation.");
  assert.match(sourceContext, /^[A-Za-z0-9][A-Za-z0-9_.-]*$/);
  const dockerSource = (args, options) => command("docker", ["--context", sourceContext, ...args], options);
  assert.equal(dockerSource(["image", "inspect", "--format", "{{.Id}}", image]).trim(), image);
  const staging = mkdtempSync(join(root, "image-"));
  try {
    const file = join(staging, "node-arm64.tar");
    dockerSource(["image", "save", "--output", file, image], { timeout: 60_000 });
    docker(["image", "load", "--input", file], { timeout: 60_000 });
  } finally {
    rmSync(staging, { recursive: true, force: true });
  }
}

export function manageWorker(action) {
  assert.ok(["start", "status", "stop"].includes(action), "Choose worker start, status, or stop");
  const startedAt = performance.now();
  return withWorkerLock(({ root }) => {
    const found = observedProfile();
    let owner = ownership(root);
    const present = Boolean(found);
    const running = found?.status === "Running";
    if (!owner && present) throw new Error("Existing profile is not owned by Relay's lifecycle manager");
    if (owner?.engine && !present) throw new Error("Recorded worker is missing; inspect ownership before replacing it");
    if (action === "status") {
      return { profile, running, engine: running ? checkedEngine(owner) : owner?.engine ?? null };
    }
    if (action === "stop") {
      if (!running) return { profile, running: false, stopped: false };
      const engine = checkedEngine(owner);
      assert.equal(docker(["ps", "-aq"]).trim(), "", "Worker still contains a running or unreconciled container");
      command("colima", ["stop", "--profile", profile], { timeout: 60_000 });
      assert.equal(observedProfile()?.status, "Stopped");
      return { profile, running: false, stopped: true, engine };
    }
    if (!owner) {
      owner = { profile, engine: null };
      recordOwner(root, owner);
    }
    if (!running) command("colima", ["start", ...workerArgs], { timeout: 150_000 });
    const engine = verifyWorkerBoundary();
    if (owner.engine) assert.equal(engine, owner.engine, "Worker engine does not match recorded ownership");
    if (!running || !owner.engine) {
      command("colima", ["ssh", "--profile", profile, "--", "sudo", "sysctl", "-w",
        "kernel.pid_max=8192", "kernel.threads-max=8192"]);
    }
    if (!owner.engine) recordOwner(root, { profile, engine });
    const hasImage = docker(["image", "ls", "--no-trunc", "--quiet"]).split(/\s+/).includes(image);
    if (!hasImage) loadCachedImage(root);
    assert.equal(verifyRuntime(), engine);
    return { profile, context, image, engine, running: true, reused: running && hasImage,
      startedVm: !running, loadedImage: !hasImage, elapsedMs: Math.round(performance.now() - startedAt) };
  });
}

function checkedEngine(owner) {
  assert.ok(owner?.engine, "Worker ownership has not been verified");
  const engine = verifyRuntime();
  assert.equal(engine, owner.engine, "Worker engine does not match recorded ownership");
  return engine;
}
