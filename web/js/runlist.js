// The run timeline: newest first, sweep points tucked under their sweep,
// each with who started it, its state and its progress.

import { actor, ago, empty, fill, h, iconButton, plural, running, seconds, status } from "./dom.js";
import { runHref } from "./run.js";
import { on, sortedRuns, state } from "./store.js";

/** opts: {signal, limit, filter(s), select: Set, onselect, current} */
export function runList({ signal, limit = 0, filter, select, onselect, current, dense }) {
  const el = h("ul.runs", { data: { dense: dense || null } }), open = new Set(), rows = new Map();
  const bar = (row, s) => {
    row.hidden = !running(s.status) || s.status === "queued";
    row.dataset.idle = String(!s.progress);
    row.firstChild.style.width = `${(s.progress || 0) * 100}%`;
  };
  const row = (s, kids) => {
    const prog = h("div.progress.thin", h("div")), here = current?.() === s.id;
    const li = h("li", { data: { child: s.parent ? "1" : null } },
      select && h("input", { type: "checkbox", "aria-label": `Select ${s.title}`, checked: select.has(s.id), onchange: e => { e.target.checked ? select.add(s.id) : select.delete(s.id); onselect?.(); } }),
      h("a.run-row", { href: runHref(state.id, s.id), "aria-current": here ? "page" : null },
        status(s.status, { check: s.check, label: false }),
        h("span.run-title", s.point && s.parent ? `${s.point.param} = ${s.point.value}` : s.title),
        h("span.run-meta", actor(s.actor), h("span.when", running(s.status) ? s.message || s.status : ago(s.created)), !dense && s.seconds != null && !running(s.status) && h("span.num", seconds(s.seconds))),
        prog),
      kids?.length > 0 && iconButton(open.has(s.id) ? "chevron-up" : "chevron-down", `${open.has(s.id) ? "Hide" : "Show"} ${plural(kids.length, "point")} of this sweep`, () => { open.has(s.id) ? open.delete(s.id) : open.add(s.id); draw(); }, { "aria-expanded": String(open.has(s.id)) }));
    bar(prog, s);
    rows.set(s.id, { li, s, prog });
    return li;
  };
  const draw = () => {
    const focus = el.contains(document.activeElement) ? document.activeElement.getAttribute("href") : null;
    rows.clear();
    const all = sortedRuns(), kids = new Map();
    for (const s of all) if (s.parent && state.runs.has(s.parent)) (kids.get(s.parent) || kids.set(s.parent, []).get(s.parent)).push(s);
    let list = all.filter(s => !(s.parent && state.runs.has(s.parent)) && (!filter || filter(s)));
    const total = list.length;
    if (limit) list = list.slice(0, limit);
    fill(el, list.flatMap(s => { const k = kids.get(s.id); return [row(s, k), ...(k && open.has(s.id) ? k.sort((a, b) => (a.point?.index ?? 0) - (b.point?.index ?? 0)).map(c => row(c)) : [])]; }));
    if (!total) el.append(h("li.none", filter && state.runs.size ? "No runs match." : dense ? "No runs yet." : empty("pulse", "No runs yet", "Open a study and press Run, or let an agent start one.")));
    if (focus) el.querySelector(`a[href="${CSS.escape(focus)}"]`)?.focus();
  };
  on("runs project", draw, signal);
  on("run", s => {
    const r = rows.get(s.id);
    if (!r) return;
    if (running(s.status) && r.s.status === s.status) { r.s = s; bar(r.prog, s); const m = r.li.querySelector(".when"); if (m) m.textContent = s.message || s.status; } else draw();
  }, signal);
  const clock = setInterval(draw, 60000);
  signal?.addEventListener("abort", () => clearInterval(clock));
  draw();
  return { el, draw };
}
