// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// relay control panel. No framework and no build step: the Go binary embeds
// these files, loaded in the order index.html lists them. This one is the
// core: state, DOM and API helpers, the live event stream, the shell (rail,
// pages, painting) and dialogs; the page files build on it. Item, document
// and diff text is only ever inserted as text.
"use strict";

const seen = new Set(); // feed lines already drawn once, so only new ones animate
const fresh = (key) => { if (seen.has(key)) return ""; seen.add(key); return " new"; };
const S = {
  state: null, view: "line", err: "",
  open: null, tab: "timeline", item: null,       // the item drawer
  feed: [], last: {},                            // live activity across items; latest line per item
  hw: null, draft: null,
  cons: [], con: null, conData: null,            // console sessions
  team: { enabled: false, msgs: [], claims: {}, roster: [], last: 0, draft: "" }, feedTab: "activity", // the floor's team channel
};


// ---------- helpers ----------
const SVGNS = "http://www.w3.org/2000/svg";
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "value") el.value = v;
    else if (k === "style") el.style.cssText = v; // CSSOM: allowed by the CSP, a style attribute is not
    else el.setAttribute(k, v === true ? "" : v);
  }
  return add(el, ...kids);
}
function add(el, ...kids) {
  for (const c of kids.flat(3)) if (c != null && c !== false) el.append(c.nodeType ? c : document.createTextNode(String(c)));
  return el;
}
function s(tag, attrs, ...kids) {
  const el = document.createElementNS(SVGNS, tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null) continue;
    if (k === "style") el.style.cssText = v; else el.setAttribute(k, v);
  }
  for (const c of kids.flat()) if (c != null) el.append(c.nodeType ? c : document.createTextNode(String(c)));
  return el;
}
// icon draws one of the fixed icons below; the paths are constants.
const ICONS = {
  line: "M3 6h18M3 12h18M3 18h18M7 4v4M13 10v4M17 16v4",
  console: "M4 5h16v14H4zM7 9l3 3-3 3M12 15h5",
  blueprint: "M4 6h5v5H4zM15 6h5v5h-5zM9.5 17h5v5h-5zM6.5 11v3h11v-3M12 14v3",
  models: "M12 3l8 4.5v9L12 21l-8-4.5v-9zM12 12l8-4.5M12 12v9M12 12L4 7.5",
  stats: "M4 20V10M10 20V4M16 20v-7M22 20H2",
  files: "M4 4h6l2 2h8v14H4zM4 9h16",
  graph: "M6 6m-2.5 0a2.5 2.5 0 1 0 5 0a2.5 2.5 0 1 0-5 0M18 8m-2.5 0a2.5 2.5 0 1 0 5 0a2.5 2.5 0 1 0-5 0M10 18m-2.5 0a2.5 2.5 0 1 0 5 0a2.5 2.5 0 1 0-5 0M8.3 7l7.3.8M7 8.3l2.2 7.4M16.4 10l-4.6 6",
  search: "M11 11m-7 0a7 7 0 1 0 14 0a7 7 0 1 0-14 0M21 21l-5-5",
  tag: "M3 12V4h8l10 10-8 8zM7.5 7.5h.01", star: "M12 3l2.8 5.7 6.2.9-4.5 4.4 1 6.2L12 17.3 6.5 20.2l1-6.2L3 9.6l6.2-.9z",
  panel: "M4 4h16v16H4zM9 4v16", panelr: "M4 4h16v16H4zM15 4v16",
  skills: "M4 5.5A2.500 2.500 0 0 1 6.500 3H20v15H6.500A2.500 2.500 0 0 0 4 20.500zM4 20.500A1.500 1.500 0 0 0 5.500 22H20M9 7.500h7M9 11.500h5",
  workflows: "M12 12m-9 0a9 9 0 1 0 18 0a9 9 0 1 0-18 0M8.500 12.200l2.500 2.500 4.800-5.200",
  repo: "M6 5m-2.500 0a2.500 2.500 0 1 0 5 0a2.500 2.500 0 1 0-5 0M6 19m-2.500 0a2.500 2.500 0 1 0 5 0a2.500 2.500 0 1 0-5 0M18 8m-2.500 0a2.500 2.500 0 1 0 5 0a2.500 2.500 0 1 0-5 0M6 7.500v9M18 10.500c0 4-6 3-11 6.500",
  theme: "M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18M12 3a13 13 0 0 1 0 18",
  plus: "M12 5v14M5 12h14", x: "M6 6l12 12M18 6L6 18", copy: "M8 8h11v11H8zM5 16V5h11",
};
function icon(name, size) {
  return s("svg", { viewBox: "0 0 24 24", width: size || 20, height: size || 20, fill: "none", stroke: "currentColor", "stroke-width": "1.8", "stroke-linecap": "round", "stroke-linejoin": "round" }, s("path", { d: ICONS[name] }));
}
const $ = (q) => document.querySelector(q);
const token = () => sessionStorage.getItem("relay-token") || "";
async function api(method, path, body) {
  const opt = { method, headers: {} };
  if (token()) opt.headers.Authorization = "Bearer " + token();
  if (method !== "GET") opt.headers["Content-Type"] = "application/json";
  if (body !== undefined) opt.body = JSON.stringify(body);
  const r = await fetch(path, opt);
  if (r.status === 401) { askToken(); throw new Error("a token is required"); }
  const data = (r.headers.get("Content-Type") || "").includes("json") ? await r.json() : await r.text();
  if (!r.ok) throw new Error((data && data.error) || r.statusText);
  return data;
}
// ---------- copy buttons and outside links ----------
// Every command line and code block gets a Copy button. In the desktop app
// the page sits in a frame that can neither reach the clipboard nor open
// the browser, so relay does both for it.
const COPYABLE = "pre.cmd, pre.md-code, .wfci pre";
async function copyText(text) {
  if (S.state?.desktop) { await api("POST", "/api/clipboard", { text }); return; }
  try { await navigator.clipboard.writeText(text); return; } catch { /* try the old way */ }
  const ta = h("textarea", { style: "position:fixed;opacity:0" });
  ta.value = text; document.body.append(ta); ta.select();
  const ok = document.execCommand("copy"); ta.remove();
  if (!ok) throw new Error("the browser would not copy; select the text instead");
}
function addCopyButtons(root) {
  for (const pre of root.querySelectorAll ? root.querySelectorAll(COPYABLE) : []) {
    if (pre.parentElement?.classList.contains("copywrap")) continue;
    const wrap = h("div", { class: "copywrap" });
    pre.replaceWith(wrap);
    const btn = h("button", { class: "small copybtn", type: "button", title: "Copy" }, "Copy");
    btn.onclick = async (e) => {
      e.stopPropagation();
      const text = (pre.querySelector("code") || pre).innerText.replace(/\n$/, "");
      try { await copyText(text); btn.textContent = "Copied"; setTimeout(() => { btn.textContent = "Copy"; }, 1500); } catch (err) { toast(err.message, true); }
    };
    wrap.append(pre, btn);
  }
}
// Where the pointer is, so the activity list can hold still under it.
document.addEventListener("mousemove", (e) => {
  const was = S.ptr; S.ptr = [e.clientX, e.clientY];
  const ol = document.querySelector(".feed ol");
  if (!ol) return;
  const r = ol.getBoundingClientRect(), inside = (p) => p && p[0] >= r.left && p[0] <= r.right && p[1] >= r.top && p[1] <= r.bottom;
  if (inside(S.ptr) && !inside(was) && !S.feedFrozen) { S.feedFrozen = S.feed.slice(); if (S.view === "line") paint(); } // entered: hold still
  else if (inside(was) && !inside(S.ptr) && S.feedFrozen) { S.feedFrozen = null; if (S.view === "line") paint(); } // left: catch up
});
document.documentElement.addEventListener("mouseleave", () => { S.ptr = null; if (S.feedFrozen) { S.feedFrozen = null; if (S.view === "line") paint(); } });
new MutationObserver((changes) => { for (const c of changes) for (const n of c.addedNodes) if (n.nodeType === 1) addCopyButtons(n.matches?.(COPYABLE) ? n.parentElement || n : n); })
  .observe(document.documentElement, { childList: true, subtree: true });
