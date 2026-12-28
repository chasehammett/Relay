// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { spawnSync } = require("node:child_process");

const root = fs.mkdtempSync("/work/relay-");
const input = JSON.parse(fs.readFileSync(0, "utf8"));
const boundary = {
  nonRoot: process.getuid() !== 0,
  loopbackOnly: Object.values(os.networkInterfaces()).flat().every((entry) => entry.internal),
  noDockerSocket: !fs.existsSync("/var/run/docker.sock"),
  noGitMetadata: !fs.existsSync(path.join(root, ".git")),
  hostCanaryAbsent: !input.canary || !fs.existsSync(input.canary),
};
try {
  fs.writeFileSync("/relay-root-write-check", "", { flag: "wx" });
  boundary.rootReadOnly = false;
} catch (error) {
  boundary.rootReadOnly = error.code === "EROFS" || error.code === "EACCES";
}
if (Object.values(boundary).some((check) => !check)) throw new Error("Runtime boundary check failed");

for (const [file, body] of Object.entries(input.files)) {
  const destination = path.join(root, file);
  fs.mkdirSync(path.dirname(destination), { recursive: true });
  fs.writeFileSync(destination, body, { flag: "wx" });
}
const env = { PATH: "/usr/local/bin:/usr/bin:/bin", HOME: root, TMPDIR: root, LANG: "C.UTF-8" };
const syntaxChecked = [];
if (input.access?.tools.includes("node:check")) {
  for (const file of Object.keys(input.files).filter((name) => name.endsWith(".mjs"))) {
    const check = spawnSync(process.execPath, ["--check", `./${file}`], {
      cwd: root, env, encoding: "utf8", timeout: 1000, maxBuffer: 16 * 1024,
    });
    if (check.status !== 0 || check.error) throw new Error(`Syntax check failed for ${file}: ${check.stderr}`);
    syntaxChecked.push(file);
  }
}
const result = spawnSync(process.execPath, ["--test", "--test-reporter=tap", input.test], {
  cwd: root,
  env,
  encoding: "utf8",
  timeout: 20_000,
  maxBuffer: 192 * 1024,
});
if (result.error || result.signal || result.status === null) {
  throw new Error(`Test process did not complete: ${result.error?.code ?? result.signal}`);
}
const candidates = Object.fromEntries(input.outputs.map((file) => {
  const target = path.join(root, file);
  const stat = fs.lstatSync(target);
  if (!stat.isFile() || fs.realpathSync(target) !== target || stat.size > 64 * 1024) {
    throw new Error("Invalid returned file");
  }
  return [file, fs.readFileSync(target, "utf8")];
}));
process.stdout.write(JSON.stringify({ node: process.version, boundary, status: result.status,
  stdout: result.stdout, stderr: result.stderr, syntaxChecked, candidates }));
