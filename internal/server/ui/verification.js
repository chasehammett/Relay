// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Per-window evidence for Line items. Worker runs also have a local ledger ID.
"use strict";

const verificationViews = new Map();

function verificationEntry(id) {
  if (!verificationViews.has(id)) verificationViews.set(id, {});
  return verificationViews.get(id);
}

function verificationPath(item, kind = "") {
  return `/api/items/${encodeURIComponent(item.id)}/verification${kind ? "/" + kind : ""}`;
}

function repaintVerification(item) {
  if (S.open === item.id && S.tab === "verification" && S.item) drawItem();
}

async function refreshVerification(item) {
  const view = verificationEntry(item.id);
  try {
    view.source = await api("GET", verificationPath(item));
    view.error = "";
  } catch (error) {
    view.error = error.message;
  }
  repaintVerification(item);
}

async function verifyItem(item, kind, body) {
  const view = verificationEntry(item.id);
  if (view.busy) return;
  view.busy = kind;
  view.error = "";
  repaintVerification(item);
  try {
    view[kind] = await api("POST", verificationPath(item, kind), body);
    await refreshVerification(item);
  } catch (error) {
    view.error = error.message;
  } finally {
    view.busy = "";
    repaintVerification(item);
  }
}

async function importVerification(item, file) {
  const view = verificationEntry(item.id);
  try {
    if (!file) return;
    if (file.size > 512 * 1024) throw new Error("Choose a snapshot JSON of at most 512 KiB.");
    await verifyItem(item, "host", JSON.parse(await file.text()));
  } catch (error) {
    view.error = error.message;
    repaintVerification(item);
  }
}

function hostVerification(report, revision) {
  if (!report) return null;
  const evidence = report.providerEvidence;
  const moved = report.change.source !== revision;
  const stale = Date.now() - Date.parse(report.observedAt) > 5 * 60 * 1000;
  const labels = { passed: "Passed", failed: "Failed", pending: "Pending", incomplete: "Incomplete", unknown: "Unknown" };
  const label = (check) => {
    if (stale || evidence.freshness === "stale" || moved || check.reason === "source or target revision changed") return "Stale";
    if (check.reason === "missing exact-revision check") return "Missing";
    return labels[check.state] || "Unknown";
  };
  const conclusion = stale || moved || evidence.freshness === "stale" || !evidence.exactRevision ?
    "Stale" : labels[evidence.requiredChecks] || "Unknown";
  const merge = report.observedMerge;
  return h("div", {},
    h("p", {}, `${report.provider === "github" ? "GitHub" : "GitLab"} · ${conclusion} · Local snapshot`),
    h("p", { class: "muted" }, `Observed ${report.observedAt} · source ${report.change.source} · target ${report.target?.sha || "unknown"}`),
    h("ul", {}, evidence.checks.map((check) =>
      h("li", {}, h("strong", {}, label(check)), ` · ${check.name} (${check.issuer})`, check.reason ? ` · ${check.reason}` : ""))),
    h("details", {}, h("summary", {}, "Review and merge observations"),
      ...report.reviews.map((review) => h("p", {}, `${review.actor?.name || "Unknown reviewer"} · ${review.state} · ${review.revision || "unrecorded revision"}`)),
      h("p", {}, merge ? `Merged by ${merge.actor?.name || "unknown"} · ${merge.revision || "unrecorded revision"}` : "No merge in this snapshot.")));
}

function offlineVerification(item, view) {
  const source = view.source;
  const canRun = source?.revision && source.worker && !["running", "queued"].includes(item.status);
  const field = (tag, label, key, props) => h("label", {}, label, h(tag, {
    ...props, value: view[key] || "", oninput: (event) => { view[key] = event.target.value; },
  }));
  const run = h("button", {
    class: "primary", disabled: Boolean(view.busy),
    onclick: () => verifyItem(item, "offline", {
      revision: source.revision, test: (view.test || "").trim(), expectedTests: Number(view.count),
      files: (view.files || "").split("\n").map((path) => path.trim()).filter(Boolean),
    }),
  }, "Run offline check");
  const result = view.offline;
  return h("section", { class: "panel section" },
    h("h3", {}, "Offline worker"),
    h("p", { class: "muted" }, "Run a committed Node test on this item’s exact revision. No model calls or worker network access."),
    canRun ? h("div", { class: "fields" },
      field("input", "Test file", "test", { placeholder: "tests/example.test.mjs" }),
      field("textarea", "Dependency files, one per line", "files", { rows: 2 }),
      field("input", "Expected tests", "count", { type: "number", min: 1, step: 1 }), run
    ) : h("p", { class: "muted" }, source && !source.worker ? "Available on Apple Silicon with the dedicated Colima worker." : "Wait for a local item branch and a paused or finished item."),
    result ? h("div", {},
      h("p", {}, `${result.revision !== source?.revision ? "Stale" : result.status} · run ${result.id}`),
      result.error ? h("p", { class: "err" }, result.error) : null,
      result.output ? h("pre", { class: "term" }, result.output) : null,
      result.cleanup ? h("p", { class: "muted" }, result.cleanup) : null) : null);
}

function itemVerificationView(item) {
  const view = verificationEntry(item.id);
  const host = h("section", { class: "panel section" }, h("h3", {}, "GitHub and GitLab checks"),
    h("p", { class: "muted" }, "Review a local snapshot for the linked change. Imported evidence does not approve or merge changes."),
    item.change ? h("label", {}, "Import review snapshot", h("input", {
      type: "file", accept: ".json,application/json", disabled: Boolean(view.busy),
      onchange: (event) => importVerification(item, event.target.files[0]),
    })) : h("p", { class: "muted" }, "Link a pull or merge request to import its checks."),
    hostVerification(view.host, view.source?.revision));
  const worker = offlineVerification(item, view);
  return h("div", {},
    h("p", { class: "muted" }, view.source?.revision ? `Item revision ${view.source.revision}` : "A local item branch is required."),
    h("button", { class: "small", onclick: () => refreshVerification(item) }, "Refresh revision"),
    view.busy ? h("p", { role: "status" }, view.busy === "offline" ? "Running the offline check…" : "Reading the snapshot…") : null,
    view.error ? h("p", { class: "err", role: "alert" }, view.error) : null,
    ...(item.change ? [host, worker] : [worker, host]));
}
