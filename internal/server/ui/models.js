// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// The Models page: agents, presets and what this machine can run.
"use strict";

// ---------- models ----------
function viewModels() {
  const st = S.state;
  const login = (id, label) => h("button", {
    disabled: st.agents.some((agent) => agent.name === id + "-login"),
    onclick: () => act(() => api("POST", "/api/setup/cli/" + id, {}), label + " added. Try it in Console."),
  }, "+ " + label);
  bar("Models", "Agents, harnesses, roles, and open-weight models for this machine.",
    login("codex", "Codex login"), login("claude", "Claude login"), h("button", { onclick: () => editAgent() }, "+ Add agent"));
  const roleSel = (key) => agentPicker(st.roles[key], key === "escalation" ? "none" : null,
    (v) => { const r = { ...S.state.roles, [key]: v }; act(() => api("PUT", "/api/config/roles", r), "Roles saved"); });
  const used = {};
  for (const x of st.factory.stages) for (const a of [x.agent, ...(x.cascade || [])].filter(Boolean)) (used[a] = used[a] || []).push(x.name);
  for (const [k, v] of Object.entries(st.roles)) if (v) (used[v] = used[v] || []).push("role:" + k);
  const left = h("div", {},
    h("div", { class: "panel section" }, h("div", { class: "lead" }, h("h2", {}, "Agents")),
      h("table", { class: "t" }, h("thead", {}, h("tr", {}, h("th", {}, "Agent"), h("th", {}, "Model"), h("th", {}, "Harness"), h("th", {}, "Slots"), h("th", {}))),
        h("tbody", {}, st.agents.map((a) => h("tr", {},
          h("td", {}, h("strong", {}, a.name), h("div", { class: "hint" }, (used[a.name] || ["unused"]).join(", "))),
          h("td", {}, a.type === "cli" ? h("code", {}, trunc((a.command || []).join(" "), 48)) : a.serve ? [h("code", {}, a.serve), h("div", { class: "hint" }, "local model; relay starts it")] : [h("code", {}, a.model_id), h("div", { class: "hint" }, a.base_url || a.type)]),
          h("td", {}, h("span", { class: "tag k-" + (a.type === "cli" ? "human" : a.harness && a.harness !== "relay" ? "gate" : "relay") }, a.type === "cli" ? "cli" : a.harness || "relay"),
            a.context_tokens || a.max_tokens ? h("div", { class: "hint" }, [a.context_tokens ? (a.context_tokens / 1024).toFixed(0) + "K context" : "", a.max_tokens ? (a.max_tokens / 1024).toFixed(0) + "K out" : ""].filter(Boolean).join(" · ")) : null),
          h("td", {}, a.max_concurrency || "∞"),
          h("td", {}, h("button", { class: "small", onclick: () => editAgent(a) }, "Edit"))))))),
    h("div", { class: "panel section" }, h("h2", { style: "margin-bottom: 12px" }, "Roles inside a relay build"),
      h("div", { class: "grid" }, ["planner", "worker", "escalation", "verifier"].map((k) => h("div", {}, h("label", {}, k), roleSel(k)))),
      h("p", { class: "hint" }, "A relay station uses these; its own Worker setting overrides the worker role."),
      h("label", { class: "check", style: "margin-top: 12px" },
        h("input", { type: "checkbox", checked: !!st.auto_fallback, onchange: (e) => act(() => api("PUT", "/api/config/auto-fallback", { on: e.target.checked }), e.target.checked ? "Failed agents now switch to the cheapest working one" : "Automatic switching off") }),
        " If an agent fails, switch to the cheapest working one"),
      h("p", { class: "hint" }, "Plans (Codex, Claude) and local models first, then API models by price. Stays within budget_usd.")));
  const right = h("div", {}, connectionsPanel(), localModelsPanel(), h("div", { class: "panel section" }, h("h2", {}, "Run on your own hardware"), h("p", { class: "muted" }, "relay picks open-weight models that fit this machine and writes the serving files. To have relay start and stop a model, save it under Models on this machine.")));
  const hwPanel = right.lastChild;
  if (!S.hw) add(hwPanel, h("button", { class: "primary", onclick: loadHW }, "Check this machine"));
  else {
    const hw = S.hw;
    add(hwPanel, h("p", {}, hw.description),
      (hw.hardware.gpus || []).map((g) => h("div", { class: "gpu" }, h("div", {}, g.name, h("div", { class: "bar warm" }, h("i", { style: `width:${Math.min(100, g.mem_gib / 80 * 100)}%` }))), h("code", {}, g.mem_gib + " GiB"))),
      hw.plan_error ? h("p", { class: "err" }, hw.plan_error) : null);
    if (hw.plan) {
      const p = hw.plan;
      add(hwPanel, h("h3", {}, p.backend === "vllm" ? "vLLM: batched, prefix-cached" : "Ollama"),
        h("table", { class: "t" }, h("tbody", {}, p.servers.map((x) => h("tr", {}, h("td", {}, h("strong", {}, x.agent)), h("td", {}, x.model.name, h("div", { class: "hint" }, x.model.notes)),
          h("td", {}, h("code", {}, x.base_url), h("div", { class: "hint" }, `${x.slots} slots · ${(x.context / 1024).toFixed(0)}K context`)))))),
        (p.notes || []).map((n) => h("p", { class: "hint" }, n)),
        h("p", {}, h("button", { class: "primary", onclick: () => act(async () => { const r = await api("POST", "/api/setup", {}); S.hw.wrote = r.wrote; }, "Agents added; start the servers with the commands below") }, "Add these agents and write the files")),
        hw.wrote ? h("p", { class: "hint" }, "Wrote " + hw.wrote.join(", ")) : null,
        h("h3", {}, "Then start serving"), p.commands.map((c) => h("pre", { class: "cmd" }, c)));
    }
    add(hwPanel, h("details", { class: "fold" }, h("summary", {}, `All ${hw.catalog.length} models in the catalog`), h("table", { class: "t" }, h("thead", {}, h("tr", {}, h("th", {}, "Model"), h("th", {}, "Ollama"), h("th", {}, "vLLM"))),
      h("tbody", {}, hw.catalog.map((m) => h("tr", {}, h("td", {}, m.name, h("div", { class: "hint" }, m.license)),
        h("td", {}, m.ollama_tag ? `${m.ollama_tag} · ${m.ollama_mem_gib} GB` : "–"), h("td", {}, m.vllm_repo ? `${m.vllm_mem_gib} GB VRAM` : "–")))))));
  }
  return h("div", { class: "two" }, left, right);
}
// ---------- connections ----------
// Sign in to ChatGPT and Claude plans and AWS, and save API keys (checked
// before they are saved, kept out of relay.json), then add an agent.
function connectionsPanel() {
  if (!S.conn) { S.conn = { list: [] }; loadConnections(); }
  const C = S.conn;
  const rows = C.list.map((c) => h("tr", {},
    h("td", {}, h("strong", {}, c.name), h("div", { class: "hint" }, c.bills)),
    h("td", {}, h("span", { class: "tag k-" + (c.connected ? "relay" : "human") }, c.connected ? "connected" : "not connected"),
      h("div", { class: "hint" }, c.detail)),
    h("td", { class: "nowrap" },
      c.connected ? h("button", { class: "small primary", onclick: () => useConnection(c) }, "Add agent")
        : c.kind === "key" ? h("button", { class: "small primary", onclick: () => addKey(c) }, "Add key")
        : h("button", { class: "small primary", disabled: C.signing === c.id, onclick: () => signIn(c) }, C.signing === c.id ? "Waiting…" : "Sign in"),
      c.connected && c.source === "relay" ? [" ", h("button", { class: "small ghost", onclick: () => forgetKey(c) }, "Forget key")] : null)));
  return h("div", { class: "panel section" },
    h("div", { class: "lead" }, h("h2", {}, "Connections"), h("button", { class: "small", onclick: loadConnections }, C.loading ? "Checking…" : "Check again")),
    C.list.length ? h("table", { class: "t conn" }, h("thead", {}, h("tr", {}, h("th", {}, "Provider"), h("th", {}, "State"), h("th", {}))), h("tbody", {}, rows))
      : h("p", { class: "muted" }, C.loading ? "Checking what you are signed in to…" : "No providers found."),
    C.link ? h("p", { class: "hint" }, "If no browser opened, sign in here: ", h("a", { href: C.link, target: "_blank", rel: "noopener" }, trunc(C.link, 60))) : null,
    h("p", { class: "hint" }, "Plans bill your subscription; keys bill per token. Keys are checked with the provider, then saved for you only in ~/.relay/keys.json, never in relay.json."));
}
async function loadConnections() {
  S.conn.loading = true; paint();
  try { S.conn.list = (await api("GET", "/api/connections")).connections; } catch (e) { toast(e.message, true); }
  S.conn.loading = false; paint();
}
function addKey(c) {
  const key = h("input", { type: "password", autocomplete: "off", spellcheck: "false", placeholder: c.key_env });
  modal("Connect " + c.name, [
    h("p", {}, "Make a key at ", h("a", { href: c.key_url, target: "_blank", rel: "noopener" }, c.key_url), ", then paste it here."),
    h("div", { class: "row" }, h("label", {}, "API key"), key),
    h("p", { class: "hint" }, "relay asks " + c.name + " to list its models with the key first, and saves it only if that works."),
  ], "Check and save", async () => {
    const r = await api("POST", "/api/connections/" + c.id + "/key", { key: key.value });
    toast(c.name + " connected: " + r.models.length + " models");
    await loadConnections();
    useConnection(r.status, r.models);
  });
  setTimeout(() => key.focus(), 0);
}
async function forgetKey(c) {
  try { await api("DELETE", "/api/connections/" + c.id + "/key"); toast("Forgot the saved " + c.key_env); } catch (e) { toast(e.message, true); }
  loadConnections();
}
async function signIn(c) {
  let r;
  try { r = await api("POST", "/api/connections/" + c.id + "/signin", {}); } catch (e) { toast(e.message, true); return; }
  if (r.terminal) {
    modal("Sign in to AWS", [h("p", {}, "The first AWS sign-in asks for a region (use us-east-1 for Bedrock), so run this in Terminal once:"), h("pre", { class: "cmd" }, r.terminal),
      h("p", {}, "Your browser opens to sign in with your AWS account. Then press Done; next time Sign in works from here.")], "Done", () => { loadConnections(); });
    return;
  }
  if (r.error) { toast(r.error, true); loadConnections(); return; }
  S.conn.signing = c.id; S.conn.link = r.url || ""; paint();
  toast("Finish signing in to " + c.name + " in your browser");
  for (let i = 0; i < 60 && S.conn.signing === c.id; i++) { // watch for up to three minutes
    await new Promise((ok) => setTimeout(ok, 3000));
    try {
      const list = (await api("GET", "/api/connections")).connections;
      S.conn.list = list;
      if (list.find((x) => x.id === c.id)?.connected) { toast(c.name + " connected"); break; }
    } catch { /* keep watching */ }
  }
  S.conn.signing = ""; S.conn.link = ""; paint();
}
async function useConnection(c, models, then) {
  let listErr = "";
  if (!models && c.kind === "key") { try { models = (await api("GET", "/api/connections/" + c.id + "/models")).models; } catch (e) { listErr = e.message; } }
  const name = h("input", { value: c.kind === "plan" ? c.id + "-login" : c.id });
  const model = models?.length ? h("select", {}, models.map((m) => h("option", { value: m, selected: m === c.model }, m)))
    : h("input", { value: c.model || "", placeholder: c.kind === "plan" ? "the account's default" : "model id" });
  modal("Add an agent from " + c.name, [
    h("div", { class: "row grid" }, h("div", {}, h("label", {}, "Agent name"), name), h("div", {}, h("label", {}, "Model"), model)),
    listErr ? h("p", { class: "err" }, "Could not list the models (" + listErr + "). Type a model id, or fix the key under Connections.") : null,
    h("p", { class: "hint" }, "Then pick it for a role or a station."),
  ], "Add agent", async () => {
    await api("POST", "/api/connections/" + c.id + "/use", { model: model.value.trim(), name: name.value.trim() });
    toast("Agent " + name.value.trim() + " added");
    if (then) then(name.value.trim());
    await refresh();
  });
}
// ---------- agent picker ----------
// A dropdown of the config's agents, plus what is connected or saved on
// this machine but not yet an agent. Picking one of those adds the agent
// to the config and then picks it.
function ensureSources() {
  if (!S.conn) { S.conn = { list: [] }; loadConnections(); }
  if (!S.local) { S.local = { models: [] }; loadLocal(); }
}
function agentPicker(current, blank, onPick) {
  ensureSources();
  const have = new Set(S.state.agents.map((a) => a.name));
  const conn = (S.conn.list || []).filter((c) => c.connected && !have.has(c.kind === "plan" ? c.id + "-login" : c.id));
  const local = (S.local.models || []).filter((m) => !S.state.agents.some((a) => a.serve === m.name) && !have.has(m.name));
  const pick = async (v) => {
    if (!v.startsWith("+")) return onPick(v || undefined);
    const [kind, id] = [v.slice(1, v.indexOf(":")), v.slice(v.indexOf(":") + 1)];
    try {
      if (kind === "local") {
        await api("POST", "/api/local-models/" + encodeURIComponent(id) + "/use", {});
        toast("Agent " + id + " added"); onPick(id); await refresh(); return;
      }
      const c = S.conn.list.find((x) => x.id === id);
      if (c.kind === "key") { useConnection(c, undefined, onPick); return; } // pick a model first
      const name = c.kind === "plan" ? c.id + "-login" : c.id;
      await api("POST", "/api/connections/" + c.id + "/use", { model: c.model || "", name });
      toast("Agent " + name + " added"); onPick(name); await refresh();
    } catch (e) { toast(e.message, true); paint(); }
  };
  return h("select", { onchange: (e) => pick(e.target.value) },
    // A placeholder ("choose an agent…") is a hint, not a choice; "none" and "use the worker role" are real choices.
    blank != null ? h("option", { value: "", disabled: blank.endsWith("…"), selected: !current }, blank) : null,
    h("optgroup", { label: "Agents in this config" }, S.state.agents.map((a) => h("option", { value: a.name, selected: current === a.name }, a.name))),
    conn.length ? h("optgroup", { label: "Connected (adds an agent)" }, conn.map((c) => h("option", { value: "+conn:" + c.id }, c.name + (c.kind === "key" ? " (choose a model)" : "")))) : null,
    local.length ? h("optgroup", { label: "Models on this machine (adds an agent)" }, local.map((m) => h("option", { value: "+local:" + m.name }, m.name))) : null);
}
// ---------- models on this machine ----------
// Saved local models with their state, start and stop, "use as an agent",
// and a scan for model files and servers to save from.
function localModelsPanel() {
  if (!S.local) { S.local = { models: [] }; loadLocal(); }
  const L = S.local;
  const stateTag = (st) => h("span", { class: "tag k-" + ({ ready: "relay", starting: "gate", external: "agent" }[st] || "human") }, st);
  const used = (name) => S.state.agents.some((a) => a.serve === name);
  const rows = L.models.map((m) => h("tr", {},
    h("td", {}, h("strong", {}, m.name), h("div", { class: "hint" }, (m.model || "").split("/").pop())),
    h("td", {}, stateTag(m.state), h("div", { class: "hint" }, m.url)),
    h("td", { class: "nowrap" },
      m.state === "ready" || m.state === "starting"
        ? h("button", { class: "small", disabled: m.state === "external", onclick: () => localAct("POST", "/api/local-models/" + encodeURIComponent(m.name) + "/stop", m.name + " stopped") }, "Stop")
        : h("button", { class: "small primary", disabled: m.state === "external", onclick: () => { m.state = "starting"; paint(); localAct("POST", "/api/local-models/" + encodeURIComponent(m.name) + "/start", "Starting " + m.name); } }, "Start"),
      " ", h("button", { class: "small", disabled: used(m.name), title: used(m.name) ? "An agent already runs this model" : "Add an agent named " + m.name + " that runs this model",
        onclick: () => act(() => api("POST", "/api/local-models/" + encodeURIComponent(m.name) + "/use", {}), "Agent " + m.name + " added: pick it for a role or station") }, used(m.name) ? "In use" : "Use as agent"))));
  const panel = h("div", { class: "panel section" },
    h("div", { class: "lead" }, h("h2", {}, "Models on this machine"), h("button", { class: "small", onclick: scanLocal }, L.scanning ? "Scanning…" : "Scan this machine")),
    L.models.length ? h("table", { class: "t" }, h("thead", {}, h("tr", {}, h("th", {}, "Model"), h("th", {}, "State"), h("th", {}))), h("tbody", {}, rows))
      : h("p", { class: "muted" }, "None saved yet. Scan this machine, then save a model file to have relay start, stop and serve it."),
    h("p", { class: "hint" }, "An agent that uses a saved model has it started the first time a run needs it. relay only stops servers it started."));
  if (L.found) add(panel, foundModels(L.found));
  return panel;
}
function foundModels(f) {
  const out = [h("h3", {}, "Found on this machine")];
  if (f.servers?.length) out.push(h("p", { class: "hint" }, "Answering now: " + f.servers.map((x) => `${x.url} (${(x.models || []).join(", ") || x.kind})`).join("; ")));
  if (!f.files?.length) out.push(h("p", { class: "muted" }, "No .gguf model files in the usual folders. Save one with relay models add and a path."));
  else out.push(h("table", { class: "t" }, h("tbody", {}, f.files.map((x) => h("tr", {},
    h("td", {}, x.name, h("div", { class: "hint" }, x.path)), h("td", { class: "nowrap" }, (x.size / 1e9).toFixed(1) + " GB"),
    h("td", {}, savedAs(x.path) ? h("span", { class: "hint" }, "saved as " + savedAs(x.path))
      : h("button", { class: "small", disabled: !f.binaries?.length, title: f.binaries?.length ? "" : "No llama-server found", onclick: () => saveLocal(x, f.binaries) }, "Save")))))));
  if (!f.binaries?.length) out.push(h("p", { class: "hint" }, "No llama-server build found; build llama.cpp, or save from the command line with -server."));
  return out;
}
const savedAs = (path) => S.local.models.find((m) => m.model === path)?.name;
function saveLocal(file, binaries) {
  const base = file.name.replace(/\.gguf$/i, "").toLowerCase().replace(/[^a-z0-9._-]+/g, "-").replace(/^-+/, "").slice(0, 40);
  const name = h("input", { value: base }), port = h("input", { value: "8080", type: "number" }), ctx = h("input", { value: "32768", type: "number" });
  const server = h("select", {}, binaries.map((b) => h("option", { value: b }, b)));
  const args = h("input", { value: "", placeholder: "--reasoning on" });
  modal("Save " + file.name, [
    h("div", { class: "row grid" }, h("div", {}, h("label", {}, "Name"), name), h("div", {}, h("label", {}, "Port"), port)),
    h("div", { class: "row grid" }, h("div", {}, h("label", {}, "Context (tokens)"), ctx), h("div", {}, h("label", {}, "Server"), server)),
    h("div", { class: "row" }, h("label", {}, "More llama-server arguments (space separated)"), args),
  ], "Save", async () => {
    const r = await api("POST", "/api/local-models", { name: name.value.trim(), model: file.path, server: server.value, port: +port.value, ctx: +ctx.value, args: args.value.trim() ? args.value.trim().split(/\s+/) : undefined });
    S.local.models = r.models; toast("Saved " + name.value.trim()); paint();
  });
}
async function loadLocal() {
  try {
    S.local.models = (await api("GET", "/api/local-models")).models;
    paint();
    clearTimeout(S.local.timer);
    if (S.local.models.some((m) => m.state === "starting")) S.local.timer = setTimeout(loadLocal, 2000); // watch it load
  } catch (e) { toast(e.message, true); }
}
async function localAct(method, path, ok) {
  try { await api(method, path, {}); toast(ok); } catch (e) { toast(e.message, true); }
  loadLocal();
}
async function scanLocal() {
  S.local.scanning = true; paint();
  try { S.local.found = await api("GET", "/api/local-models/scan"); } catch (e) { toast(e.message, true); }
  S.local.scanning = false; paint();
}
async function loadHW() { try { S.hw = await api("GET", "/api/hardware"); paint(); } catch (e) { toast(e.message, true); } }

