// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The item drawer: timeline, documents, diff, proof and live output.
"use strict";

// ---------- item drawer ----------
async function openItem(id, tab) { S.open = id; S.tab = tab || "timeline"; S.item = null; await loadItem(id); }
function closeDrawer() { S.open = null; S.item = null; $("#drawer").hidden = true; }

// A click outside the item panel closes it, as Escape does. Not when the
// click opened or switched an item (a card, an activity row), landed in a
// dialog or a toast, or hit something the panel redrew away while handling
// it.
let openAtPress = null;
document.addEventListener("pointerdown", () => { openAtPress = S.open; }, true);
document.addEventListener("click", (e) => {
  const d = $("#drawer");
  if (!d || d.hidden || !e.target.isConnected) return;
  if (e.target.closest("#drawer, #modal, .toast, .toasts")) return;
  if (S.open !== openAtPress) return;
  closeDrawer();
});
async function loadItem(id, quiet) {
  try {
    const it = await api("GET", "/api/items/" + encodeURIComponent(id));
    const extra = {};
    if (S.tab === "live") extra.activity = await api("GET", `/api/items/${encodeURIComponent(id)}/activity`);
    if (S.tab === "diff") extra.diff = (await api("GET", `/api/items/${encodeURIComponent(id)}/diff`)).diff;
    if (S.tab === "docs") {
      const latest = (it.history || []).filter((x) => x.artifact).slice(-1)[0];
      const name = (S.item && S.item.doc) || (latest && latest.artifact) || (it.files || []).slice(-1)[0];
      if (name) extra.doc = name, extra.docText = await api("GET", `/api/items/${encodeURIComponent(id)}/artifacts/${encodeURIComponent(name)}`);
    }
    if (S.open !== id) return;
    S.item = Object.assign({}, it, extra);
    drawItem();
  } catch (e) { if (!quiet) toast(e.message, true); }
}
async function showDoc(name) {
  S.item.doc = name;
  S.item.docText = await api("GET", `/api/items/${encodeURIComponent(S.item.id)}/artifacts/${encodeURIComponent(name)}`);
  drawItem();
}

function drawItem() {
  const it = S.item, d = $("#drawer");
  const acts = [];
  if (it.status === "waiting") acts.push(h("button", { class: "primary", onclick: () => act(() => api("POST", `/api/items/${it.id}/approve`, {}), "Approved") }, "Approve"), h("button", { onclick: () => reject(it) }, "Send back"));
  if (["failed", "canceled"].includes(it.status)) acts.push(h("button", { class: "primary", onclick: () => act(() => api("POST", `/api/items/${it.id}/retry`), "Back in the queue") }, "Retry"));
  if (active(it)) acts.push(h("button", { class: "danger", onclick: () => act(() => api("POST", `/api/items/${it.id}/cancel`), "Canceled") }, "Cancel"));
  if (it.change) acts.push(h("a", { class: "btn", href: it.change, target: "_blank", rel: "noreferrer" }, "Open the change ↗"));
  else if (it.branch && !active(it)) acts.push(h("button", { onclick: () => openChange(it) }, "Send to GitHub or GitLab"));
  const tab = (id, label, n) => h("button", { class: S.tab === id ? "on" : "", onclick: () => {
    S.tab = id;
    loadItem(it.id);
    if (id === "verification") refreshVerification(it);
  } }, label, n ? h("span", { class: "n" }, n) : null);
  let body;
  if (S.tab === "timeline") body = timeline(it);
  else if (S.tab === "docs") body = docsView(it);
  else if (S.tab === "diff") body = it.diff ? diffView(it.diff) : h("div", { class: "empty" }, it.branch ? "No changes on " + it.branch : "No code yet: the build station has not run.");
  else if (S.tab === "proof") body = proofView(it);
  else if (S.tab === "verification") body = itemVerificationView(it);
  else body = liveView(it.activity || []);
  d.replaceChildren(
    h("div", { class: "dhead" },
      h("div", { class: "top" }, h("div", {}, h("h2", {}, it.title), h("span", { class: "status" }, h("span", { class: "dot " + it.status }), `${it.status} at ${it.stage}`)),
        h("button", { class: "ghost", onclick: closeDrawer, "aria-label": "Close" }, icon("x", 16))),
      it.reason ? h("p", { class: "err" }, it.reason) : null,
      pips(it),
      h("div", { class: "kv" },
        h("span", {}, "Item"), h("code", {}, it.id),
        h("span", {}, "Cost"), h("span", {}, money(it.cost_usd)),
        h("span", {}, "From"), h("code", {}, (it.base || "").slice(0, 12)),
        it.branch ? [h("span", {}, "Code on"), h("code", {}, it.branch)] : null,
        it.issue ? [h("span", {}, "Issue"), h("a", { class: "wl", href: it.issue.url, target: "_blank", rel: "noreferrer" }, "#" + it.issue.number + " ↗")] : null,
        it.parent ? [h("span", {}, "Part of"), h("span", { class: "chips" }, itemLink(it.parent))] : null,
        (it.children || []).length ? [h("span", {}, "Split into"), h("span", { class: "chips" }, it.children.map(itemLink))] : null,
        (it.after || []).length ? [h("span", {}, "Waits on"), h("span", { class: "chips" }, it.after.map(itemLink))] : null,
        it.schedule ? [h("span", {}, "Added by"), h("span", {}, "schedule " + it.schedule)] : null,
        it.description ? [h("span", {}, "Brief"), h("span", { style: "white-space: pre-wrap" }, it.description)] : null),
      h("div", { class: "chips", style: "margin-top: 10px" }, acts, h("button", { class: "ghost", title: "This item's notes in .relay/vault", onclick: () => { closeDrawer(); openFile("vault", `items/${it.id}/${it.id}.md`); } }, "Open in vault")),
      h("div", { class: "tabs" }, tab("timeline", "Timeline", (it.history || []).length), tab("docs", "Documents", (it.files || []).length), tab("diff", "Diff"), (it.proof || []).length ? tab("proof", "Proof", it.proof.reduce((n, p) => n + p.files.length, 0)) : null, tab("verification", "Verification"), tab("live", "Live"))),
    h("div", { class: "dbody" }, body));
  d.hidden = false;
  if (S.tab === "live") { const t = d.querySelector(".term"); if (t) t.scrollTop = t.scrollHeight; }
}

