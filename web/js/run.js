// A run: results, live progress and log, and the record behind them. Used by
// the run page and next to a study's form.

import { action, runURL } from "./api.js";
import { actor, button, bytes, copy, empty, fill, h, icon, loading, num, plural, problem, running, seconds, status, time, unit, verdict, withUnit } from "./dom.js";
import { confirm } from "../vendor/uikit/js/dialog.js";
import { toast } from "./notify.js";
import { titleOf } from "./form.js";
import { livePane } from "./live.js";
import { describe, memory, on, operation, state } from "./store.js";
import { viewIcon, viewPanel } from "./views/index.js";

export const runHref = (project, id) => `#/p/${project}/run/${id}`;
const enc = new TextEncoder();
const ANSI = /\x1b(?:\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])/g;
const attempt = async (fn, ok) => { try { const r = await fn(); if (ok) toast(ok); return r; } catch (e) { toast(e.message, { tone: "danger" }); return null; } };

export const act = {
  cancel: (project, run) => attempt(() => action("cancel", { project, run })),
  pause: (project, run) => attempt(() => action("pause", { project, run })),
  resume: (project, run) => attempt(() => action("resume", { project, run })),
  async again(name, project, run) { const r = await attempt(() => action(name, { project, run })); if (r?.id) location.hash = runHref(project, r.id); },
  async remove(project, run, title) {
    if (!await confirm({ title: "Delete this run?", body: `“${title}” and the files it produced are removed for good.`, confirmLabel: "Delete run", tone: "danger" })) return false;
    return !!await attempt(() => action("delete_run", { project, run }), "Run deleted");
  },
  async export(project, run, format) { const r = await attempt(() => action("export", { project, run, format })); if (r) toast(`Saved ${r.path}`, { action: { label: "Open", onAction: () => { location.hash = `#/p/${project}/file/${r.path}`; } } }); },
};

/** The one-line facts: who, when, how long. Updates itself while running. */
function facts(r) {
  const op = operation(r.operation), end = r.finished ? new Date(r.finished) : null;
  const took = r.started ? ((end || new Date()) - new Date(r.started)) / 1000 : null;
  return [status(r.status, { check: r.check }), h("span", op?.title || r.operation || "imported run"), actor(r.actor), time(r.created), took != null && h("span.num", seconds(took))];
}

function logPane(project, id, signal) {
  const pre = h("pre.output.log", { tabindex: 0, "aria-label": "Solver output" }), foot = h("div.log-foot");
  let next = 0, stick = true, size = 0, ready = false, queue = [];
  const put = text => {
    text = text.replace(ANSI, "").replace(/[^\n]*\r(?!\n)/g, "");
    if (!text) return;
    if (!size) pre.replaceChildren();
    pre.append(text); size += text.length;
    while (size > 1.5e6 && pre.childNodes.length > 1) { size -= pre.firstChild.data?.length || 0; pre.firstChild.remove(); }
    if (stick) pre.scrollTop = pre.scrollHeight;
  };
  const read = async from => {
    const r = await action("run_log", { project, run: id, offset: from, limit: 262144 });
    put(r.text); next = r.next;
    return r;
  };
  const catchUp = async () => { for (let i = 0; i < 40; i++) { const was = next; await read(next); if (next === was) break; } };
  const load = async () => {
    try {
      const tail = await action("run_log", { project, run: id, offset: -1, limit: 262144 });
      next = tail.next; put(tail.text);
      if (!tail.text) pre.replaceChildren(h("span.muted", "No output yet."));
      ready = true;
      for (const q of queue.splice(0)) take(q);
    } catch (e) { pre.replaceChildren(h("span.muted", e.code === "not_found" ? "This run printed nothing." : e.message)); ready = e.code === "not_found"; }
  };
  const take = e => {
    if (!ready) return queue.push(e);
    const len = enc.encode(e.text).length;
    if (e.offset + len <= next) return;
    if (e.offset !== next) return void catchUp().catch(() => {});
    put(e.text); next = e.offset + len;
  };
  on("log", e => { if (e.run === id && e.project === project) take(e); }, signal);
  on("reset", () => ready && catchUp().catch(() => {}), signal);
  pre.addEventListener("scroll", () => { stick = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 30; end.hidden = stick; });
  const end = button("Newest", () => { stick = true; pre.scrollTop = pre.scrollHeight; }, { icon: "chevron-down", hidden: true, cls: "jump" });
  foot.append(h("a", { href: runURL(project, id, "output.log", true), download: "" }, "Download the whole log"));
  load();
  return { el: h("div.log-wrap", pre, end, foot), shown: () => { if (stick) pre.scrollTop = pre.scrollHeight; } };
}

