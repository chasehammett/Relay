// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The Line page: stations with their items, the floor activity feed, the
// team channel, and adding and rejecting items.
"use strict";

// ---------- line ----------
function who(stage) {
  if ((stage.panel || []).length) return "panel: " + stage.panel.join(", ") + " (" + (stage.quorum || "all") + ")";
  const list = [stage.agent, ...(stage.cascade || [])].filter(Boolean);
  if (stage.kind === "relay" && !list.length) return "roles.worker";
  if (stage.kind === "gate") return stage.test_proof ? "offline proof · " + stage.test_proof.test : "$ " + stage.run;
  if (stage.kind === "human") return stage.on_timeout ? `you, else ${stage.on_timeout} after ${stage.timeout_minutes} min` : "you";
  if (stage.kind === "publish") return stage.merge ? "CI, then merge" : "CI, then you merge";
  return list.join(" → ");
}

function viewLine() {
  const st = S.state, bp = st.factory, stats = st.stats;
  const waiting = st.items.filter((i) => i.status === "waiting");
  const running = st.items.filter((i) => i.status === "running");
  const today = st.items.filter((i) => i.status === "done" && new Date(i.updated).toDateString() === new Date().toDateString());
  bar("Line", `${bp.stages.length} stations · ${st.config_path}`,
    h("button", { class: "ghost", onclick: showStartGuide }, "Start here"),
    h("button", { onclick: openOrchestrator }, "Orchestrator"),
    h("span", { class: "muted", style: "font-size:12px" }, h("kbd", {}, "N"), " new item"),
    h("button", { class: "primary", onclick: newItem }, "New work item"));
  const kpi = (v, l, c, alert) => h("div", { class: "panel kpi" + (alert ? " alert" : ""), style: `--c: var(${c})` }, h("div", { class: "v" }, v), h("div", { class: "l" }, l));
  // The page is redrawn every second while agents work. Starting every
  // animation this far in keeps them running instead of restarting.
  const wrap = h("div", { class: "linepage", style: `--sync: -${(performance.now() / 1000 % 24).toFixed(2)}s` },
    h("div", { class: "kpis" },
      kpi(running.length, "at work now", "--run"),
      kpi(waiting.length, "waiting for you", "--wait", waiting.length > 0),
      kpi(st.items.filter((i) => i.status === "queued").length, "queued", "--muted"),
      kpi(today.length, "shipped today", "--ok"),
      kpi(stats.done ? pct(stats.first_pass_rate) : "–", "done with no rework", "--accent"),
      kpi(money(stats.total_cost_usd), "metered spend", "--gate")));
  const due = (st.schedules || []).filter((x) => x.next);
  if (due.length) add(wrap, h("div", { class: "inbox sched" }, h("strong", {}, "Scheduled"),
    due.map((x) => h("span", { class: "chip", title: x.description || "" }, "⟳ ", trunc(x.title, 32), h("span", { class: "muted" }, " · " + new Date(x.next).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" }))))));
  if (waiting.length) add(wrap, h("div", { class: "inbox" }, h("strong", {}, `${waiting.length === 1 ? "1 item needs" : waiting.length + " items need"} your decision`),
    waiting.map((i) => h("span", { class: "chip", onclick: () => openItem(i.id) }, h("span", { class: "dot waiting" }), `${trunc(i.title, 40)} · ${i.stage}`))));
  if (!st.items.length) {
    add(wrap, h("div", { class: "panel section" }, h("h2", {}, "The line is ready"),
      h("p", { class: "muted" }, "Give Relay a brief and watch it move through your stations. Try Console if you want to work with just one agent."),
      h("div", { class: "chips" }, h("button", { class: "primary", onclick: newItem }, "New work item"),
        h("button", { onclick: () => go("console") }, "Try one agent"))));
  }
  const board = h("div", { class: "board" });
  const byStage = Object.fromEntries(stats.stages.map((x) => [x.stage, x]));
  for (const stage of bp.stages) {
    const items = st.items.filter((i) => i.stage === stage.name && active(i));
    const busy = items.filter((i) => i.status === "running").length;
    const wip = stage.wip || bp.wip || 2;
    const ss = byStage[stage.name] || {};
    add(board, h("section", { class: "col" + (items.length ? "" : " idle") + (busy ? " busy" : "") + landed(stage.name, items) },
      h("div", { class: "colhead" },
        h("div", { class: "name" }, h("span", {}, stage.name), h("span", { class: "tag k-" + stage.kind }, KIND_NAME[stage.kind])),
        h("div", { class: "who", title: who(stage) }, who(stage)),
        stage.kind === "human" ? null : h("div", { class: "meter" + (busy >= wip ? " full" : ""), title: `${busy} of ${wip} slots in use` }, Array.from({ length: wip }, (_, k) => h("i", { class: k < busy ? "on" : "" }))),
        ss.visits ? h("div", { class: "colstats" }, h("span", {}, `pass ${pct(ss.pass_rate)}`), h("span", {}, `${dur(ss.avg_ns)} avg`), ss.sent_back ? h("span", { class: "rework" }, `↩ ${ss.sent_back}`) : null) : null),
      h("div", { class: "cards" }, items.length ? items.map(card) : h("div", { class: "empty" }, "clear"))));
  }
  const done = st.items.filter((i) => i.status === "done");
  const stopped = st.items.filter((i) => ["failed", "canceled"].includes(i.status));
  add(board, h("section", { class: "col end" },
    h("div", { class: "colhead" }, h("div", { class: "name" }, "Finished",
      h("span", { class: "chips" }, h("span", { class: "tag", style: "color: var(--ok)" }, done.length + " shipped"), stopped.length ? h("span", { class: "tag", style: "color: var(--bad)" }, stopped.length + " stopped") : null))),
    h("div", { class: "cards" }, done.length || stopped.length ? [...stopped, ...done].slice(0, 50).map(card) : h("div", { class: "empty" }, "nothing yet"))));
  add(wrap, h("div", { class: "floor" }, board, feedPanel()));
  return wrap;
}

function feedPanel() {
  const titles = Object.fromEntries((S.state.items || []).map((i) => [i.id, i.title]));
  const tab = S.team.enabled ? S.feedTab : "activity";
  const tabs = S.team.enabled
    ? h("div", { class: "ftabs", role: "tablist" },
      h("button", { role: "tab", class: tab === "activity" ? "on" : "", "aria-selected": String(tab === "activity"), onclick: () => { S.feedTab = "activity"; paint(); } }, "Floor activity"),
      h("button", { role: "tab", class: tab === "team" ? "on" : "", "aria-selected": String(tab === "team"), onclick: () => { S.feedTab = "team"; paint(); } }, "Team", S.team.msgs.length ? h("span", { class: "n" }, S.team.msgs.length) : null))
    : h("h3", {}, "Floor activity");
  if (tab === "team") return teamPanel(tabs);
  // While the pointer is over the list it holds still: new events wait,
  // counted, until the pointer leaves.
  const shown = S.feedFrozen || S.feed, waiting = S.feedFrozen ? S.feed.indexOf(S.feedFrozen[0]) : 0;
  const live = h("span", { class: "live", title: S.feedFrozen ? "Paused while the pointer is over the list; move it away to catch up" : "" },
    h("span", { class: "dot " + (S.feedFrozen ? "waiting" : "done") }), S.feedFrozen ? "paused" + (waiting > 0 ? " · " + waiting + " new" : "") : "live");
  return h("div", { class: "panel feed" },
    h("div", { class: "fh" }, tabs, live),
    shown.length ? h("ol", {}, shown.slice(0, 80).map((a) => h("li", { title: a.text, "data-k": a.time + "|" + a.item + "|" + a.text.slice(0, 60), class: (a.err ? "err" : "") + fresh("f" + a.time + a.item + a.text), onclick: () => openItem(a.item, "live") },
      h("div", { class: "w" }, h("span", {}, clock(a.time)), h("span", {}, "·"), h("span", {}, trunc(titles[a.item] || a.item, 26)), a.stage ? h("span", {}, "· " + a.stage) : null),
      h("div", { class: "x" }, a.text))))
      : h("div", { class: "empty", style: "margin: 14px" }, "Tool calls, gates and merges from every station show up here as they happen."));
}

// teamPanel is the floor's team channel: what the agents tell each other
// while they work, and a box for you to tell them something.
function teamPanel(tabs) {
  const held = Object.entries(S.team.claims || {});
  const send = async () => {
    const text = S.team.draft.trim();
    if (!text) return;
    try { await api("POST", "/api/team", { text }); S.team.draft = ""; await loadTeam(); paint(); } catch (e) { toast(e.message, true); }
  };
  return h("div", { class: "panel feed team" },
    h("div", { class: "fh" }, tabs, h("span", { class: "live", title: held.map(([f, w]) => `${w}: ${f}`).join("\n") || "no files claimed" }, h("span", { class: "dot done" }), held.length ? `${held.length} file${held.length === 1 ? "" : "s"} claimed` : "live")),
    S.team.msgs.length ? h("ol", {}, S.team.msgs.slice().reverse().slice(0, 120).map((m) => h("li", { class: "k-" + m.kind + fresh("t" + m.id) },
      h("div", { class: "w" }, h("span", {}, clock(m.at)), h("b", { title: seatOf(m.from).role || m.from }, mate(m.from)), m.to ? h("span", { title: seatOf(m.to).role || m.to }, "→ " + mate(m.to)) : null, h("span", { class: "tag" }, m.kind),
        itemOf(m.from) ? h("button", { class: "linkish muted", onclick: () => openItem(itemOf(m.from)) }, trunc(titleOf(itemOf(m.from)), 24)) : null),
      h("div", { class: "x" }, m.text || "", m.files && m.files.length ? h("span", { class: "files" }, " · " + m.files.join(", ")) : null))))
      : h("div", { class: "empty", style: "margin: 14px" }, "Agents post plans, notes, questions and blockers here while they work together."),
    h("form", { class: "say", onsubmit: (e) => { e.preventDefault(); send(); } },
      h("input", { "aria-label": "Message every agent on the floor", placeholder: "Tell the agents something…", value: S.team.draft, maxlength: "2000", oninput: (e) => { S.team.draft = e.target.value; } }),
      h("button", { class: "btn", type: "submit" }, "Send")));
}

// A run's agents are named item/task on the floor channel; show the task,
// and link the item.
// Every agent has a unique name on the channel; the roster says what each
// one works on: "f-12/t2" (a build's task) or "review#f-12" (a station).
const seatOf = (name) => ((S.team.roster || []).find((r) => r.name === name) || {});
const mate = (name) => name || "";
const itemOf = (name) => {
  const seat = seatOf(name).seat || "";
  const id = seat.includes("#") ? seat.split("#")[1] : seat.split("/")[0];
  return id && S.state && S.state.items.some((x) => x.id === id) ? id : "";
};
const titleOf = (id) => ((S.state && S.state.items.find((x) => x.id === id)) || {}).title || id;

async function loadTeam() {
  try {
    const r = await api("GET", "/api/team?since=" + S.team.last);
    S.team.enabled = r.enabled; S.team.claims = r.claims || {}; S.team.roster = r.roster || [];
    for (const m of r.messages) { S.team.msgs.push(m); S.team.last = Math.max(S.team.last, m.id); }
    if (S.team.msgs.length > 400) S.team.msgs = S.team.msgs.slice(-400);
    return r.messages.length;
  } catch { return 0; }
}

function pips(it) {
  const names = S.state.factory.stages.map((x) => x.name);
  const at = names.indexOf(it.stage);
  return h("div", { class: "pips" }, names.map((_, k) => {
    let c = "";
    if (it.status === "done" || k < at) c = "done";
    else if (k === at) c = it.status === "running" ? "now" : it.status === "waiting" ? "wait" : ["failed", "canceled"].includes(it.status) ? "bad" : "";
    return h("i", { class: c });
  }));
}

// landed marks a station for a moment after an item arrives, so the handoff
// shows on the line.
const lands = { at: null, when: {} };
function landed(stage, items) {
  const t = performance.now(), first = !lands.at;
  if (first) lands.at = new Map(S.state.items.map((i) => [i.id, i.stage]));
  for (const i of items) if (lands.at.get(i.id) !== stage) { lands.at.set(i.id, stage); lands.when[stage] = t; }
  return t - (lands.when[stage] || -1e9) < 1600 ? " landed" : "";
}
function card(it) {
  const hist = it.history || []; // a queued item has none yet
  const reworks = hist.filter((x) => ["fail", "rejected"].includes(base(x.result))).length;
  const last = hist[hist.length - 1];
  const live = S.last[it.id];
  const c = h("div", { class: "card " + it.status, onclick: () => openItem(it.id) },
    h("div", { class: "t" }, it.title),
    h("div", { class: "m" },
      h("span", { class: "status" }, h("span", { class: "dot " + it.status }),
        it.status === "running" && last ? `${last.agent || "working"} · ${stepDur(last)}` : it.status === "waiting" ? "needs your decision" : it.status),
      reworks ? h("span", { class: "rework", title: "sent back for rework" }, `↩ ${reworks}`) : null,
      it.cost_usd ? h("span", {}, money(it.cost_usd)) : null,
      !active(it) ? h("span", {}, since(it.updated) + " ago") : null),
    it.status === "running" && live && live.stage === it.stage ? h("div", { class: "tick" + (live.err ? " err" : ""), title: live.text }, "› " + live.text) : null,
    it.status === "failed" ? h("div", { class: "m err" }, trunc(it.reason, 90)) : null,
    links(it),
    pips(it));
  if (it.status === "waiting") {
    add(c, h("div", { class: "acts" },
      h("button", { class: "small primary", onclick: (e) => { e.stopPropagation(); act(() => api("POST", `/api/items/${it.id}/approve`, {}), "Approved"); } }, "Approve"),
      h("button", { class: "small", onclick: (e) => { e.stopPropagation(); reject(it); } }, "Send back")));
  }
  return c;
}

// links shows how an item relates to others: the stories a split made, what
// it waits on, and the schedule that added it.
function links(it) {
  const byID = Object.fromEntries((S.state.items || []).map((i) => [i.id, i]));
  const waits = it.status === "queued" ? (it.after || []).filter((id) => byID[id] && byID[id].status !== "done") : [];
  const parts = [];
  if ((it.children || []).length) parts.push(h("span", { class: "tag k-split", title: "split into stories" }, `split into ${it.children.length}`));
  if (waits.length) parts.push(h("span", { class: "tag k-human", title: waits.map((id) => byID[id].title).join(", ") }, `waits on ${waits.length === 1 ? trunc(byID[waits[0]].title, 26) : waits.length + " items"}`));
  if (it.parent && byID[it.parent]) parts.push(h("span", { class: "tag", title: "part of " + byID[it.parent].title }, "part of " + trunc(byID[it.parent].title, 22)));
  if (it.schedule) parts.push(h("span", { class: "tag k-gate", title: "added by a schedule" }, "⟳ " + it.schedule));
  return parts.length ? h("div", { class: "m links" }, parts) : null;
}

function reject(it) {
  const note = h("textarea", { placeholder: "What has to change? This becomes the rework feedback." });
  modal("Send back: " + it.title, [h("div", { class: "row" }, note)], "Send back", async () => {
    await api("POST", `/api/items/${it.id}/reject`, { note: note.value }); toast("Sent back"); refresh();
  });
  note.focus();
}

function newItem() {
  const title = h("input", { placeholder: "Add rate limiting to the public API" });
  const desc = h("textarea", { placeholder: "What and why. Acceptance criteria help every station." });
  modal("New work item", [
    h("div", { class: "row" }, h("label", {}, "Title"), title),
    h("div", { class: "row" }, h("label", {}, "Description"), desc),
    h("p", { class: "hint" }, "It starts at the first station, from the repository's current commit. ⌘/Ctrl+Enter adds it.")],
    "Add to the line", async () => {
      if (!title.value.trim()) throw new Error("A title is required");
      await api("POST", "/api/items", { title: title.value, description: desc.value }); toast("Queued"); refresh();
    });
  title.focus();
}
