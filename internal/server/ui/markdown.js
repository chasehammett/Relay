// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Markdown, a small safe subset: everything becomes text nodes.
"use strict";

// ---------- markdown ----------
function inline(text, ctx) {
  const out = [];
  const re = /(`[^`]+`|\[\[[^\]\n]+\]\]|\[[^\]\n]+\]\([^)\s]+\)|\*\*[^*]+\*\*|\*[^*\s][^*]*\*|~~[^~]+~~|==[^=]+==|VERDICT:\s*(?:PASS|FAIL)|(?:^|(?<=\s))#[A-Za-z][\w/-]*)/g;
  let last = 0, m;
  while ((m = re.exec(text))) {
    if (m.index > last) out.push(text.slice(last, m.index));
    const t = m[0];
    if (t.startsWith("`")) out.push(h("code", {}, t.slice(1, -1)));
    else if (t.startsWith("[[")) out.push(wikilink(t.slice(2, -2), ctx));
    else if (t.startsWith("[")) out.push(mdlink(t, ctx));
    else if (t.startsWith("**")) out.push(h("strong", {}, inline(t.slice(2, -2), ctx)));
    else if (t.startsWith("~~")) out.push(h("del", {}, t.slice(2, -2)));
    else if (t.startsWith("==")) out.push(h("mark", {}, t.slice(2, -2)));
    else if (t.startsWith("VERDICT")) out.push(h("span", { class: "verdict " + (/PASS/.test(t) ? "pass" : "fail") }, t));
    else if (t.startsWith("#")) out.push(h("span", { class: "ptag" }, t));
    else out.push(h("em", {}, t.slice(1, -1)));
    last = m.index + t.length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}
