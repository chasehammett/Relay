// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

import { lstatSync, mkdirSync, realpathSync } from "node:fs";
import { resolve, join } from "node:path";
import { DatabaseSync } from "node:sqlite";

export function openState(directory) {
  const root = resolve(directory);
  mkdirSync(root, { recursive: true, mode: 0o700 });
  const info = lstatSync(root);
  if (!info.isDirectory() || info.uid !== process.getuid() || (info.mode & 0o077)) {
    throw new Error("State directory must be private and owned by the current user");
  }
  const path = join(realpathSync(root), "relay.sqlite");
  const existing = lstatSync(path, { throwIfNoEntry: false });
  if (existing && (!existing.isFile() || existing.uid !== process.getuid())) {
    throw new Error("Invalid state database");
  }
  const db = new DatabaseSync(path);
  db.exec(`PRAGMA synchronous=FULL; PRAGMA busy_timeout=3000;
    CREATE TABLE IF NOT EXISTS records (kind TEXT, id TEXT, body TEXT NOT NULL,
      PRIMARY KEY (kind,id));`);
  return { db, root: realpathSync(root) };
}

export function transaction(state, operation) {
  state.db.exec("BEGIN IMMEDIATE");
  try {
    const result = operation();
    state.db.exec("COMMIT");
    return result;
  } catch (error) {
    state.db.exec("ROLLBACK");
    throw error;
  }
}

export function read(state, kind, id) {
  const row = state.db.prepare("SELECT body FROM records WHERE kind=? AND id=?").get(kind, id);
  return row ? JSON.parse(row.body) : null;
}

export function write(state, kind, id, value) {
  state.db.prepare(`INSERT INTO records VALUES (?,?,?) ON CONFLICT(kind,id)
    DO UPDATE SET body=excluded.body`).run(kind, id, JSON.stringify(value));
}

export function records(state, kind) {
  return state.db.prepare("SELECT body FROM records WHERE kind=?").all(kind)
    .map((row) => JSON.parse(row.body));
}
