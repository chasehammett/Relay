// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The Blueprint page: station order, failure routes and schedules.
"use strict";

// ---------- blueprint ----------
// KIND_NAME is what the panel calls each kind of station in relay.json.
const KIND_NAME = { agent: "agent", split: "split", relay: "build", gate: "check", human: "approval", publish: "publish" };
const KIND_COLOR = { agent: "--run", split: "--accent2", relay: "--accent", gate: "--gate", human: "--human", publish: "--flare" };
function flowDiagram(bp) {
  const W = 150, H = 58, G = 40, top = 64, n = bp.stages.length;
  const width = n * W + (n - 1) * G + 20, height = top + H + 24;
  const svg = s("svg", { width: "100%", viewBox: `0 0 ${width} ${height}`, style: `max-width: ${width}px` },
    s("defs", {}, s("marker", { id: "ah", viewBox: "0 0 10 10", refX: "9", refY: "5", markerWidth: "7", markerHeight: "7", orient: "auto-start-reverse" },
      s("path", { d: "M0 0L10 5L0 10z", fill: "var(--muted)" })),
      s("marker", { id: "ahr", viewBox: "0 0 10 10", refX: "9", refY: "5", markerWidth: "7", markerHeight: "7", orient: "auto-start-reverse" },
        s("path", { d: "M0 0L10 5L0 10z", fill: "var(--accent)" }))));
  const x = (i) => 10 + i * (W + G);
  bp.stages.forEach((st, i) => {
    const j = bp.stages.findIndex((o) => o.name === st.on_fail);
    if (j >= 0) {
      const x1 = x(i) + W / 2 - 10, x2 = x(j) + W / 2 + 10, lift = Math.min(54, 22 + (i - j) * 10);
      svg.append(s("path", { d: `M${x1} ${top} C ${x1} ${top - lift}, ${x2} ${top - lift}, ${x2} ${top - 2}`, fill: "none", stroke: "var(--accent)", "stroke-width": "1.6", "stroke-dasharray": "5 4", "marker-end": "url(#ahr)", opacity: ".85" }));
      svg.append(s("text", { x: x1 + 6, y: top - 8, "font-size": "10.5", fill: "var(--accent)" }, `fail ↩ ×${st.max_rework || 2}`));
    }
    if (i < n - 1) svg.append(s("line", { x1: x(i) + W + 2, y1: top + H / 2, x2: x(i + 1) - 4, y2: top + H / 2, stroke: "var(--muted)", "stroke-width": "1.6", "marker-end": "url(#ah)" }),
      s("line", { class: "feedline", "data-stage": bp.stages[i + 1].name, x1: x(i) + W + 2, y1: top + H / 2, x2: x(i + 1) - 4, y2: top + H / 2 }));
    const col = `var(${KIND_COLOR[st.kind] || "--muted"})`;
    svg.append(s("g", { class: "fstation", "data-stage": st.name, style: `--c: ${col}` },
      s("rect", { x: x(i), y: top, width: W, height: H, rx: 11, fill: "var(--panel2)", stroke: col, "stroke-width": "1.4" }),
      s("rect", { x: x(i), y: top, width: 4, height: H, rx: 2, fill: col }),
      s("text", { x: x(i) + 14, y: top + 23, "font-size": "13", "font-weight": "700", fill: "var(--ink)" }, trunc(st.name || "(unnamed)", 17)),
      s("text", { x: x(i) + 14, y: top + 41, "font-size": "11", fill: "var(--muted)" }, trunc(KIND_NAME[st.kind] + " · " + who(st), 22))));
  });
  requestAnimationFrame(lightFlow);
  return h("div", { class: "flowwrap" }, svg);
}
// lightFlow lights the stations at work and the links that feed them. It only
// touches classes, so a form being edited below is left alone.
function lightFlow() {
  if (!S.state) return;
  const on = new Set(S.state.items.filter((i) => i.status === "running").map((i) => i.stage));
  document.querySelectorAll(".flowwrap [data-stage]").forEach((g) => g.classList.toggle("on", on.has(g.dataset.stage)));
}

