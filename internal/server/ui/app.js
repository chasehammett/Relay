// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The panel's startup: asks for the token when one is needed, then loads
// the line and starts the event stream. The page code is in the other files.
"use strict";

// ---------- token ----------
function askToken() {
  if (!$("#modal").hidden) return;
  const t = h("input", { type: "password", placeholder: "paste the token relay serve printed" });
  modal("This panel needs a token", [h("div", { class: "row" }, t)], "Use token", async () => { sessionStorage.setItem("relay-token", t.value.trim()); refresh(); });
}


// ---------- boot ----------
(function boot() {
  $("#view").addEventListener("scroll", moreBelow, { passive: true });
  $("#morebtn").addEventListener("click", () => { const v = $("#view"); v.scrollBy({ top: v.clientHeight * 0.8, behavior: calm() ? "auto" : "smooth" }); });
  new ResizeObserver(moreBelow).observe($("#view"));
  new MutationObserver(() => requestAnimationFrame(moreBelow)).observe($("#view"), { childList: true, subtree: true });
  const m = location.hash.match(/token=([^&]+)/);
  if (m) { sessionStorage.setItem("relay-token", decodeURIComponent(m[1])); history.replaceState(null, "", location.pathname); }
  document.addEventListener("keydown", (e) => {
    const mod = e.metaKey || e.ctrlKey;
    if (mod && (e.key === "k" || e.key === "K" || e.key === "p" || e.key === "P")) { e.preventDefault(); palette("commands"); return; }
    if (mod && (e.key === "o" || e.key === "O")) { e.preventDefault(); palette("files"); return; }
    if (mod && e.shiftKey && (e.key === "f" || e.key === "F")) { e.preventDefault(); openSidePane("search"); return; }
    if (!$("#palette").hidden) return;
    if (e.key === "Escape") { if (!$("#modal").hidden) { $("#modal").hidden = true; return; } closeDrawer(); return; }
    const typing = ["INPUT", "TEXTAREA", "SELECT"].includes(document.activeElement.tagName);
    if (typing || e.metaKey || e.ctrlKey || e.altKey || !$("#modal").hidden) return;
    if (e.key === "n" || e.key === "N") { e.preventDefault(); newItem(); }
    if (S.view === "graph" && X.graph.view) {
      if (e.key === "+" || e.key === "=") { X.graph.view.zoomBy(1.6); return; }
      if (e.key === "-") { X.graph.view.zoomBy(1 / 1.6); return; }
      if (e.key === "0") { X.graph.view.goLevel("map"); return; }
    }
    const k = Number(e.key); if (k >= 1 && k <= VIEWS.length) go(VIEWS[k - 1][0]);
  });
  refresh(); loadConsoles(); stream();
  api("GET", "/api/activity").then((rows) => {
    for (const r of rows) S.feed.push({ time: r.time, item: r.item, stage: r.stage, text: r.text, err: !!r.err });
    for (const r of rows.slice().reverse()) S.last[r.item] = { time: r.time, item: r.item, stage: r.stage, text: r.text, err: !!r.err };
    rows.forEach((r) => seen.add("f" + r.time + r.item + r.text));
    if (S.view === "line") paint();
  }).catch(() => {});
  setInterval(() => { if (S.state && S.state.items.some((i) => i.status === "running") && S.view === "line") paint(); }, 1000);
  loadTeam().then(() => { if (S.view === "line") paint(); });
  setInterval(async () => {
    const got = await loadTeam();
    const typing = document.activeElement && document.activeElement.closest && document.activeElement.closest(".say");
    if (got && S.view === "line" && !typing) paint();
  }, 2000);
})();