// wikilink renders [[target|alias]]; it opens in Files when it resolves.
function wikilink(raw, ctx) {
  const [target, alias] = raw.replace(/\\$/, "").split(/\\?\|/);
  const label = (alias || target.split("#")[0].split("/").pop()).trim();
  if (!ctx || !ctx.root) return h("span", { class: "wl" }, label);
  const to = resolveLink(ctx.root, ctx.from, target.split("#")[0]);
  return h("a", { class: "wl" + (to ? "" : " unresolved"), href: "#", title: to ? null : target + " (not found)",
    onmouseenter: (e) => to && hoverPreview(e.currentTarget, ctx.root, to, target.split("#")[1]), onmouseleave: hoverLeave,
    onclick: (e) => { e.preventDefault(); if (to) openFile(ctx.root, to, { newTab: e.metaKey || e.ctrlKey }); } }, label);
}
function mdlink(t, ctx) {
  const m = /^\[([^\]]*)\]\(([^)\s]+)\)$/.exec(t);
  const url = m[2];
  if (/^https?:\/\//.test(url)) return h("a", { href: url, target: "_blank", rel: "noopener noreferrer" }, m[1]);
  if (!ctx || !ctx.root || /^[a-z]+:/i.test(url) || url.startsWith("#")) return h("span", { class: "wl" }, m[1]);
  const to = resolveLink(ctx.root, ctx.from, decodeURIComponent(url.split("#")[0]));
  return h("a", { class: "wl" + (to ? "" : " unresolved"), href: "#", title: to || url, onclick: (e) => { e.preventDefault(); if (to) openFile(ctx.root, to); } }, m[1]);
}
const CALLOUT = { note: "ℹ", info: "ℹ", tip: "✦", warning: "⚠", caution: "⚠", danger: "⛔", error: "⛔", bug: "🐞", success: "✓", check: "✓", question: "?", quote: "❝", example: "▸", todo: "☐", abstract: "≡", summary: "≡" };
function markdown(src, ctx) {
  const root = h("div", { class: "md" });
  const inl = (t) => inline(t, ctx);
  let note = null;
  src = src.replace(/<!--\s*playbook:\s*(.*?)\s*-->/g, (_, p) => { note = p; return ""; });
  const lines = src.split("\n");
  let list = null, para = [];
  const flush = () => { if (para.length) { add(root, h("p", {}, inl(para.join(" ")))); para = []; } list = null; };
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    if (/^```/.test(l)) {
      flush();
      const code = [];
      const lang = l.slice(3).trim();
      for (i++; i < lines.length && !/^```/.test(lines[i]); i++) code.push(lines[i]);
      add(root, h("pre", { class: "md-code", "data-lang": lang || null }, lang ? h("span", { class: "lang" }, lang) : null, h("code", {}, code.join("\n"))));
      continue;
    }
    let m;
    if ((m = l.match(/^\s*!\[\[([^\]\n]+)\]\]\s*$/)) && ctx && ctx.root && typeof embedBlock === "function") { flush(); add(root, embedBlock(m[1], ctx)); continue; }
    if (/^\s*\|.*\|\s*$/.test(l) && i + 1 < lines.length && /^\s*\|[\s:|-]+\|\s*$/.test(lines[i + 1])) {
      flush();
      const cells = (row) => row.trim().replace(/^\||\|$/g, "").split(/(?<!\\)\|/).map((c) => c.trim());
      const head = cells(l), body = [];
      for (i += 2; i < lines.length && /^\s*\|.*\|\s*$/.test(lines[i]); i++) body.push(cells(lines[i]));
      i--;
      add(root, h("table", { class: "t" }, h("thead", {}, h("tr", {}, head.map((c) => h("th", {}, inl(c))))),
        h("tbody", {}, body.map((r) => h("tr", {}, r.map((c) => h("td", {}, inl(c))))))));
      continue;
    }
    if ((m = l.match(/^(#{1,6})\s+(.*)/))) { flush(); add(root, h("h" + Math.min(m[1].length, 4), {}, inl(m[2]))); continue; }
    if (/^\s*(-{3,}|\*{3,}|_{3,})\s*$/.test(l)) { flush(); add(root, h("hr")); continue; }
    if ((m = l.match(/^(\s*)([-*+]|\d+[.)])\s+(.*)/))) {
      if (para.length) { add(root, h("p", {}, inl(para.join(" ")))); para = []; }
      const tag = /\d/.test(m[2]) ? "ol" : "ul";
      if (!list || list.tagName.toLowerCase() !== tag) { list = h(tag, {}); add(root, list); }
      const task = m[3].match(/^\[([ xX])\]\s+(.*)/);
      const li = task ? h("li", { class: "task" + (task[1] !== " " ? " done" : "") }, h("span", { class: "box" }, task[1] !== " " ? "✓" : ""), inl(task[2])) : h("li", {}, inl(m[3]));
      if (m[1].length >= 2) li.classList.add("sub");
      add(list, li);
      continue;
    }
    if ((m = l.match(/^>\s?(.*)/))) {
      flush();
      const quote = [m[1]];
      while (i + 1 < lines.length && /^>/.test(lines[i + 1])) quote.push(lines[++i].replace(/^>\s?/, ""));
      const c = quote[0].match(/^\[!(\w+)\][+-]?\s*(.*)/);
      if (c) {
        const kind = c[1].toLowerCase();
        add(root, h("div", { class: "callout c-" + kind }, h("div", { class: "ctitle" }, h("span", { class: "cicon" }, CALLOUT[kind] || "ℹ"), c[2] || kind[0].toUpperCase() + kind.slice(1)),
          quote.length > 1 ? markdown(quote.slice(1).join("\n"), ctx) : null));
      } else add(root, h("blockquote", {}, markdown(quote.join("\n"), ctx)));
      continue;
    }
    if (!l.trim()) { flush(); continue; }
    if (list && /^\s{2,}\S/.test(l) && list.lastChild) { add(list.lastChild, " ", inl(l.trim())); continue; }
    if (list) list = null;
    para.push(l.trim());
  }
  flush();
  if (note) add(root, h("p", { class: "hint" }, "playbook: " + note));
  return root;
}
