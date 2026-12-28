// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

"use strict";

// Place overlapping return paths on different tracks; paths that do not
// share stations can reuse the same track.
function reworkTracks(stages) {
  const tracks = [];
  return stages.flatMap((stage, from) => {
    const to = stages.findIndex((other) => other.name === stage.on_fail);
    if (to < 0) return [];
    const min = Math.min(from, to), max = Math.max(from, to);
    let track = tracks.findIndex((slots) => slots.every(([a, b]) => max < a || min > b));
    if (track < 0) { track = tracks.length; tracks.push([]); }
    tracks[track].push([min, max]);
    return [{ from, to, track, retries: stage.max_rework || 2 }];
  });
}

function flowDiagram(bp) {
  const w = 162, hgt = 64, stride = 218, pad = 12, tracks = reworkTracks(bp.stages);
  const top = 38 + 27 * Math.max(0, ...tracks.map((path) => path.track + 1));
  const width = Math.max(240, pad * 2 + w + (bp.stages.length - 1) * stride);
  const height = top + hgt + 16, x = (i) => pad + stride * i;
  const marker = (id, color) => s("marker", { id, viewBox: "0 0 10 10", refX: 9, refY: 5, markerWidth: 8, markerHeight: 8, markerUnits: "userSpaceOnUse", orient: "auto" },
    s("path", { d: "M0 0L10 5L0 10z", fill: color }));
  const diagram = s("svg", { width, height, viewBox: `0 0 ${width} ${height}`, role: "img", "aria-label": "Station flow and failure return paths" },
    s("defs", {}, marker("flow-next", "var(--run)"), marker("flow-return", "var(--wait)")));
  for (const { from, to, track, retries } of tracks) {
    const a = x(from) + w - 30, b = x(to) + 30, y = top - 29 - track * 27, mid = (a + b) / 2;
    diagram.append(s("path", { class: "flow-return", d: `M${a} ${top - 4} V${y + 7} Q${a} ${y} ${a - 7} ${y} H${b + 7} Q${b} ${y} ${b} ${y + 7} V${top - 5}`, "marker-end": "url(#flow-return)" },
      s("title", {}, `${bp.stages[from].name} sends failures back to ${bp.stages[to].name}, up to ${retries} reworks`)),
      s("rect", { x: mid - 38, y: y - 9, width: 76, height: 18, rx: 6, class: "flow-route-label" }),
      s("text", { x: mid, y: y + 3.7, "text-anchor": "middle", class: "flow-route-text" }, `Rework ×${retries}`));
  }
  bp.stages.forEach((stage, i) => {
    const left = x(i), y = top + hgt / 2;
    if (i + 1 < bp.stages.length) {
      const attrs = { x1: left + w + 5, y1: y, x2: x(i + 1) - 6, y2: y };
      diagram.append(s("line", { ...attrs, class: "flow-next", "marker-end": "url(#flow-next)" },
        s("title", {}, `${stage.name} continues to ${bp.stages[i + 1].name}`)),
        s("line", { ...attrs, class: "feedline", "data-stage": bp.stages[i + 1].name }));
    }
    const color = `var(${KIND_COLOR[stage.kind] || "--muted"})`;
    diagram.append(s("g", { class: "fstation", "data-stage": stage.name, style: `--c:${color}` },
      s("title", {}, `${stage.name} · ${KIND_NAME[stage.kind]} · ${who(stage)}`),
      s("rect", { x: left, y: top, width: w, height: hgt, rx: 12, class: "flow-node" }),
      s("circle", { cx: left + 15, cy: top + 19, r: 3.5, fill: color }),
      s("text", { x: left + 25, y: top + 23, class: "flow-node-name" }, trunc(stage.name || "(unnamed)", 17)),
      s("text", { x: left + 13, y: top + 45, class: "flow-node-info" }, trunc(KIND_NAME[stage.kind] + " · " + who(stage), 23))));
  });
  requestAnimationFrame(lightFlow);
  return h("div", { class: "flowwrap", tabindex: "0", role: "region", "aria-label": "Scrollable workflow diagram" }, diagram);
}
