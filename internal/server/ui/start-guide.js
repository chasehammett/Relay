// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

"use strict";

const startGuide = [
  ["Choose an agent", "In Models, add a signed-in Codex or Claude CLI, or add a local model. Check which agents your Blueprint uses before you queue work.", "Open Models", () => go("models")],
  ["Give the Line a brief", "Use Orchestrator to describe what should change and what would prove it works. Review the workflow before you send it. The Line shows where it is and when it needs you.", "Open Orchestrator", () => { go("line"); openOrchestrator(); }],
  ["Review the result", "Open an item to read its timeline, diff, and verification evidence. Use Blueprint to see the station order and where failures go back. The Graph shows which agents are connected to each station.", "Open Blueprint", () => go("blueprint")],
  ["Talk to one agent", "Console takes a task for one selected agent and runs it in its own worktree. Use the Line for orchestrated work. To give the orchestrator direction, put your brief and acceptance criteria in the work item.", "Open Console", () => go("console")],
];

function showStartGuide() {
  const dialog = h("dialog", { class: "start-guide", "aria-labelledby": "guide-title" });
  let step = 0;
  const close = () => dialog.close();
  const paint = () => {
    const [title, detail, action, open] = startGuide[step];
    const next = () => { if (step + 1 === startGuide.length) close(); else { step++; paint(); } };
    const heading = h("h2", { id: "guide-title", tabindex: "-1" }, title);
    dialog.replaceChildren(
      h("div", { class: "guide-top" }, h("span", {}, `Start here · ${step + 1} of ${startGuide.length}`),
        h("button", { class: "ghost", "aria-label": "Close walkthrough", onclick: close }, icon("x", 16))),
      h("progress", { max: startGuide.length, value: step + 1, "aria-label": "Walkthrough progress" }),
      heading, h("p", {}, detail),
      h("div", { class: "guide-actions" },
        h("button", { onclick: () => { close(); open(); } }, action),
        h("div", { class: "chips" },
          step ? h("button", { class: "ghost", onclick: () => { step--; paint(); } }, "Back") : null,
          h("button", { class: "primary", onclick: next }, step + 1 === startGuide.length ? "Done" : "Next"))));
    if (dialog.open) heading.focus();
  };
  dialog.addEventListener("close", () => dialog.remove(), { once: true });
  document.body.append(dialog);
  paint();
  dialog.showModal();
  dialog.querySelector("h2").focus();
}
