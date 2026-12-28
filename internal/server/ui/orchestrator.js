// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

"use strict";

function openOrchestrator() {
  const dialog = h("dialog", { class: "orchestrator", "aria-labelledby": "orchestrator-title" });
  const close = () => dialog.close();
  const status = h("p", { class: "muted", role: "status" });
  const timeline = h("div", { class: "orchestrator-turns" });
  const task = h("textarea", { id: "orchestrator-task", rows: 4, maxlength: 4000, placeholder: "What should change?" });
  const acceptance = h("textarea", { id: "orchestrator-acceptance", rows: 2, maxlength: 2000, placeholder: "Which tests or outcomes prove it’s done?" });
  let plan, pending = false;
  const draft = h("button", { onclick: preview }, "Review plan");
  const send = h("button", { class: "primary", disabled: true, onclick: dispatch }, "Send to Line");
  const brief = () => ({ task: task.value, acceptance: acceptance.value });

  function ready(busy) {
    pending = busy;
    task.disabled = acceptance.disabled = draft.disabled = busy;
    send.disabled = busy || !plan?.acceptance;
  }
  function edited() {
    if (!plan) return;
    plan = null;
    timeline.replaceChildren();
    status.textContent = "Review the revised brief before sending.";
    ready(false);
  }
  async function preview() {
    if (pending) return;
    ready(true);
    status.textContent = "Reading your Line configuration…";
    try {
      plan = await api("POST", "/api/orchestrator/draft", brief());
      if (!dialog.open) return;
      timeline.replaceChildren(
        h("section", { class: "orchestrator-brief" }, h("h3", {}, "Your brief"), h("p", {}, plan.task),
          plan.acceptance ? h("p", {}, h("strong", {}, "Done when "), plan.acceptance) : null),
        h("section", { class: "orchestrator-plan" }, h("h3", {}, "Relay’s plan"), h("p", { class: "muted" }, "Start at commit ", h("code", { title: plan.base }, plan.base.slice(0, 12))),
          h("ol", {}, plan.stages.map((stage) => h("li", {}, h("strong", {}, stage.name),
            " · " + (KIND_NAME[stage.kind] || stage.kind), stage.on_fail ? h("span", { class: "muted" }, " · on failure, return to " + stage.on_fail) : null)))));
      status.textContent = plan.acceptance ? "Review the steps before sending." : "Add acceptance criteria and review again before sending.";
      timeline.scrollIntoView({ block: "nearest" });
    } catch (error) {
      status.textContent = error.message;
    } finally {
      ready(false);
    }
  }
  async function dispatch() {
    if (pending || !plan?.acceptance) return;
    ready(true);
    status.textContent = "Sending the reviewed plan to the Line…";
    try {
      const item = await api("POST", "/api/orchestrator/send", { ...brief(), id: plan.id });
      const showing = dialog.open;
      if (showing) close();
      await refresh();
      if (showing) {
        go("line");
        openItem(item.id);
      }
      toast("Work item sent to the Line");
    } catch (error) {
      status.textContent = error.message;
    } finally {
      ready(false);
    }
  }
  task.addEventListener("input", edited);
  acceptance.addEventListener("input", edited);
  dialog.addEventListener("close", () => dialog.remove(), { once: true });
  dialog.append(
    h("div", { class: "orchestrator-header" }, h("h2", { id: "orchestrator-title" }, "Orchestrator"),
      h("button", { class: "ghost", "aria-label": "Close orchestrator", onclick: close }, icon("x", 16))),
    h("div", { class: "orchestrator-body" },
      h("p", { class: "muted" }, "Describe the task and how to verify it. Reviewing the plan uses no model. Sending queues it for your configured Line, which can start agents."),
      h("label", { for: "orchestrator-task" }, "Task"), task,
      h("label", { for: "orchestrator-acceptance" }, "Acceptance criteria"), acceptance,
      timeline, status),
    h("div", { class: "orchestrator-actions" }, draft, send));
  document.body.append(dialog);
  dialog.showModal();
  task.focus();
}
