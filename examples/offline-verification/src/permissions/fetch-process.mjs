// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import { fetchApprovedText } from "./fetch.mjs";

try {
  if (process.argv.length !== 3) throw new Error("A single approved URL is required");
  process.stdout.write(JSON.stringify(await fetchApprovedText(process.argv[2])));
} catch (error) {
  process.stderr.write(error.message + "\n");
  process.exitCode = 1;
}