const tally = l => [["error", "error"], ["warning", "warning"], ["", "note"]].map(([s, one]) => [l.filter(d => s ? d.severity === s : !["error", "warning"].includes(d.severity)).length, one]).filter(([n]) => n).map(([n, one]) => plural(n, one)).join(", ");

/** Results of one run. opts: {signal, compact, onrecord, tab}. */
export function runPanel(project, id, { signal, compact, onrecord, tab } = {}) {
  const el = h("div.run", { data: { compact: compact || null } }), tabs = h("div.tabs", { role: "tablist", "aria-label": "Results" }), body = h("div.run-body", { role: "tabpanel" });
  const head = h("div.run-top"), side = h("aside.inspector", { "aria-label": "Run record" });
  let rec = null, chosen = tab || "", current = "", allMetrics = false, allFound = false, leave = null, log = null, live = null;
  const panes = new Map(); // key -> {el, ctl}
  el.append(head, h("div.run-main", h("div.run-work", tabs, body), !compact && side));

  const list = () => {
    const out = (rec.views || []).map(v => ({ key: "v" + v.index, label: v.title, icon: viewIcon(v.type), view: v }));
    // Live values are a preview: they go once the results are in.
    if (live?.any() && !out.length) out.unshift({ key: "live", label: "Live", icon: "pulse" });
    if (rec.children?.length) out.push({ key: "runs", label: `Runs (${rec.children.length})`, icon: "pulse" });
    if (!rec.legacy || rec.status !== "succeeded") out.push({ key: "log", label: "Log", icon: "text" });
    if (rec.artifacts?.length) out.push({ key: "files", label: `Files (${rec.artifacts.length})`, icon: "folder" });
    if (!compact) out.push({ key: "details", label: "Record", icon: "info", narrow: true });
    return out;
  };
  const best = items => {
    if (chosen === "scene") { const s = items.find(t => t.view?.type === "scene"); if (s) return s.key; }
    if (chosen && items.some(t => t.key === chosen)) return chosen;
    if (running(rec.status)) return rec.kind && items.some(t => t.key === "runs") ? "runs" : live?.any() ? "live" : "log";
    if (rec.status !== "succeeded" && !rec.views?.length) return "log";
    return items[0]?.key;
  };
  const show = (key, focus) => {
    const items = list();
    for (const b of tabs.children) { const sel = b.dataset.key === key; b.setAttribute("aria-selected", String(sel)); b.tabIndex = sel ? 0 : -1; if (sel) { if (focus) b.focus({ preventScroll: true }); requestAnimationFrame(() => { const l = b.offsetLeft - tabs.offsetLeft; if (l < tabs.scrollLeft || l + b.offsetWidth > tabs.scrollLeft + tabs.clientWidth) tabs.scrollLeft = l - 40; }); } }
    el.dataset.tab = key;
    if (key === current) return;
    leave?.abort();
    leave = new AbortController();
    signal?.addEventListener("abort", () => leave.abort(), { once: true });
    current = key;
    const it = items.find(t => t.key === key), sig = leave.signal;
    body.dataset.kind = it?.view?.type || key;
    if (it?.view) {
      fill(body, loading("Loading the result"));
      action("view", { project, run: id, index: it.view.index, max_points: 20000 }, { signal: sig }).then(v => {
        if (sig.aborted) return;
        fill(body, viewPanel(v, { project, run: id, rec, signal: sig, title: false, link: (c, v) => c.name === "run" && /^\d{8}-\d{6}-/.test(v) ? runHref(project, v) : null }));
      }, e => { if (!sig.aborted) fill(body, problem(e, () => { current = ""; show(key); })); });
    } else if (key === "live") { fill(body, live.el); live.shown(); }
    else if (key === "log") { log ||= logPane(project, id, signal); fill(body, log.el); requestAnimationFrame(log.shown); }
    else if (key === "files") fill(body, artifacts(project, rec));
    else if (key === "runs") { const box = h("div.pad"); fill(body, box); children(box, project, rec, sig); }
    else fill(body);
  };
  const drawTabs = () => {
    const items = list(), sig = items.map(t => t.key + t.label).join("|");
    if (tabs.dataset.sig !== sig) {
      tabs.dataset.sig = sig;
      fill(tabs, items.map(t => h("button", { type: "button", role: "tab", data: { key: t.key }, class: t.narrow ? "only-narrow" : "", onclick: () => { chosen = t.key; show(t.key); } }, icon(t.icon), h("span", t.label))));
    }
    const key = best(items);
    if (key) show(key); else fill(body, empty("info", "Nothing to show", "This run recorded no results."));
  };
  tabs.addEventListener("keydown", e => {
    const d = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
    if (!d) return;
    const b = [...tabs.children].filter(x => x.offsetParent), i = b.indexOf(document.activeElement);
    chosen = b[(i + d + b.length) % b.length].dataset.key;
    show(chosen, true);
    e.preventDefault();
  });

  const bar = h("div.progress", h("div")), msg = h("span.progress-text");
  const drawHead = () => {
    const live = running(rec.status), judged = n => (rec.checks || []).some(c => c.metric === n);
    // What was asked about comes first; the rest folds away.
    const found = rec.diagnostics || [], some = found.length > 4 && !allFound;
    const m = Object.entries(rec.metrics || {}).sort(([a], [b]) => judged(b) - judged(a)), most = compact ? 6 : 8, few = m.length > most + 2 && !allMetrics;
    fill(head,
      live && h("div.live", { "aria-live": "off" }, h("div.live-line", status(rec.status), msg,
        h("span.grow"), !rec.kind && (rec.status === "paused" ? button("Resume", () => act.resume(project, id), { icon: "play" }) : rec.status === "running" && button("Pause", () => act.pause(project, id), { icon: "pause", quiet: true })), button("Cancel", () => act.cancel(project, id), { icon: "stop" })), bar),
      rec.error && !live && h("div.alert", { role: "alert", data: { tone: rec.status === "cancelled" || rec.status === "interrupted" ? "warn" : "bad" } }, icon(rec.status === "cancelled" ? "stop" : "error"), h("div", h("b", { missing_tool: "A tool is missing", invalid: "The input was refused", timeout: "The time limit was reached", cancelled: "Cancelled", internal: "Crimson had a problem" }[rec.error.code] || "The run failed"), rec.error.message.toLowerCase() !== rec.status && h("p", rec.error.message), rec.error.code === "missing_tool" && h("a", { href: "#/tools" }, "How to install it"))),
      found.length > 0 && h("ul.diagnostics", { data: { all: allFound || null } }, (some ? found.slice(0, 3) : found).map(d => h("li", { data: { tone: { error: "bad", warning: "warn" }[d.severity] || "muted" } }, icon(d.severity === "error" ? "error" : d.severity === "warning" ? "warning" : "info"), h("span", d.message), d.file && where(project, d))), found.length > 4 && h("li", button(some ? `All ${found.length}: ${tally(found)}` : "Fewer", () => { allFound = !allFound; drawHead(); }, { quiet: true, "aria-expanded": String(!some) }))),
      m.length > 0 && h("div.metric-bar", h("dl.metrics", { data: { few: few || null } }, (few ? m.slice(0, most) : m).map(([name, v]) => { const c = (rec.checks || []).find(k => k.metric === name); return h("div", { title: v.description || null, data: { check: c?.status || null } }, h("dt", name.replace(/_/g, " ")), h("dd", v.text ? v.text : withUnit(num(v.value, 4), v.unit), c && icon(c.status === "pass" ? "check" : c.status === "fail" ? "error" : "info"))); })), m.length > most + 2 && button(few ? `All ${m.length}` : "Fewer", () => { allMetrics = !allMetrics; drawHead(); }, { quiet: true, "aria-expanded": String(!few) })),
      compact && rec.checks?.length > 0 && checkFold(rec.checks));
    if (live) progress(rec);
  };
  const progress = s => {
    const p = s.progress || 0;
    bar.dataset.idle = String(!p);
    bar.firstChild.style.width = `${Math.round(p * 1000) / 10}%`;
    bar.setAttribute("role", "progressbar"); bar.setAttribute("aria-label", "Progress");
    if (p) bar.setAttribute("aria-valuenow", Math.round(p * 100)); else bar.removeAttribute("aria-valuenow");
    msg.textContent = [p ? `${Math.round(p * 100)} %` : "", s.message || (s.status === "queued" ? "Waiting for a free slot" : "")].filter(Boolean).join(" · ");
  };
  let asked = 0;
  const load = async () => {
    const mine = ++asked;
    try {
      const r = await action("get_run", { project, run: id }, { signal });
      if (mine !== asked) return; // a newer answer is on its way

      rec = r;
      if (!r.kind && !r.views?.length) live ||= livePane(project, id, { signal, onfirst: () => drawTabs() });
      drawHead(); drawTabs();
      if (!compact) inspector(side, project, rec);
      onrecord?.(rec);
    } catch (e) { if (e.name !== "AbortError" && !rec) fill(el, problem(e, () => location.reload())); }
  };
  on("run", s => {
    if (s.project !== project) return;
    if (!rec) return void (s.id === id && load()); // the first answer may already be old
    if (s.id === id) { if (running(s.status) && s.status === rec.status) { Object.assign(rec, { progress: s.progress, message: s.message }); progress(s); } else load(); }
    else if (s.parent === id && !rec.children?.includes(s.id)) load();
  }, signal);
  on("reset", load, signal);
  on("operations", () => { if (rec) { if (!compact) inspector(side, project, rec); onrecord?.(rec); } }, signal);
  fill(head, loading("Loading the run"));
  load();
  return { el, act: (n) => { const items = list(); if (items[n]) { chosen = items[n].key; show(chosen); } } };
}
export { facts };

