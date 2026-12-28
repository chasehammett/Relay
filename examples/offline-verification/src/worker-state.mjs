// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import { homedir } from "node:os";
import { join } from "node:path";
import { openState, transaction } from "./state.mjs";

export function withWorkerLock(operation) {
  const state = openState(join(homedir(), ".relay-milestone-a", "worker"));
  try {
    return transaction(state, () => operation(state));
  } finally {
    state.db.close();
  }
}
