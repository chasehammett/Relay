// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The Console page: one agent, one task, in its own worktree.
"use strict";

// ---------- console ----------
async function loadConsoles() { try { S.cons = await api("GET", "/api/console"); if (S.view === "console") paintConsoleLeftList(); } catch (_) { /* shown elsewhere */ } }
async function loadConsole(id) {
  try { S.conData = await api("GET", "/api/console/" + encodeURIComponent(id)); if (S.view === "console") paintConsoleRight(); } catch (e) { toast(e.message, true); }
}
function harnessOf(name) { const a = S.state.agents.find((x) => x.name === name); return !a ? "" : a.type === "cli" ? "cli" : a.harness || "relay"; }

function viewConsole() {
  const st = S.state;
  bar("Console", "One agent, one task, through the same harness as relay agent. Each run gets its own branch.");
  const agentSel = h("select", { id: "con-agent" }, st.agents.map((a) => h("option", { value: a.name, selected: a.name === (S.conAgent || st.roles.worker) }, `${a.name} · ${harnessOf(a.name)}`)));
  agentSel.onchange = () => { S.conAgent = agentSel.value; };
  const task = h("textarea", { id: "con-task", placeholder: "Fix the off-by-one in pagination and add a test for the last page.", style: "min-height: 130px" });
  task.value = S.conTask || "";
  task.oninput = () => { S.conTask = task.value; };
  const gatesBox = h("input", { type: "checkbox", checked: true });
  const shellBox = h("input", { type: "checkbox" });
  const planBox = h("input", { type: "checkbox", checked: !!S.conPlan, onchange: (e) => { S.conPlan = e.target.checked; } });
  const run = async () => {
    if (!task.value.trim()) { toast("Describe the task first", true); return; }
    try {
      const sess = await api("POST", "/api/console", { agent: agentSel.value, task: task.value, check: gatesBox.checked ? "gates" : "none", shell: shellBox.checked, plan: planBox.checked });
      S.con = sess.id; S.conData = sess; S.conTask = ""; task.value = "";
      await loadConsoles(); paintConsoleRight();
    } catch (e) { toast(e.message, true); }
  };
  task.onkeydown = (e) => { if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) run(); };
  const left = h("div", {},
    h("div", { class: "panel section" },
      h("div", { class: "row", style: "margin-top:0" }, h("label", {}, "Agent"), agentSel),
      h("div", { class: "row" }, h("label", {}, "Task"), task),
      h("div", { class: "chips", style: "justify-content: space-between" },
        h("div", { class: "chips" }, h("label", { class: "check" }, gatesBox, "run the gates before it finishes"), h("label", { class: "check" }, shellBox, "allow shell"), h("label", { class: "check", title: "Read-only: the agent reads the code and answers with a plan" }, planBox, "plan only")),
        h("button", { class: "primary", onclick: run }, "Run")),
      h("p", { class: "hint" }, "Runs on a new branch from HEAD in its own worktree: your checkout and the line are untouched. ⌘/Ctrl+Enter runs it.")),
    h("div", { class: "panel section", id: "con-list" }));
  const right = h("div", { id: "con-right" });
  setTimeout(() => { paintConsoleLeftList(); paintConsoleRight(); }, 0);
  return h("div", { class: "console" }, left, right);
}

function paintConsoleLeftList() {
  const el = $("#con-list");
  if (!el) return;
  el.replaceChildren(h("h2", { style: "margin-bottom: 8px" }, "Sessions"), S.cons.length
    ? h("ul", { class: "sessions" }, S.cons.map((c) => h("li", { class: c.id === S.con ? "on" : "", onclick: () => { S.con = c.id; loadConsole(c.id); paintConsoleLeftList(); } },
      h("div", { class: "tt" }, c.task),
      h("div", { class: "mm" }, h("span", { class: "dot " + (c.status === "running" ? "running" : c.status === "done" ? "done" : "failed") }), `${c.status} · ${c.agent} · ${since(c.started)} ago`))))
    : h("div", { class: "empty" }, "No sessions yet."));
}