const where = (project, d) => h("a", { href: `#/p/${project}/file/${d.file}${d.line ? "?line=" + d.line : ""}` }, d.file + (d.line ? `:${d.line}${d.column ? ":" + d.column : ""}` : ""));

const words = t => t.replace(/^<=/, "at most").replace(/^>=/, "at least").replace(/^</, "below").replace(/^>/, "above").replace(/^==/, "exactly").replace(/^between \[?(.*?),? (?:and )?(.*?)\]?$/, "between $1 and $2");
export const checkList = list => h("ul.checks", list.map(c => h("li", { data: { status: c.status } }, verdict(c.status), h("div", h("b", state.project?.requirements?.find(r => r.id === c.id && r.metric === c.metric)?.text || c.name.replace(/_/g, " ")), h("span.muted", ` ${c.actual ? (c.actual === "1" ? "1" : unit(c.actual)) + ", " : ""}wanted ${unit(words(c.expected))}${c.error && /^(within|==)/.test(c.expected) && parseFloat(c.error) > 1e-9 ? ` (off by ${c.error})` : ""}`), c.detail && h("p.muted.small", c.detail), c.source && h("p.muted.small", `Source: ${c.source}`)))));

function checkFold(list) {
  const n = s => list.filter(c => c.status === s).length, fail = n("fail"), open = n("unknown");
  return h("details.check-fold", { open: fail > 0 }, h("summary", h("span.status", { data: { tone: fail ? "bad" : open ? "warn" : "ok" } }, icon(fail ? "error" : open ? "info" : "check")), ` ${fail ? `${fail} of ${list.length} checks fail` : open ? `${open} of ${list.length} checks have no result` : list.length === 1 ? "The check passes" : `All ${list.length} checks pass`}`), checkList(list));
}

