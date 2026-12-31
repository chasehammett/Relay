// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The Blueprint page: station order, failure routes and schedules.
"use strict";

// ---------- blueprint ----------
// KIND_NAME is what the panel calls each kind of station in relay.json.
const KIND_NAME = { agent: "agent", split: "split", relay: "build", gate: "check", human: "approval", publish: "publish" };
const KIND_COLOR = { agent: "--run", split: "--accent2", relay: "--accent", gate: "--gate", human: "--human", publish: "--flare" };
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
  const saveButton = h("button", { class: "primary", onclick: save, disabled: !dirty }, dirty ? "Save blueprint" : "Saved");
  bar("Blueprint", "The stations every work item walks through, in order.",
    h("button", { class: "ghost", title: "Copy the saved blueprint as a Mermaid flowchart", onclick: () => navigator.clipboard.writeText(st.mermaid).then(() => toast("Mermaid copied")) }, "Copy Mermaid"),
    dirty ? h("button", { class: "ghost", onclick: () => { S.draft = null; rerender(); } }, "Discard") : null,
    saveButton);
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
      f.push(field(x.kind === "relay" ? "Worker" : "Agent", agentPicker(x.agent, x.kind === "relay" ? "use the worker role" : "choose an agent…", (v) => { x.agent = v; rerender(); })));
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
    if (x.kind === "gate") {
      f.push(h("label", { class: "check" }, h("input", {
        type: "checkbox", checked: Boolean(x.test_proof),
        onchange: (e) => {
          x.test_proof = e.target.checked ? { expected_tests: 1 } : undefined;
          if (x.test_proof) { delete x.run; delete x.env; delete x.min_coverage; }
          rerender();
        },
      }), "Required offline test proof"));
      const p = x.test_proof;
      const proofInput = (key, label, placeholder, type, parse = (value) => value.trim()) => field(label, h("input", {
        value: key === "files" ? (p.files || []).join(", ") : p[key] ?? "", placeholder, type, "aria-label": label,
        oninput: (e) => {
          p[key] = parse(e.target.value);
          saveButton.disabled = false;
          saveButton.textContent = "Save blueprint";
        },
      }));
      if (p) f.push(proofInput("test", "Trusted base test", "proof.test.mjs", "text"),
        proofInput("expected_failure", "Expected assertion marker", "RELAY_EXPECTED_FAILURE", "text"),
        proofInput("expected_tests", "Expected test count", "1", "number", Number),
        proofInput("files", "Dependency files", "cents.mjs", "text", (value) => value.split(",").map((file) => file.trim()).filter(Boolean)));
      else f.push(field("Command", text(x, "run", "go test ./..."), "{branch} {base} {item} are filled in"),
        field("Minimum coverage %", text(x, "min_coverage", "off", true), "reads the total the command prints"));
    }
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
      h("div", { class: "chips", style: "margin-top: 8px" }, Object.entries(KIND_COLOR).map(([k]) => h("span", { class: "tag k-" + k }, KIND_NAME[k])), h("span", { class: "flow-key" }, h("i", { class: "graph-edge-key direction", style: "--edge:var(--run)" }), "Next station"),
        h("span", { class: "flow-key" }, h("i", { class: "graph-edge-key dashed direction", style: "--edge:var(--wait)" }), "Send back on failure"))),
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
