// Code cells in the project's persistent interpreter. Cells are kept in this
// browser; saving writes a normal script with "# %%" between the cells.

import { action } from "../api.js";
import { button, debounce, empty, fill, h, iconButton, seconds } from "../dom.js";
import { askText } from "../dialogs.js";
import { editor } from "../editor.js";
import { known, memory, state } from "../store.js";
import { viewPanel } from "../views/index.js";
import { toast } from "../notify.js";

const MARK = { python: "# %%", julia: "# %%", octave: "%%" }, EXT = { python: "py", julia: "jl", octave: "m" };
const live = new Map(); // project/lang -> cells with their output, while the page lives

export default async function notebook(ctx) {
  await known();
  const { project, args, query } = ctx.route, usable = state.kernels.filter(k => !k.missing);
  ctx.title("Notebook");
  if (!state.kernels.length) return ctx.el.append(empty("notebook", "No interpreters in this build", "Python, Octave and Julia kernels appear here when this Crimson has them."));
  const lang = args[0] || memory.get("lang", usable[0]?.id || state.kernels[0].id), k = state.kernels.find(x => x.id === lang), slot = `${project}/${lang}`, mark = MARK[lang] || "# %%";
  if (k) memory.set("lang", lang);
  const pick = h("div.seg", { role: "group", "aria-label": "Language" }, state.kernels.map(x => h("a", { href: `#/p/${project}/notebook/${x.id}`, "aria-current": x.id === lang ? "true" : null, class: x.missing ? "off" : "", title: x.missing || null }, x.title)));
  if (!k || k.missing) return ctx.el.append(h("div.page", h("header.page-head", h("h1", "Notebook"), pick), empty("wrench", `${k?.title || lang} is not ready`, k?.missing || "This build has no such kernel.", h("a.ui-button", { href: "#/tools" }, "Tools on this computer"))));

  let cells = live.get(slot) || memory.get("cells." + slot, [""]).map(code => ({ code })), from = null, busy = null;
  if (query.get("file")) {
    try { const f = await action("read_file", { project, path: query.get("file") }); from = query.get("file"); cells = split(f.text || "", mark).map(code => ({ code })); } catch (e) { toast(e.message, { tone: "danger" }); }
  }
  if (!cells.length) cells = [{ code: "" }];
  live.set(slot, cells);
  const keep = debounce(() => memory.set("cells." + slot, cells.map(c => c.code)), 400);
  const box = h("div.cells"), vars = h("aside.vars", { "aria-label": "Variables" }), stop = button("Stop", () => action("kernel_interrupt", { project, language: lang }).catch(e => toast(e.message, { tone: "danger" })), { icon: "stop", disabled: true });
  const varList = list => fill(vars, h("h2", "Variables"), list?.length ? h("div.table-wrap", h("table.data", h("thead", h("tr", ["Name", "Type", "Value"].map(t => h("th", { scope: "col" }, t)))), h("tbody", list.map(v => h("tr", { title: v.summary }, h("td.mono", v.name), h("td.muted", [v.type, v.shape].filter(Boolean).join(" ")), h("td.mono.clip", v.summary)))))) : h("p.muted.small", "Names you define appear here."));

  const output = c => {
    c.leave?.abort(); c.leave = new AbortController();
    ctx.signal.addEventListener("abort", () => c.leave.abort());
    const r = c.reply;
    fill(c.out, r && [r.stdout && h("pre.output", r.stdout), r.error && h("pre.output.err", r.error), (r.views || []).map(v => viewPanel(v, { project, signal: c.leave.signal, wheel: false })), !r.stdout && !r.error && !r.views?.length && h("p.muted.small", "No output")]);
    c.info.textContent = r ? seconds(r.seconds) : "";
  };
  const run = async (c, next) => {
    if (busy) return toast("A cell is still running.");
    busy = c; c.el.dataset.busy = "true"; stop.disabled = false; c.info.textContent = "running";
    try { c.reply = await action("kernel_run", { project, language: lang, code: c.ed.value }); varList(c.reply.variables); live.vars ||= {}; live.vars[slot] = c.reply.variables; } catch (e) { c.reply = { error: e.message, seconds: 0 }; }
    busy = null; delete c.el.dataset.busy; stop.disabled = true;
    output(c);
    if (next) { const i = cells.indexOf(c); if (i === cells.length - 1) insert(i + 1); else cells[i + 1].ed.focus(); }
    return !c.reply.error;
  };
  const insert = i => { const c = { code: "" }; cells.splice(i, 0, c); const el = cell(c); i ? cells[i - 1].el.after(el) : box.prepend(el); keep(); c.ed.focus(); };
  const cell = c => {
    c.ed = editor({ text: c.code, kind: lang, minLines: 2, maxLines: 30, label: "Cell", onchange: v => { c.code = v; keep(); } });
    c.out = h("div.cell-out", { "aria-live": "polite" }); c.info = h("span.muted.small.num");
    c.el = h("section.cell", { "aria-label": "Cell", onkeydown: e => { if (e.key === "Enter" && (e.shiftKey || e.ctrlKey || e.metaKey)) { e.preventDefault(); e.stopPropagation(); run(c, e.shiftKey); } } },
      h("div.cell-bar", iconButton("run", "Run this cell (Ctrl+Enter)", () => run(c)), c.info, h("span.grow"), iconButton("plus", "Add a cell below", () => insert(cells.indexOf(c) + 1)), iconButton("trash", "Remove this cell", () => { if (cells.length === 1) { c.ed.set(""); c.code = ""; c.reply = null; output(c); return keep(); } const i = cells.indexOf(c); cells.splice(i, 1); c.leave?.abort(); c.el.remove(); keep(); cells[Math.min(i, cells.length - 1)].ed.focus(); })), c.ed.el, c.out);
    output(c);
    return c.el;
  };
  const runAll = async () => { for (const c of [...cells]) if (c.ed.value.trim() && !await run(c)) break; };
  const reset = async () => { try { await action("kernel_reset", { project, language: lang }); varList([]); toast("Variables cleared"); } catch (e) { toast(e.message, { tone: "danger" }); } };
  const save = async () => {
    const path = from || await askText({ title: "Save as a script", label: "Path in the project", value: `scripts/notebook.${EXT[lang] || "txt"}`, ok: "Save" });
    if (!path) return;
    try { await action("write_file", { project, path, text: cells.map((c, i) => (i ? `\n${mark}\n` : "") + c.ed.value.replace(/\n+$/, "") + "\n").join("") }); from = path; name.textContent = path; toast(`Saved ${path}`); } catch (e) { toast(e.message, { tone: "danger" }); }
  };
  const name = h("span.muted.mono.small", from || "");
  ctx.el.append(h("div.page", h("header.page-head", h("div.row", h("h1", "Notebook"), pick, name), h("div.row", stop, button("Run all", runAll, { icon: "run", primary: true }), button("Save", save, { icon: "save" }), button("Clear variables", reset, { icon: "undo", quiet: true }))),
    h("div.notebook", h("div.stack", box, button("Add a cell", () => insert(cells.length), { icon: "plus", quiet: true })), vars)));
  box.append(...cells.map(cell));
  varList(live.vars?.[slot]);
  ctx.keys = { save, run: () => { const c = cells.find(x => x.el.contains(document.activeElement)); if (c) run(c); } };
}
const split = (text, mark) => { const out = [[]]; for (const l of text.replace(/\n$/, "").split("\n")) l.startsWith(mark) ? out.push(l.slice(mark.length).trim() ? [mark[0] + " " + l.slice(mark.length).trim()] : []) : out.at(-1).push(l); return out.map(l => l.join("\n").replace(/^\n+|\n+$/g, "")).filter((c, i, a) => c || a.length === 1); };