const TOOL_ICON = { tool: "›", repair: "⚙", compact: "≡", check: "✓", truncated: "…", info: "●" };
function paintConsoleRight() {
  const el = $("#con-right");
  if (!el) return;
  const c = S.conData;
  if (!c) {
    el.replaceChildren(h("div", { class: "panel section" }, h("h2", {}, "Watch an agent work"),
      h("p", { class: "muted" }, "Pick an agent and give it a task. Every tool call, repaired call, compaction and gate check streams here live, then you get its answer, the diff and the harness stats."),
      h("div", { class: "term", style: "margin-top: 12px" },
        h("div", { class: "ln" }, h("span", { class: "ic" }, "›"), h("span", { class: "tool" }, "grep"), h("span", {}, "func Paginate")),
        h("div", { class: "ln repair" }, h("span", { class: "ic" }, "⚙"), h("span", {}, "repair 1 tool call(s) written as text")),
        h("div", { class: "ln" }, h("span", { class: "ic" }, "›"), h("span", { class: "tool" }, "edit_file"), h("span", {}, "pager.go")),
        h("div", { class: "ln check" }, h("span", { class: "ic" }, "✓"), h("span", {}, "check ### gate test: PASS")), h("span", { class: "cursor" }))));
    return;
  }
  const running = c.status === "running";
  const stats = c.stats || {};
  const term = h("div", { class: "term", style: "max-height: 46vh; min-height: 160px" },
    c.events.map((e) => {
      const kind = e.err ? "err" : e.kind;
      return h("div", { class: "ln " + kind + fresh("c" + c.id + e.time + (e.detail || "")) }, h("span", { class: "dim" }, clock(e.time)), h("span", { class: "ic" }, e.err ? "✗" : TOOL_ICON[e.kind] || "·"),
        e.kind === "tool" ? [h("span", { class: "tool" }, e.tool), h("span", { class: "tx" }, e.detail || "")] : h("span", { class: "tx" }, (e.kind === "info" ? "" : e.kind + " ") + (e.detail || "")));
    }),
    running ? h("span", { class: "cursor" }) : null);
  el.replaceChildren(h("div", { class: "panel section" },
    h("div", { class: "lead" },
      h("div", {}, h("h2", {}, trunc(c.task, 90)), h("div", { class: "status", style: "margin-top: 4px" }, h("span", { class: "dot " + (running ? "running" : c.status === "done" ? "done" : "failed") }), `${c.status} · ${c.agent}`, h("span", { class: "tag k-agent" }, c.harness), c.plan ? h("span", { class: "tag k-split", title: "read-only: a plan, no changes" }, "plan") : null)),
      running ? h("button", { class: "danger", onclick: () => act(() => api("POST", `/api/console/${c.id}/stop`), "Stopping") }, "Stop") : null),
    term,
    h("div", { class: "statchips" },
      h("span", {}, "branch ", h("b", {}, c.branch)),
      stats.turns != null ? [h("span", {}, h("b", {}, stats.turns), " turns"), h("span", {}, h("b", {}, stats.tool_calls), " tools"), h("span", {}, h("b", {}, stats.edits), " edits"),
        stats.repaired ? h("span", {}, h("b", {}, stats.repaired), " repaired") : null, stats.compactions ? h("span", {}, h("b", {}, stats.compactions), " compactions") : null,
        stats.checks ? h("span", {}, "checks ", h("b", {}, `${stats.checks - stats.checks_failed}/${stats.checks}`), " passed") : null] : null,
      c.tokens ? h("span", {}, h("b", {}, c.tokens.toLocaleString()), " tokens") : null,
      !running ? h("span", {}, h("b", {}, money(c.cost_usd))) : null,
      !zero(c.ended) ? h("span", {}, h("b", {}, dur((new Date(c.ended) - new Date(c.started)) * 1e6))) : null),
    c.error ? h("p", { class: "err" }, c.error) : null,
    c.output ? [h("h3", {}, "Answer"), markdown(c.output)] : null,
    !running ? [h("h3", {}, c.committed ? "Changes committed to " + c.branch : c.plan ? "Plan only: nothing was changed" : "No changes"), c.diff ? diffView(c.diff) : null,
      c.committed ? h("pre", { class: "cmd" }, `git diff ${c.base.slice(0, 10)}..${c.branch}\ngit merge ${c.branch}`) : null] : null));
  term.scrollTop = term.scrollHeight;
}
