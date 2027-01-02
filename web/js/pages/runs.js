import { action } from "../api.js";
import { button, debounce, fill, h, loading, problem, running } from "../dom.js";
import { dialog, input } from "../dialogs.js";
import { runList } from "../runlist.js";
import { on, state } from "../store.js";
import { loadScene } from "../experiment.js";
import { toast } from "../notify.js";
import { confirm } from "../../vendor/uikit/js/dialog.js";
import { viewPanel } from "../views/index.js";

export function reportDialog(project, runs = []) {
  const title = input("Title", { value: state.project?.name ? `${state.project.name}` : "" }), notes = h("textarea.ui-textarea", { rows: 5, placeholder: "What you found, in your own words. Shown first." });
  dialog({ title: "Write a report", ok: "Write report", body: [title.el, h("label.field", h("span.field-label", "Summary"), notes), h("p.muted.small", runs.length ? `Covers the ${runs.length} selected runs and the requirements.` : "Covers the latest runs and the requirements. The files go into reports/.")], onsubmit: async () => {
    const r = await action("report", { project, title: title.input.value, notes: notes.value, ...(runs.length ? { runs } : {}) });
    location.hash = `#/p/${project}/file/${r.html}`;
  } });
  title.input.focus();
}

export default function runs(ctx) {
  ctx.title("Runs");
  const id = ctx.route.project, picked = new Set(), bar = h("div.row"), f = { text: "", status: "", who: "" };
  const match = s => (!f.text || `${s.title} ${s.study || ""} ${s.operation} ${s.id}`.toLowerCase().includes(f.text)) && (!f.who || (f.who === "person") === (s.actor?.kind === "person")) &&
    (!f.status || (f.status === "live" ? running(s.status) : f.status === "bad" ? s.status !== "succeeded" && !running(s.status) : f.status === "check" ? s.check === "fail" : s.status === "succeeded"));
  const list = runList({ signal: ctx.signal, filter: match, select: picked, onselect: () => tools() });
  const tools = () => {
    for (const x of picked) if (!state.runs.has(x)) picked.delete(x);
    const n = picked.size, ids = [...picked];
    fill(bar, h("span.muted.small", n ? `${n} selected` : "Tick runs to compare them"),
      button("Compare", () => { location.hash = `#/p/${id}/compare/${ids.join(",")}`; }, { icon: "compare", primary: n > 1, disabled: n < 2 || n > 12, title: n > 12 ? "At most 12 runs" : null }),
      button("Report", () => reportDialog(id, ids), { icon: "report", disabled: !n }),
      button("Delete", async () => { if (!await confirm({ title: `Delete ${n === 1 ? "this run" : `these ${n} runs`}?`, body: "Their results and files are removed for good.", confirmLabel: "Delete", tone: "danger" })) return; for (const run of ids) try { await action("delete_run", { project: id, run }); picked.delete(run); } catch (e) { toast(e.message, { tone: "danger" }); break; } tools(); }, { icon: "trash", quiet: true, disabled: !n }));
  };
  const redraw = debounce(() => list.draw(), 80);
  const select = (label, key, opts) => h("select.ui-select.mini", { "aria-label": label, onchange: e => { f[key] = e.target.value; list.draw(); } }, opts.map(([v, t]) => h("option", { value: v }, t)));
  ctx.el.append(h("div.page", h("header.page-head", h("h1", "Runs"), bar), h("div.filters", h("input.ui-input", { type: "search", placeholder: "Filter by title, study or operation", "aria-label": "Filter runs", oninput: e => { f.text = e.target.value.toLowerCase(); redraw(); } }),
    select("Status", "status", [["", "Any status"], ["live", "Running"], ["ok", "Done"], ["check", "Check failed"], ["bad", "Did not finish"]]), select("Started by", "who", [["", "Anyone"], ["person", "You"], ["agent", "Agents"]])), list.el));
  on("runs", tools, ctx.signal);
  tools();
}

export async function compare(ctx) {
  ctx.title("Compare runs");
  const project = ctx.route.project, ids = (ctx.route.args[0] || "").split(",").filter(Boolean), body = h("div.stack", loading("Comparing"));
  ctx.el.append(h("div.page", h("header.page-head", h("h1", "Compare runs"), h("div.row", h("a.ui-button", { href: `#/p/${project}/runs`, data: { size: "sm" } }, "Choose runs"), button("Report", () => reportDialog(project, ids), { icon: "report" }))), body));
  try {
    const r = await action("compare", { project, runs: ids }, { signal: ctx.signal });
    const motion = h("div.scene-slot");
    fill(body, runList({ filter: s => ids.includes(s.id), signal: ctx.signal }).el, motion, r.views.length ? r.views.map(v => viewPanel(v, { project, signal: ctx.signal, wheel: false })) : h("p.muted", "These runs have no metrics or plots in common."));
    // Runs with a 3-D scene play together: the first one solid, the others as ghosts.
    const moving = [];
    for (const id of ids) { const o = await loadScene(project, id, { signal: ctx.signal }); if (o.view && moving.push(o) === 6) break; }
    if (moving.length > 1) motion.replaceWith(viewPanel({ ...moving[0].view, title: "The motions over one another" }, { project, run: moving[0].rec.id, rec: moving[0].rec, ghosts: moving.slice(1).map(o => o.rec.id), signal: ctx.signal, wheel: false }));
  } catch (e) { if (e.name !== "AbortError") fill(body, problem(e)); }
}