function editAgent(a) {
  const isNew = !a;
  a = a ? JSON.parse(JSON.stringify(a)) : { name: "", type: "openai", base_url: "http://localhost:11434/v1", model_id: "", max_concurrency: 4 };
  const f = {};
  const inp = (k, ph, num) => (f[k] = h("input", { value: a[k] ?? "", placeholder: ph, type: num ? "number" : "text" }));
  const type = h("select", {}, ["openai", "anthropic", "cli", "bedrock"].map((t) => h("option", { value: t, selected: a.type === t }, t)));
  f.harness = h("select", {}, ["relay", "claude-code", "codex"].map((x) => h("option", { value: x, selected: (a.harness || "relay") === x }, x)));
  f.command = h("input", { value: (a.command || []).join(" "), placeholder: "claude -p" });
  const body = [
    h("div", { class: "row grid" }, h("div", {}, h("label", {}, "Name"), inp("name", "local-big")), h("div", {}, h("label", {}, "Type"), type)),
    h("div", { class: "row grid" }, h("div", {}, h("label", {}, "Model id"), inp("model_id", "qwen3-coder:30b")), h("div", {}, h("label", {}, "Max concurrent calls"), inp("max_concurrency", "4", true))),
    h("div", { class: "row" }, h("label", {}, "Base URL (openai type)"), inp("base_url", "http://localhost:8000/v1")),
    h("div", { class: "row grid" }, h("div", {}, h("label", {}, "Harness (openai type)"), f.harness), h("div", {}, h("label", {}, "Context window (tokens)"), inp("context_tokens", "32768", true))),
    h("div", { class: "row grid" }, h("div", {}, h("label", {}, "Max output tokens"), inp("max_tokens", "8192", true),
      h("div", { class: "hint" }, "The longest one reply can be. A thinking model's thinking counts too; local models are free, so give them more.")),
      h("div", {}, h("label", {}, "Max turns"), inp("max_turns", "80", true), h("div", { class: "hint" }, "Tool-call rounds before relay stops the agent."))),
    h("div", { class: "row" }, h("label", {}, "API key environment variable (never the key itself)"), inp("api_key_env", "OPENROUTER_API_KEY")),
    h("div", { class: "row" }, h("label", {}, "Command (cli type, space separated)"), f.command),
  ];
  if (!isNew) f.name.setAttribute("disabled", "");
  const del = isNew ? null : h("button", { class: "danger", onclick: () => { $("#modal").hidden = true; act(() => api("DELETE", "/api/config/agents/" + encodeURIComponent(a.name)), "Agent removed"); } }, "Remove agent");
  modal(isNew ? "Add agent" : "Edit " + a.name, [...body, del], "Save", async () => {
    const spec = { ...a }; delete spec.name;
    spec.type = type.value;
    for (const k of ["model_id", "base_url", "api_key_env"]) { const v = f[k].value.trim(); if (v) spec[k] = v; else delete spec[k]; }
    const mc = Number(f.max_concurrency.value); if (mc > 0) spec.max_concurrency = mc; else delete spec.max_concurrency;
    const ct = Number(f.context_tokens.value); if (ct > 0) spec.context_tokens = ct; else delete spec.context_tokens;
    for (const k of ["max_tokens", "max_turns"]) { const n = Number(f[k].value); if (n > 0) spec[k] = Math.round(n); else delete spec[k]; }
    if (f.harness.value !== "relay") spec.harness = f.harness.value; else delete spec.harness;
    const cmd = f.command.value.trim(); if (spec.type === "cli") spec.command = cmd.split(/\s+/); else delete spec.command;
    if (spec.type !== "openai" && spec.type !== "anthropic") { delete spec.base_url; delete spec.api_key_env; }
    if (spec.type !== "openai") delete spec.harness;
    const name = isNew ? f.name.value.trim() : a.name;
    if (!name) throw new Error("A name is required");
    await api("PUT", "/api/config/agents/" + encodeURIComponent(name), spec); toast("Agent saved"); refresh();
  });
}