// proofView shows what proof stations recorded: pictures inline, every
// other file as a link that opens its text. Files load through the API with
// the panel's token, then show from a blob URL.
function proofView(it) {
  const url = (p, f) => `/api/items/${encodeURIComponent(it.id)}/proof/${encodeURIComponent(p.stage + "-" + p.visit)}/${f.split("/").map(encodeURIComponent).join("/")}`;
  const load = async (el, path) => {
    try {
      const r = await fetch(path, { headers: token() ? { Authorization: "Bearer " + token() } : {} });
      if (!r.ok) throw new Error(r.statusText);
      el.src = URL.createObjectURL(await r.blob());
    } catch { el.replaceWith(h("span", { class: "muted" }, "could not load")); }
  };
  const openText = async (p, f) => { try { S.item.docText = await (await fetch(url(p, f), { headers: token() ? { Authorization: "Bearer " + token() } : {} })).text(); S.item.doc = f; S.tab = "docs"; drawItem(); } catch (e) { toast(e.message, true); } };
  return h("div", { class: "proof" }, it.proof.slice().reverse().map((p) =>
    h("section", {},
      h("h4", {}, `${p.stage} · visit ${p.visit}`, h("span", { class: "muted" }, " · " + since(p.time) + " ago")),
      (p.images || []).length ? h("div", { class: "shots" }, p.images.map((f) => { const img = h("img", { alt: f, loading: "lazy" }); load(img, url(p, f)); return h("figure", {}, img, h("figcaption", {}, f)); })) : null,
      h("ul", {}, p.files.filter((f) => !(p.images || []).includes(f)).map((f) => h("li", {}, h("button", { class: "linkish", onclick: () => openText(p, f) }, f)))))));
}

// itemLink opens another item from this one, with its status.
function itemLink(id) {
  const x = (S.state.items || []).find((i) => i.id === id);
  return h("span", { class: "chip", onclick: () => openItem(id) }, h("span", { class: "dot " + (x ? x.status : "canceled") }), x ? trunc(x.title, 36) : id);
}