function artifacts(project, rec) {
  return h("div.table-wrap", h("table.data", h("thead", h("tr", ["File", "Size", "SHA-256", ""].map(t => h("th", { scope: "col" }, t)))), h("tbody", rec.artifacts.map(a => h("tr",
    h("td", h("a", { href: `#/p/${project}/run/${rec.id}/file/${a.path}` }, a.path)), h("td.num", bytes(a.bytes)), h("td", a.sha256 && hash(a.sha256)),
    h("td", h("a.ui-button.ui-icon-button", { href: runURL(project, rec.id, a.path, true), download: "", "aria-label": `Download ${a.path}`, data: { variant: "quiet", size: "sm" } }, icon("download"))))))));
}
export const hash = s => h("button.hash", { type: "button", title: `${s}\nClick to copy`, "aria-label": `${s.slice(0, 10)}, SHA-256, copy`, onclick: () => copy(s, ok => toast(ok ? "SHA-256 copied" : "The browser refused to copy.")) }, s.slice(0, 10));

function children(box, project, rec, signal) {
  const ids = rec.children, rows = new Map(ids.map(id => [id, state.runs.get(id)]));
  const body = h("tbody");
  const draw = () => fill(body, ids.map((id, i) => { const s = rows.get(id); return h("tr", h("td.num", s?.point ? String(s.point.value) : i + 1), h("td", s ? status(s.status, { check: s.check }) : "…"), h("td.num", s?.seconds != null ? seconds(s.seconds) : ""), h("td", h("a", { href: runHref(project, id) }, id))); }));
  fill(box, h("div.table-wrap", h("table.data", h("thead", h("tr", [rec.point?.param || "Value", "Status", "Time", "Run"].map(t => h("th", { scope: "col" }, t)))), body)));
  draw();
  on("run", s => { if (rows.has(s.id)) { rows.set(s.id, s); draw(); } }, signal);
}

