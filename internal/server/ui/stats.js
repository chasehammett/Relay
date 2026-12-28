// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The Stats page: cost, throughput and lessons.
"use strict";

// ---------- stats ----------
function barChart(rows, value, label, fmt, color) {
  const max = Math.max(1, ...rows.map(value));
  const W = 460, rowH = 26, H = rows.length * rowH + 6;
  return s("svg", { viewBox: `0 0 ${W} ${H}`, width: "100%", height: H },
    rows.map((r, i) => s("g", {},
      s("text", { x: 0, y: i * rowH + 17, "font-size": "12", fill: "var(--ink2)" }, trunc(label(r), 16)),
      s("rect", { x: 120, y: i * rowH + 6, width: W - 190, height: 14, rx: 4, fill: "var(--bg2)" }),
      s("rect", { x: 120, y: i * rowH + 6, width: Math.max(2, (W - 190) * value(r) / max), height: 14, rx: 4, fill: `var(${color})` }),
      s("text", { x: W, y: i * rowH + 17, "font-size": "11.5", fill: "var(--muted)", "text-anchor": "end" }, fmt(value(r))))));
}
function viewStats() {
  const x = S.state.stats;
  bar("Stats", "What the line produces, and what each station, model and harness costs to get there.");
  const kpi = (v, l, c) => h("div", { class: "panel kpi", style: `--c: var(${c})` }, h("div", { class: "v" }, v), h("div", { class: "l" }, l));
  const passCell = (r) => r.passed + r.failed ? h("div", { class: "barrow" }, h("div", { class: "bar" }, h("i", { style: `width:${Math.round(r.pass_rate * 100)}%` })), pct(r.pass_rate)) : "–";
  const table = (rows, withAgent) => h("table", { class: "t" },
    h("thead", {}, h("tr", {}, h("th", {}, "Station"), withAgent ? [h("th", {}, "Agent"), h("th", {}, "Harness")] : null, h("th", {}, "Visits"), h("th", {}, "Pass rate"),
      h("th", {}, "Fail"), h("th", { title: "passed here, then a later station sent it back" }, "Sent back"), h("th", {}, "Errors"), h("th", {}, "Avg time"), h("th", {}, "Cost"), h("th", {}, "Tokens"))),
    h("tbody", {}, rows.map((r) => h("tr", {}, h("td", {}, r.stage), withAgent ? [h("td", {}, r.agent || "–"), h("td", {}, r.harness ? h("span", { class: "tag k-agent" }, r.harness) : "–")] : null,
      h("td", {}, r.visits), h("td", {}, passCell(r)), h("td", {}, r.failed), h("td", { class: r.sent_back ? "rework" : "" }, r.sent_back || 0), h("td", {}, r.errors),
      h("td", {}, r.visits ? dur(r.avg_ns) : "–"), h("td", {}, money(r.cost_usd)), h("td", {}, (r.tokens || 0).toLocaleString())))));
  const visited = x.stages.filter((r) => r.visits);
  return h("div", {},
    h("div", { class: "kpis" }, kpi(x.done, "items done", "--ok"), kpi(x.failed, "failed", "--bad"), kpi(x.active, "on the line", "--run"),
      kpi(x.done ? pct(x.first_pass_rate) : "–", "done with no rework", "--accent"), kpi(x.done ? dur(x.avg_lead_ns) : "–", "average lead time", "--wait"),
      kpi(x.done ? money(x.cost_per_done_usd) : "–", "cost per item done", "--gate"), kpi(money(x.total_cost_usd), "metered spend", "--muted")),
    visited.length ? h("div", { class: "two" },
      h("div", { class: "panel section" }, h("h2", { style: "margin-bottom: 10px" }, "Time per visit"), barChart(visited, (r) => r.avg_ns / 1e9, (r) => r.stage, (v) => dur(v * 1e9), "--run")),
      h("div", { class: "panel section" }, h("h2", { style: "margin-bottom: 10px" }, "Visits and rework"), barChart(visited, (r) => r.visits, (r) => r.stage, (v) => v + " visits", "--accent"))) : null,
    h("div", { class: "panel section", style: "margin-top: 18px" },
      h("div", { class: "seg", style: "margin-bottom: 10px" }, [["station", "By station"], ["agent", "By model"], ["lessons", "Lessons"]].map(([k, l]) => h("button", { class: (S.statTab || "station") === k ? "on" : "", onclick: () => { S.statTab = k; paint(); } }, l))),
      S.statTab === "agent" ? [h("p", { class: "hint" }, "Same station, different agents. A cheap model that passes often and is rarely sent back earns the first slot of the cascade."), table(x.by_agent, true)]
        : S.statTab === "lessons" ? lessonsPanel() : table(x.stages, false)));
}

function loadLessons() { api("GET", "/api/lessons").then((l) => { S.lessons = l; if (S.view === "stats") paint(); }).catch(() => {}); }
function lessonsPanel() {
  const l = S.lessons || [];
  return h("div", {}, h("div", { class: "lead" }, h("h2", {}, "What sent work back"),
    h("button", { class: "small ghost", onclick: () => openFile("vault", "LESSONS.md") }, "Open LESSONS.md")),
    !S.state.factory.lessons ? h("p", { class: "hint" }, "Off. Turn on Lessons in the blueprint and every rework records why, for the station it went back to to read next time.") : null,
    l.length ? h("ol", { class: "lessons" }, l.slice(0, 12).map((x) => h("li", {}, h("div", { class: "lh" }, h("strong", {}, x.from), " → ", h("strong", {}, x.to), h("span", { class: "muted" }, " · " + since(x.time) + " ago · "), h("a", { href: "#", onclick: (e) => { e.preventDefault(); openItem(x.item); } }, x.item)),
      h("ul", {}, x.points.map((p) => h("li", {}, p)))))) : h("div", { class: "empty" }, "Nothing has been sent back yet."));
}