document.addEventListener("click", (e) => {
  const a = e.target.closest?.("a[href]");
  if (!a || !S.state?.desktop || !/^https?:\/\//.test(a.href) || a.origin === location.origin) return;
  e.preventDefault();
  api("POST", "/api/open", { url: a.href }).then(() => toast("Opened in your browser")).catch((err) => toast(err.message, true));
});

function toast(msg, err) {
  const t = $("#toast");
  t.textContent = msg; t.className = "toast" + (err ? " err" : ""); t.hidden = false;
  clearTimeout(toast.t); toast.t = setTimeout(() => (t.hidden = true), err ? 6000 : 2400);
}
async function act(fn, ok) {
  try { const r = await fn(); if (ok) toast(ok); await refresh(); return r; } catch (e) { toast(e.message, true); }
}
const money = (v) => (v ? "$" + v.toFixed(v < 1 ? 3 : 2) : "$0");
function dur(ns) {
  const t = Math.max(0, Math.round(ns / 1e9));
  if (t < 60) return t + "s";
  if (t < 3600) return Math.floor(t / 60) + "m " + (t % 60) + "s";
  return Math.floor(t / 3600) + "h " + Math.floor((t % 3600) / 60) + "m";
}
const zero = (t) => !t || t.startsWith("0001");
const since = (t) => dur((Date.now() - new Date(t)) * 1e6);
const stepDur = (st) => dur(((zero(st.ended) ? new Date() : new Date(st.ended)) - new Date(st.started)) * 1e6);
const pct = (x) => Math.round(x * 100) + "%";
const clock = (t) => new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
const trunc = (x, n) => { x = x || ""; return x.length > n ? x.slice(0, n - 1) + "…" : x; };
const active = (i) => ["queued", "running", "waiting"].includes(i.status);
const base = (r) => (r || "").replace("-retried", "");


// ---------- data ----------
async function refresh() {
  try { S.state = await api("GET", "/api/state"); S.err = ""; } catch (e) { S.err = e.message; }
  render();
}
let pending = null;
function later(fn, ms) { clearTimeout(later[fn.name]); later[fn.name] = setTimeout(fn, ms || 150); }

async function stream() {
  for (;;) {
    try {
      const r = await fetch("/api/events", { headers: token() ? { Authorization: "Bearer " + token() } : {} });
      if (!r.ok) throw new Error(r.statusText);
      const rd = r.body.getReader(); const dec = new TextDecoder(); let buf = "";
      for (;;) {
        const { value, done } = await rd.read();
        if (done) break;
        buf += dec.decode(value, { stream: true });
        let i;
        while ((i = buf.indexOf("\n\n")) >= 0) {
          const chunk = buf.slice(0, i); buf = buf.slice(i + 2);
          if (chunk.startsWith("data:")) onEvent(JSON.parse(chunk.slice(5)));
        }
      }
    } catch (_) { /* reconnect */ }
    await new Promise((r) => setTimeout(r, 2000));
  }
}

function onEvent(e) {
  if (e.kind === "activity") {
    const a = { time: e.time, item: e.item, stage: e.stage, text: e.detail, err: /^(fail|error)|!!|FAIL/.test(e.detail || "") };
    S.last[e.item] = a;
    S.feed.unshift(a); S.feed.length = Math.min(S.feed.length, 120);
    if (S.view === "line") later(function liveLine() { if (S.view === "line") paint(); }, 200);
    if (S.open === e.item && S.tab === "live") later(function liveItem() { loadItem(S.open, true); }, 300);
    return;
  }
  if (e.kind === "console") {
    later(function cons() { loadConsoles(); if (S.con === e.item) loadConsole(e.item); }, 120);
    return;
  }
  if (["stage", "status", "created", "lesson"].includes(e.kind)) { delete X.files.vault; delete X.notes.vault; if (X.graph.kind === "line" || X.graph.root === "vault") X.graph.stale = true; }
  later(function ref() { refresh(); if (S.open) loadItem(S.open, true); }, 150);
}


// ---------- shell ----------
// The rail in three groups: do the work, look at it, set the line up.
const NAV = [
  [["line", "Line"], ["console", "Console"], ["repo", "Repo"]],
  [["files", "Files"], ["graph", "Graph"], ["stats", "Stats"]],
  [["blueprint", "Blueprint"], ["workflows", "Workflows"], ["skills", "Skills"], ["models", "Models"]],
];
const VIEWS = NAV.flat();
function go(v) {
  if (S.view === "graph" && v !== "graph" && X.graph.view) { saveGraph(); X.graph.view.stop(); X.graph.view = null; }
  if (v !== "files" && X.local) { X.local.stop(); X.local = null; }
  S.view = v; if (v !== "blueprint") { S.draft = null; S.edit = null; } if (v === "console") loadConsoles();
  if (v === "stats") loadLessons();
  if (v === "skills") loadSkills();
  if (v === "repo") loadRepo();
  if (v === "workflows") loadWorkflows();
  $("#view").dataset.view = ""; render();
}

function renderShell() {
  const st = S.state;
  const waiting = st ? st.items.filter((i) => i.status === "waiting").length : 0;
  $("#nav").replaceChildren(...NAV.flatMap((group) => group.map(([id, label], i) => h("button", { class: "navbtn" + (S.view === id ? " on" : "") + (i ? "" : " first"), onclick: () => go(id), title: label },
    icon(id), label, id === "line" && waiting ? h("span", { class: "badge" }, waiting) : null))));
  add($("#nav"), h("button", { class: "navbtn cmdk", onclick: () => palette("commands"), title: "Command palette (⌘K)" }, icon("search"), "⌘K"));
  add($("#nav"), h("button", { class: "navbtn", onclick: () => palette("themes"), title: "Change the theme" }, icon("theme"), "Theme"));
  add($("#nav"), h("button", { class: "navbtn", onclick: showStartGuide, title: "Relay walkthrough" },
    h("span", { class: "guide-rail-icon", "aria-hidden": "true" }, "?"), "Start here"));
  const lamp = $("#lamp");
  if (!st) { lamp.replaceChildren(h("div", { class: "bulb" }), S.err ? "offline" : "…"); return; }
  const running = st.items.filter((i) => i.status === "running").length;
  lamp.className = "lamp" + (st.stopped ? " stopped" : running ? "" : " idle");
  lamp.title = st.stopped ? "Line stopped: click to start" : "Line running: click to stop";
  lamp.replaceChildren(h("div", { class: "bulb" }), st.stopped ? "stopped" : running ? running + " at work" : st.held ? "budget spent" : "idle");
  lamp.onclick = () => act(() => api("POST", st.stopped ? "/api/line/start" : "/api/line/stop"), st.stopped ? "Line started" : "Line stopped");
  const andon = $("#andon");
  andon.hidden = !st.stopped && !st.held;
  if (st.stopped) andon.replaceChildren(h("strong", {}, "Line stopped."), h("span", {}, st.why || ""), h("button", { onclick: () => act(() => api("POST", "/api/line/start"), "Line started") }, "Start the line"));
  else if (st.held) andon.replaceChildren(h("strong", {}, "Daily budget spent."), h("span", {}, st.held));
}

function bar(title, sub, ...actions) {
  $("#bar").replaceChildren();
  add($("#bar"), h("div", {}, h("h1", {}, title), sub ? h("div", { class: "sub" }, sub) : null), h("div", { class: "grow" }), actions);
}

function render() {
  renderShell();
  const v = $("#view");
  if (!S.state) { bar("relay"); v.replaceChildren(h("p", { class: "muted" }, S.err ? "Cannot reach relay: " + S.err : "Loading…")); return; }
  if (S.view === "blueprint" && v.dataset.view === "blueprint" && S.draft) { lightFlow(); return; } // keep a form being typed
  if (S.view === "graph" && v.dataset.view === "graph" && X.graph.data) { liveGraph(); return; }
  if ((S.view === "graph" || S.view === "files") && v.dataset.view === S.view) return; // these refresh on their own
  if (["skills", "repo", "workflows"].includes(S.view) && v.dataset.view === S.view) return; // these load their own data
  if (S.view === "models" && v.dataset.view === "models" && v.contains(document.activeElement) && document.activeElement.tagName !== "BUTTON") return;
  if (S.view === "console" && v.dataset.view === "console" && v.contains(document.activeElement) && document.activeElement.tagName === "TEXTAREA") { paintConsoleRight(); return; }
  paint();
}
// moreBelow shows a fade and an arrow while a page continues past the window,
// so a long page never looks cut off.
function moreBelow() {
  const v = $("#view");
  $(".main").classList.toggle("more", v.scrollHeight - v.clientHeight - v.scrollTop > 24);
}
function paint() {
  if (!S.state) return; // render() shows "Loading…" until the first state arrives
  const v = $("#view");
  v.dataset.view = S.view;
  const views = { line: viewLine, console: viewConsole, files: viewFiles, graph: viewGraph, blueprint: viewBlueprint, models: viewModels, skills: viewSkills, repo: viewRepo, workflows: viewWorkflows, stats: viewStats };
  // A redraw must not move what someone is reading: keep the page's place,
  // the board's, and the activity list's (unless it is at the newest line).
  // Lists you pick from (skills, issues) keep their exact place, so picking
  // an item does not jump the list.
  const keep = v.scrollTop, inner = [".board"], at = inner.map((q) => { const el = v.querySelector(q); return el && [el.scrollLeft, el.scrollTop, el.scrollHeight]; });
  // The activity list is newest first and capped, so a new event can add a
  // row at the top and drop one at the bottom. Hold the row being read in
  // place rather than the scroll offset; at the top, stay at the top.
  const hover = (() => { const el = v.querySelector(".feed ol"); if (!el || !S.ptr) return false; const r = el.getBoundingClientRect(); return S.ptr[0] >= r.left && S.ptr[0] <= r.right && S.ptr[1] >= r.top && S.ptr[1] <= r.bottom; })();
  if (!hover) S.feedFrozen = null; // the pointer-move handler starts a pause; a redraw only ends one
  const feedAnchor = (() => {
    const ol = v.querySelector(".feed ol");
    if (!ol || ol.scrollTop <= 4) return null;
    const row = [...ol.children].find((li) => li.offsetTop + li.offsetHeight > ol.scrollTop);
    return row && { k: row.dataset.k, off: row.offsetTop - ol.scrollTop, top: ol.scrollTop };
  })();
  const lists = [".sklist ul", ".rissues ul"], still = lists.map((q) => { const el = v.querySelector(q); return el ? el.scrollTop : null; });
  v.replaceChildren(views[S.view]());
  v.scrollTop = keep;
  inner.forEach((q, i) => {
    const el = at[i] && v.querySelector(q);
    if (el) { el.scrollLeft = at[i][0]; if (at[i][1] > 4) el.scrollTop = at[i][1] + el.scrollHeight - at[i][2]; }
  });
  lists.forEach((q, i) => { const el = still[i] !== null && v.querySelector(q); if (el) el.scrollTop = still[i]; });
  const ol = feedAnchor && v.querySelector(".feed ol");
  if (ol) {
    const row = [...ol.children].find((li) => li.dataset.k === feedAnchor.k);
    ol.scrollTop = row ? row.offsetTop - feedAnchor.off : feedAnchor.top;
    for (const li of ol.querySelectorAll("li.new")) li.classList.remove("new"); // no slide-in for rows above where you are reading
  }
  moreBelow();
}


function modal(title, body, okText, onOk) {
  const m = $("#modal"), err = h("div", { class: "err" });
  const close = () => { m.hidden = true; m.replaceChildren(); };
  const ok = async () => { try { await onOk(); close(); } catch (e) { err.textContent = e.message; } };
  m.replaceChildren(h("div", { class: "box" }, h("h2", {}, title), ...body, err,
    h("div", { class: "btns" }, h("button", { class: "ghost", onclick: close }, "Cancel"), h("button", { class: "primary", onclick: ok }, okText))));
  m.hidden = false;
  m.onclick = (e) => { if (e.target === m) close(); };
  m.onkeydown = (e) => { if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) ok(); };
}