/** A parameter value in words, with units from its schema; nested ones as lines. */
function value(v, s) {
  if (v === true || v === false) return v ? "yes" : "no";
  if (typeof v === "string" && v.length > 80) return h("pre.small", v);
  if (v === "" || v == null) return "–";
  if (typeof v !== "object") return withUnit(v, s?.unit);
  if (Array.isArray(v)) {
    if (!v.length) return "none";
    if (v.every(x => typeof x !== "object" || x === null)) return v.length > 24 ? `${v.length} values` : v.map(x => withUnit(x, s?.items?.unit)).join(", ");
    return h("div.nested", v.slice(0, 40).map(x => h("div", Array.isArray(x) || !x ? value(x, s?.items) : Object.entries(x).filter(([, y]) => y !== "" && y != null).map(([k, y], i) => [i ? ", " : "", h("span.muted", k), " ", typeof y === "object" ? JSON.stringify(y) : value(y, s?.items?.properties?.[k])]))), v.length > 40 && h("div.muted", `and ${v.length - 40} more`));
  }
  return h("div.nested", Object.entries(v).map(([k, x]) => { const q = s?.properties?.[k]; return h("div", h("span.muted", q ? titleOf(q, k) : k), " ", value(x, q)); }));
}

/** The record behind a result: enough to judge and repeat it. */
function inspector(el, project, r) {
  const row = (k, ...v) => v.some(x => x != null && x !== false && x !== "") ? h("div", h("dt", k), h("dd", v)) : null;
  const sec = (title, ...kids) => { const c = kids.flat().filter(Boolean); if (!c.length) return null; const key = "inspect." + title, d = h("details.sec", { open: memory.get(key, true) }, h("summary", title), c); d.addEventListener("toggle", () => memory.set(key, d.open)); return d; };
  const run = id => h("a", { href: runHref(project, id) }, id.slice(-13));
  const params = h("dl.kv");
  const drawParams = form => fill(params, Object.entries(r.resolved || r.params || {}).map(([k, v]) => {
    const s = form?.properties?.[k], asked = r.params?.[k], isDefault = asked === undefined;
    const text = value(v, s);
    return h("div", { title: k }, h("dt", s ? titleOf(s, k) : k), h("dd", text, isDefault ? h("span.tag", "default") : typeof asked === "string" && typeof v === "number" && h("span.muted", ` (${asked})`)));
  }));
  drawParams();
  if (operation(r.operation)) describe(r.operation).then(d => drawParams(d.form), () => {});
  const u = r.usage || {};
  fill(el,
    r.checks?.length ? sec("Checks", checkList(r.checks)) : null,
    r.warnings?.length ? sec("Warnings", h("ul.plain", r.warnings.map(w => h("li", icon("warning"), h("span", w))))) : null,
    sec("Record", h("dl.kv", row("Operation", h("code", r.operation || "–")), row("Study", r.study && h("a", { href: `#/p/${project}/study/${r.study}` }, r.study)), row("Started by", actor(r.actor), r.actor?.via && h("span.muted", ` via ${r.actor.via}`)),
      row("Created", new Date(r.created).toLocaleString()), row("Run id", h("span.mono", r.id)), row("Crimson", r.crimson), row("Isolation", r.sandbox),
      row("Part of", r.parent && run(r.parent)), row("Retry of", r.retryOf && run(r.retryOf)), row("Repeats", r.rerunOf && run(r.rerunOf)), row("Sweep value", r.point && `${r.point.param} = ${r.point.value}`), row("Files", h("a", { href: runURL(project, r.id, "run.json", true), download: "" }, "run.json")))),
    r.solvers?.length ? sec("Solvers", h("dl.kv", r.solvers.map(s => h("div", h("dt", s.name), h("dd", s.version || "version unknown", h("div.muted.small.mono", s.path)))))) : null,
    Object.keys(r.resolved || r.params || {}).length ? sec("Parameters", params) : null,
    r.inputs?.length ? sec("Input files", h("dl.kv", r.inputs.map(i => h("div", h("dt", h("a", { href: `#/p/${project}/file/${i.path}` }, i.path)), h("dd", hash(i.sha256), h("span.muted", ` ${bytes(i.bytes)}`)))))) : null,
    r.assumptions?.length ? sec("Assumptions", h("ul.plain", r.assumptions.map(a => h("li", icon("info"), h("span", a))))) : null,
    u.processes ? sec("Resources", h("dl.kv", row("Wall time", seconds(u.wallMs / 1000)), row("CPU time", seconds((u.userCpuMs + u.sysCpuMs) / 1000)), row("Peak memory", bytes(u.maxRssKB * 1024)), row("Processes", String(u.processes)))) : null,
    r.legacy && h("p.note.pad", "This run comes from an older Crimson and has less detail."));
}
