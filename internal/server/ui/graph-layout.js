// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

"use strict";

const graphRelationships = {
  pass: { label: "Next station", direction: ["Next", "Previous"], color: "--run", arrow: true },
  rework: { label: "Send back", direction: ["Sends back to", "Sent back from"], color: "--wait", arrow: true, dash: [5, 4] },
  works: { label: "Agent assignment", direction: ["Works at", "Worked by"], color: "--gate", dash: [2, 4] },
  at: { label: "Item at station", direction: ["At station", "Has item"], color: "--accent" },
  changed: { label: "Changed file", direction: ["Changed", "Changed by"], color: "--muted", dash: [2, 4] },
  holds: { label: "Contains", direction: ["Contains", "Inside"], color: "--muted" },
  link: { label: "Note link", direction: ["Links to", "Linked from"], color: "--accent" },
  split: { label: "Split into", direction: ["Split into", "Split from"], color: "--accent", arrow: true, dash: [2, 4] },
  after: { label: "Waits for", direction: ["Unblocks", "Waits for"], color: "--muted", arrow: true, dash: [2, 3] },
};

function graphBox(x, y, r) {
  return [x - r, y - r, x + r, y + r];
}

// Layout is in screen pixels, so a label cannot cover a node at any scale.
function placeGraphLabel(x, y, r, width, height, area, taken) {
  const gap = r + 8, left = x - width / 2, mid = y - height / 2;
  const candidates = [[left, y + gap], [x + gap, mid], [x - gap - width, mid], [left, y - gap - height]];
  for (const [a, b] of candidates) {
    const box = [a, b, a + width, b + height];
    if (box[0] < area[0] || box[1] < area[1] || box[2] > area[2] || box[3] > area[3]) continue;
    if (taken.some((t) => box[0] < t[2] + 3 && box[2] + 3 > t[0] && box[1] < t[3] + 3 && box[3] + 3 > t[1])) continue;
    taken.push(box);
    return box;
  }
  return null;
}

// Inset the edge at both ends. The arrow uses the actual end tangent so a
// curved return path points to the same node on screen and in the inspector.
function graphEdgeGeometry(s, t, start, end, zoom, bend) {
  const ax = t.px - s.px, ay = t.py - s.py, len = Math.hypot(ax, ay);
  if (len < 1e-6) return null;
  const offset = Math.min(len * 0.24, 27 / zoom) * bend;
  const cx = (s.px + t.px) / 2 - ay / len * offset;
  const cy = (s.py + t.py) / 2 + ax / len * offset;
  const from = Math.hypot(cx - s.px, cy - s.py), to = Math.hypot(t.px - cx, t.py - cy);
  if (from <= start + 2 / zoom || to <= end + 2 / zoom) return null;
  const angle = Math.atan2(t.py - cy, t.px - cx);
  return {
    x0: s.px + (cx - s.px) * start / from, y0: s.py + (cy - s.py) * start / from, cx, cy,
    x1: t.px - Math.cos(angle) * end, y1: t.py - Math.sin(angle) * end, angle,
  };
}
