// Ctrl+K: jump to anything or do anything by typing.

import { h, fill, icon, ago } from "./dom.js";
import { files, sortedRuns, state } from "./store.js";
import { open } from "../vendor/uikit/js/dialog.js";

/** Every typed word must appear; earlier and tighter matches come first. */
function score(text, words) {
  const t = text.toLowerCase();
  let s = 0;
  for (const w of words) { const i = t.indexOf(w); if (i < 0) return -1; s += i === 0 ? 0 : /[\s/_.-]/.test(t[i - 1]) ? 2 : 6 + i * 0.05; }
  return s + t.length * 0.01;
}

export function palette(commands) {
  if (document.querySelector("dialog.palette")) return;
  const go = href => () => { location.hash = href; }, p = state.id, items = [];
  for (const c of commands) if (!c.when || c.when()) items.push({ label: c.label, hint: c.keys, icon: c.icon || "chevron-end", run: c.run, group: "Do", w: 0 });
  if (p) {
    for (const s of state.project?.studies || []) items.push({ label: s.title, hint: "study", icon: "study", run: go(`#/p/${p}/study/${s.id}`), w: 1 });
    for (const o of state.operations) items.push({ label: `New study: ${o.title}`, more: `${o.id} ${o.domain}`, hint: o.missing?.length ? "tool missing" : o.domain, icon: "plus", run: go(`#/p/${p}/new?op=${encodeURIComponent(o.id)}`), w: 5 });
    for (const f of files()) items.push({ label: f.path, hint: "file", icon: "file", run: go(`#/p/${p}/file/${f.path}`), w: 3 });
    for (const r of sortedRuns().slice(0, 100)) items.push({ label: r.title, more: r.id, hint: `run, ${ago(r.created)}`, icon: "pulse", run: go(`#/p/${p}/run/${r.id}`), w: 4 });
  }
  for (const x of state.projects) if (x.id !== p) items.push({ label: x.name, hint: "project", icon: "folder", run: go(`#/p/${x.id}`), w: 2 });

  const list = h("ul", { role: "listbox", id: "palette-list", "aria-label": "Results" });
  const input = h("input", { type: "text", role: "combobox", "aria-expanded": "true", "aria-controls": "palette-list", "aria-label": "Search or run a command", placeholder: p ? "Go to a study, file or run, or type a command" : "Go to a project, or type a command", autocomplete: "off", spellcheck: "false" });
  let shown = [], at = 0;
  const pick = i => { const it = shown[i]; if (!it) return; d.close(); it.run(); };
  const mark = () => { [...list.children].forEach((li, i) => li.setAttribute("aria-selected", String(i === at))); const li = list.children[at]; if (li?.id) input.setAttribute("aria-activedescendant", li.id); li?.scrollIntoView({ block: "nearest" }); };
  const draw = () => {
    const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
    shown = words.length ? items.map(i => [score(`${i.label} ${i.more || ""}`, words), i]).filter(([s]) => s >= 0).sort((a, b) => a[0] + a[1].w * 0.6 - b[0] - b[1].w * 0.6).slice(0, 50).map(x => x[1]) : items.filter(i => i.w < 3).slice(0, 40);
    at = 0;
    fill(list, shown.length ? shown.map((it, i) => h("li", { role: "option", id: `po${i}`, onclick: () => pick(i), onpointermove: () => { if (at !== i) { at = i; mark(); } } }, icon(it.icon), h("span.grow", it.label), it.hint && (it.group ? it.hint.split(" ").map(k => h("kbd", k)) : h("span.muted.small", it.hint)))) : h("li.none", "Nothing matches."));
    mark();
  };
  input.addEventListener("input", draw);
  input.addEventListener("keydown", e => {
    const n = shown.length;
    if (e.key === "ArrowDown") at = (at + 1) % n; else if (e.key === "ArrowUp") at = (at - 1 + n) % n; else if (e.key === "Enter") { e.preventDefault(); return pick(at); } else return;
    e.preventDefault(); mark();
  });
  const d = h("dialog.ui-dialog.palette", { "aria-label": "Command palette", "data-ui-light-dismiss": "" }, h("div.palette-in", icon("search"), input), list);
  d.addEventListener("close", () => setTimeout(() => d.remove(), 0));
  document.body.append(d);
  draw();
  open(d);
  input.focus();
}
