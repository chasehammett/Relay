// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

"use strict";

const projectViews = new Map();
let projectTabs = [];
let activeProject = "";

function setProjectError(message = "") {
  const error = $("#project-error");
  error.textContent = message;
  error.hidden = !message;
}

async function projectAction(action) {
  setProjectError();
  try {
    const message = await action();
    if (message) setProjectError(message);
  } catch (error) {
    setProjectError(String(error));
  }
}

function showProject(path = "") {
  activeProject = path;
  sessionStorage.setItem("relay-active-project", path);
  for (const [key, frame] of projectViews) frame.hidden = key !== path;
  document.body.classList.toggle("project-open", Boolean(path));
  $("#launcher").hidden = Boolean(path);
  $("#version").hidden = Boolean(path);
  $("#project-views").hidden = !path;
  for (const tab of $("#project-tabs").children) {
    const active = tab.dataset.path === path;
    tab.dataset.active = String(active);
    tab.querySelector(".project-select").setAttribute("aria-pressed", String(active));
  }
  const project = projectTabs.find((tab) => tab.path === path);
  window.runtime.WindowSetTitle(project ? "relay · " + project.name : "relay");
}

function createProjectFrame(project) {
  if (projectViews.has(project.path)) return;
  const frame = document.createElement("iframe");
  frame.hidden = true;
  frame.title = project.name + " Relay Line";
  frame.referrerPolicy = "no-referrer";
  frame.setAttribute("sandbox", "allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-downloads");
  frame.src = project.url;
  projectViews.set(project.path, frame);
  $("#project-views").append(frame);
}

function projectButton(label, title, css, action) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = css;
  button.textContent = label;
  button.title = title;
  button.addEventListener("click", action);
  return button;
}

function renderProjectTab(project) {
  const tab = document.createElement("div");
  tab.className = "project-tab";
  tab.dataset.path = project.path;
  const select = projectButton(project.name, project.path, "project-select", () => {
    if (project.url) {
      setProjectError();
      createProjectFrame(project);
      showProject(project.path);
    } else {
      projectAction(() => app().OpenFolder(project.path));
    }
  });
  const close = projectButton("×", "Close " + project.name, "project-close", () => projectAction(async () => {
    close.disabled = true;
    try {
      await app().CloseProject(project.path);
      await refreshProjects(activeProject === project.path ? "" : activeProject);
      if (!activeProject) ($("#projects-add").closest("[hidden]") ? $("#open") : $("#projects-add")).focus();
    } finally {
      close.disabled = false;
    }
  }));
  close.setAttribute("aria-label", "Close " + project.name);
  tab.append(select, close);
  return tab;
}

async function refreshProjects(selected = "", useOpenTab = false) {
  projectTabs = (await app().Projects()) || [];
  for (const [path, frame] of projectViews) {
    const project = projectTabs.find((item) => item.path === path);
    if (!project || project.url !== frame.getAttribute("src")) {
      frame.remove();
      projectViews.delete(path);
    }
  }
  $("#project-tabs").replaceChildren(...projectTabs.map(renderProjectTab));
  $("#project-bar").hidden = !projectTabs.length;
  const project = projectTabs.find((tab) => tab.path === selected && tab.url)
    || (useOpenTab ? projectTabs.find((tab) => tab.url) : null);
  if (project) createProjectFrame(project);
  showProject(project?.path || "");
}

async function startProjects() {
  $("#projects-home").addEventListener("click", () => showProject());
  $("#projects-add").addEventListener("click", () => projectAction(() => app().ChooseFolder()));
  window.runtime.EventsOn("projects:opened", (path) => projectAction(() => refreshProjects(path)));
  window.runtime.EventsOn("projects:home", () => showProject());
  const saved = sessionStorage.getItem("relay-active-project");
  await refreshProjects(saved || "", saved === null);
}

startProjects().catch((error) => setProjectError(String(error)));