function viewBlueprint() {
  const st = S.state;
  if (!S.draft) S.draft = JSON.parse(JSON.stringify(st.factory));
  const bp = S.draft;
  const agents = st.agents.map((a) => a.name);
  const errBox = h("div", { class: "err" });
  const dirty = JSON.stringify(bp) !== JSON.stringify(st.factory);
  const rerender = () => { $("#view").replaceChildren(viewBlueprint()); };
  const save = async () => {
    try {
      const clean = JSON.parse(JSON.stringify(bp));
      for (const x of clean.stages) for (const k of Object.keys(x)) if (x[k] === undefined || x[k] === "" || x[k] === null) delete x[k];
      await api("PUT", "/api/config/factory", clean);
      S.draft = null; toast("Blueprint saved"); refresh();
    } catch (e) { errBox.textContent = e.message; }
  };
  bar("Blueprint", "The stations every work item walks through, in order.",
    h("button", { class: "ghost", title: "Copy the saved blueprint as a Mermaid flowchart", onclick: () => navigator.clipboard.writeText(st.mermaid).then(() => toast("Mermaid copied")) }, "Copy Mermaid"),
    dirty ? h("button", { class: "ghost", onclick: () => { S.draft = null; rerender(); } }, "Discard") : null,
    h("button", { class: "primary", onclick: save, disabled: !dirty }, dirty ? "Save blueprint" : "Saved"));
  const field = (label, input, hint) => h("div", {}, h("label", {}, label), input, hint ? h("div", { class: "hint" }, hint) : null);
  const text = (obj, key, ph, num) => h("input", { value: obj[key] ?? "", placeholder: ph || "", type: num ? "number" : "text",
    oninput: (e) => { obj[key] = num ? (e.target.value === "" ? undefined : Number(e.target.value)) : e.target.value || undefined; }, onchange: rerender });
  const select = (obj, key, options, blank, names = {}) => h("select", { onchange: (e) => { obj[key] = e.target.value || undefined; rerender(); } },
    blank != null ? h("option", { value: "" }, blank) : null, options.map((o) => h("option", { value: o, selected: obj[key] === o }, names[o] || o)));
  const rows = bp.stages.map((x, i) => {
    const earlier = bp.stages.slice(0, i + 1).map((o) => o.name).filter(Boolean);
    const f = [field("Name", text(x, "name", "review")), field("Kind", select(x, "kind", st.kinds, null, KIND_NAME))];
    const panel = (x.panel || []).length > 0;
    if ((x.kind === "agent" && !panel) || x.kind === "relay" || x.kind === "split") {
      f.push(field(x.kind === "relay" ? "Worker" : "Agent", select(x, "agent", agents, x.kind === "relay" ? "roles.worker" : "choose…")));
      f.push(field("Cascade on rework", h("input", { value: (x.cascade || []).join(", "), placeholder: "local-big, claude",
        onchange: (e) => { const v = e.target.value.split(",").map((y) => y.trim()).filter(Boolean); x.cascade = v.length ? v : undefined; rerender(); } }), "each later visit uses the next agent"));
    }
    if (x.kind === "agent") {
      f.push(field("Playbook", text(x, "playbook", "zstack:" + (x.name || "review")), st.playbooks[x.name] ? "now: " + st.playbooks[x.name] : null));
      if (!panel) f.push(field("Passes when", select(x, "pass", ["output", "verdict"])));
      f.push(field("Review panel", h("input", { value: (x.panel || []).join(", "), placeholder: "local-big, claude",
        onchange: (e) => { const v = e.target.value.split(",").map((y) => y.trim()).filter(Boolean); x.panel = v.length ? v : undefined; if (v.length) { x.agent = undefined; x.cascade = undefined; x.pass = "verdict"; } else x.quorum = undefined; rerender(); } }), "several agents vote; replaces agent"));
      if (panel) f.push(field("Quorum", select(x, "quorum", ["all", "majority", "any"]), "how many must pass"));
    }
    if (x.kind === "split") {
      f.push(field("Playbook", text(x, "playbook", "split"), st.playbooks[x.name] ? "now: " + st.playbooks[x.name] : null));
      f.push(field("Most stories", text(x, "max_items", "8", true), "per item; small items pass on whole"));
    }
    if (x.kind === "human") {
      f.push(field("Decide after (minutes)", text(x, "timeout_minutes", "never", true), "for an unattended line"));
      if (x.timeout_minutes) f.push(field("Then", select(x, "on_timeout", ["approve", "reject"], "keep waiting")));
    }
    if (x.kind === "agent" || x.kind === "relay" || x.kind === "split") f.push(field("Skills", h("input", { value: (x.skills || []).join(", "), placeholder: "pstack:tdd, pstack:unslop",
      onchange: (e) => { const v = e.target.value.split(",").map((y) => y.trim()).filter(Boolean); x.skills = v.length ? v : undefined; rerender(); } }), "added to its instructions; browse them on Skills"));
    if (x.kind === "gate") f.push(field("Command", text(x, "run", "go test ./..."), "{branch} {base} {item} are filled in"), field("Minimum coverage %", text(x, "min_coverage", "off", true), "reads the total the command prints"));
    if (x.kind === "publish") f.push(field("Merge", h("label", { class: "check" }, h("input", { type: "checkbox", checked: !!x.merge, onchange: (e) => { x.merge = e.target.checked || undefined; rerender(); } }), "merge when CI passes"), "off: you merge it"));
    f.push(field("On fail, send back to", select(x, "on_fail", earlier, "fail the item")));
    if (x.on_fail) f.push(field("Max reworks", text(x, "max_rework", "2", true)));
    if (x.kind !== "human") f.push(field("Items at once", text(x, "wip", String(bp.wip || 2), true)));
    const move = (dd) => { const j = i + dd; if (j < 0 || j >= bp.stages.length) return; [bp.stages[i], bp.stages[j]] = [bp.stages[j], bp.stages[i]]; rerender(); };
    const tools = h("div", { class: "tools" }, h("button", { class: "small", onclick: () => move(-1), disabled: i === 0, title: "Move up", "aria-label": "Move up" }, "↑"),
      h("button", { class: "small", onclick: () => move(1), disabled: i === bp.stages.length - 1, title: "Move down", "aria-label": "Move down" }, "↓"),
      h("button", { class: "small danger", onclick: () => { bp.stages.splice(i, 1); S.edit = null; rerender(); }, title: "Remove", "aria-label": "Remove" }, "✕"));
    const open = S.edit === i, uses = [x.playbook, ...(x.skills || [])].filter(Boolean);
    return h("div", { class: "stage" + (open ? " open" : "") },
      h("div", { class: "srow" }, h("button", { class: "sthead", "aria-expanded": String(open), onclick: () => { S.edit = open ? null : i; rerender(); } },
        h("span", { class: "chev" }, "›"), h("span", { class: "num" }, String(i + 1).padStart(2, "0")), h("strong", {}, x.name || "(unnamed)"), h("span", { class: "tag k-" + x.kind }, KIND_NAME[x.kind]),
        h("span", { class: "swho" }, who(x)), h("span", { class: "sskills" }, uses.length ? trunc(uses.join(", "), 44) : ""), h("span", { class: "sback" }, x.on_fail ? "↩ " + x.on_fail : "")), tools),
      open ? h("div", { class: "grid" }, f) : null);
  });
  return h("div", {},
    (st.lint || []).length && !dirty ? h("div", { class: "callout c-warning lint" }, h("div", { class: "ctitle" }, h("span", { class: "cicon" }, "⚠"), `Blueprint check: ${st.lint.length} warning${st.lint.length > 1 ? "s" : ""}`),
      h("ul", {}, st.lint.map((w) => h("li", {}, w)))) : null,
    h("div", { class: "panel section" }, errBox, flowDiagram(bp),
      h("div", { class: "chips", style: "margin-top: 8px" }, Object.entries(KIND_COLOR).map(([k]) => h("span", { class: "tag k-" + k }, KIND_NAME[k])), h("span", { class: "hint", style: "margin:0" }, "dashed arcs: where a failure sends the item back"))),
    h("div", { class: "panel section" }, h("h2", { style: "margin-bottom: 12px" }, "Line"),
      h("div", { class: "grid" },
        field("Items at once", text(bp, "wip", "2", true), "per station"),
        field("Stop the line after", text(bp, "stop_after_failures", "3", true), "failed items in a row (−1: never)"),
        field("Playbooks folder", text(bp, "playbooks_dir", "~/zstack/skills"), "your own skills; the bundled packs fill gaps"),
        field("Lessons", h("label", { class: "check" }, h("input", { type: "checkbox", checked: !!bp.lessons, onchange: (e) => { bp.lessons = e.target.checked || undefined; rerender(); } }), "remember why work was sent back"), "stations read recent lessons before they start"))),
    schedulesEditor(bp, field, text, rerender),
    h("div", { class: "panel section" }, h("h2", {}, "Stations"), rows,
      h("div", { class: "chips", style: "margin-top: 12px" },
        h("button", { onclick: () => { bp.stages.push({ name: "review-" + (bp.stages.length + 1), kind: "agent", agent: agents[0], pass: "verdict" }); S.edit = bp.stages.length - 1; rerender(); } }, "+ Agent"),
        agents.length > 1 ? h("button", { onclick: () => { bp.stages.push({ name: "panel-" + (bp.stages.length + 1), kind: "agent", panel: agents.slice(0, 3), quorum: "majority", pass: "verdict" }); S.edit = bp.stages.length - 1; rerender(); } }, "+ Review panel") : null,
        h("button", { onclick: () => { bp.stages.push({ name: "tests", kind: "gate", run: "make test" }); S.edit = bp.stages.length - 1; rerender(); } }, "+ Check"),
        h("button", { onclick: () => { bp.stages.push({ name: "approve", kind: "human" }); S.edit = bp.stages.length - 1; rerender(); } }, "+ Approval"),
        h("button", { onclick: () => { bp.stages.splice(Math.min(1, bp.stages.length), 0, { name: "split", kind: "split", agent: agents[0] }); S.edit = Math.min(1, bp.stages.length - 1); rerender(); } }, "+ Split"),
        h("button", { onclick: () => { bp.stages.push({ name: "build", kind: "relay" }); S.edit = bp.stages.length - 1; rerender(); } }, "+ Build"),
        h("button", { onclick: () => go("workflows") }, "Ready-made checks and CI"))));
}

// schedulesEditor edits the line's recurring items.
function schedulesEditor(bp, field, text, rerender) {
  const list = bp.schedules || [];
  const rows = list.map((sc, i) => h("div", { class: "grid sched" },
    field("Name", text(sc, "name", "nightly-deps")),
    field("Item title", text(sc, "title", "Update dependencies")),
    field("Every (hours)", text(sc, "every_hours", "", true), "or a daily time"),
    field("Daily at", text(sc, "at", "03:00"), "HH:MM, server time"),
    field("Description", text(sc, "description", "What the item should do")),
    h("div", { class: "tools" }, h("button", { class: "small danger", "aria-label": "Remove schedule", onclick: () => { list.splice(i, 1); bp.schedules = list.length ? list : undefined; rerender(); } }, "✕"))));
  return h("div", { class: "panel section" }, h("h2", { style: "margin-bottom: 4px" }, "Schedules"),
    h("p", { class: "hint" }, "Recurring work the line adds by itself. A schedule skips its turn while its last item is still on the line."),
    rows,
    h("button", { style: "margin-top: 10px", onclick: () => { bp.schedules = [...list, { name: "schedule-" + (list.length + 1), title: "", every_hours: 24 }]; rerender(); } }, "+ Schedule"));
}