function timeline(it) {
  if (!(it.history || []).length) return h("div", { class: "empty" }, "Waiting for its first station.");
  return h("ol", { class: "timeline" }, (it.history || []).slice().reverse().map((x) => h("li", { class: zero(x.ended) ? "open" : base(x.result) },
    h("div", { class: "s" }, x.stage, h("span", { class: "muted", style: "font-weight:400" }, "visit " + x.visit), x.harness ? h("span", { class: "tag k-agent" }, x.harness) : null),
    h("div", { class: "d" }, [zero(x.ended) ? (it.status === "waiting" ? "waiting for your decision" : "in progress") : x.result, x.agent, stepDur(x), x.cost_usd ? money(x.cost_usd) : null, x.tokens ? x.tokens.toLocaleString() + " tokens" : null].filter(Boolean).join(" · ")),
    x.summary ? h("div", { class: "sum" }, x.summary.replace(/^#+\s*/gm, "").replace(/\n{2,}/g, "\n")) : null,
    x.artifact ? h("button", { class: "small", style: "margin-top:6px", onclick: () => { S.tab = "docs"; S.item.doc = x.artifact; loadItem(it.id); } }, "Open " + x.artifact) : null)));
}

function docsView(it) {
  if (!(it.files || []).length) return h("div", { class: "empty" }, "No documents yet.");
  return h("div", {},
    h("div", { class: "chips", style: "margin-bottom: 14px" }, it.files.map((f) => h("span", { class: "chip" + (f === it.doc ? " on" : ""), onclick: () => showDoc(f) }, f))),
    it.docText != null ? markdown(it.docText) : null);
}

function liveView(lines) {
  if (!lines.length) return h("div", { class: "empty" }, "Nothing live right now. Steps appear here while a station works.");
  return h("div", { class: "term", style: "max-height: 70vh" }, lines.map((a) => h("div", { class: "ln" + (a.err ? " err" : "") },
    h("span", { class: "dim" }, clock(a.time)), h("span", { class: "dim" }, trunc(a.stage + (a.source ? " · " + a.source : ""), 28)), h("span", { class: "tx" }, a.text))),
    S.item && S.item.status === "running" ? h("span", { class: "cursor" }) : null);
}


// ---------- diff ----------
function diffView(text) {
  const files = [];
  let f = null;
  for (const l of text.split("\n")) {
    if (l.startsWith("diff --git")) { f = { name: l.replace(/^diff --git a\/(.*?) b\/.*$/, "$1"), lines: [], adds: 0, dels: 0 }; files.push(f); continue; }
    if (!f) continue;
    if (l.startsWith("+++ ") || l.startsWith("--- ") || l.startsWith("index ") || l.startsWith("new file") || l.startsWith("deleted file")) continue;
    f.lines.push(l);
    if (l.startsWith("+")) f.adds++; else if (l.startsWith("-")) f.dels++;
  }
  if (!files.length) return h("pre", { class: "cmd" }, text);
  const total = files.reduce((a, x) => [a[0] + x.adds, a[1] + x.dels], [0, 0]);
  return h("div", {},
    h("p", { class: "muted", style: "margin-top:0" }, `${files.length} file${files.length > 1 ? "s" : ""} changed · `, h("span", { style: "color: var(--ok)" }, `+${total[0]}`), " ", h("span", { style: "color: var(--bad)" }, `−${total[1]}`)),
    files.map((x) => {
      const rows = [];
      let a = 0, b = 0;
      for (const l of x.lines) {
        const m = l.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)/);
        if (m) { a = +m[1]; b = +m[2]; rows.push(h("tr", { class: "hunk" }, h("td", { colspan: 3 }, l))); continue; }
        if (l.startsWith("+")) rows.push(h("tr", { class: "add" }, h("td", { class: "ln" }, ""), h("td", { class: "ln" }, b++), h("td", { class: "c" }, l)));
        else if (l.startsWith("-")) rows.push(h("tr", { class: "del" }, h("td", { class: "ln" }, a++), h("td", { class: "ln" }, ""), h("td", { class: "c" }, l)));
        else if (l.startsWith("\\")) rows.push(h("tr", { class: "hunk" }, h("td", { colspan: 3 }, l)));
        else if (l !== "" || a) rows.push(h("tr", {}, h("td", { class: "ln" }, a++), h("td", { class: "ln" }, b++), h("td", { class: "c" }, l)));
      }
      const table = h("table", {}, h("tbody", {}, rows));
      return h("div", { class: "diff" },
        h("div", { class: "fh", onclick: () => { table.hidden = !table.hidden; } }, h("span", {}, x.name), h("span", {}, h("span", { class: "adds" }, "+" + x.adds), " ", h("span", { class: "dels" }, "−" + x.dels))),
        table);
    }));
}
