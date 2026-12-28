// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import { spawnSync } from "node:child_process";

export function command(executable, args, options = {}) {
  const result = spawnSync(executable, args, {
    encoding: "utf8", timeout: 35_000, maxBuffer: 512 * 1024, ...options,
  });
  if (result.error || result.status !== 0) {
    throw new Error(`${executable} ${args[0]} failed: ${result.error?.code ?? result.stderr.trim()}`);
  }
  return result.stdout;
}
