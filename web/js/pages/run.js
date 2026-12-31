import { button, fill, h, icon, iconButton, menuButton, running } from "../dom.js";
import { act, facts, runPanel } from "../run.js";
import { memory } from "../store.js";
import { reportDialog } from "./runs.js";

export default function run(ctx) {
  const { project, args } = ctx.route, id = args[0];
  const title = h("h1", "Run"), meta = h("div.meta"), tools = h("div.row"), page = h("div.page.fill", { data: { inspector: memory.get("inspector", true) ? "on" : "off" } });
  let rec = null;
  const flip = iconButton("panel", "Show or hide the record", () => { const on = page.dataset.inspector !== "on"; page.dataset.inspector = on ? "on" : "off"; memory.set("inspector", on); flip.setAttribute("aria-pressed", String(on)); }, { "aria-pressed": String(page.dataset.inspector === "on"), class: "only-wide" });
  const panel = runPanel(project, id, { signal: ctx.signal, tab: ctx.route.query.get("tab") || "", onrecord: r => {
    rec = r;
    ctx.title(r.title);
    title.textContent = r.title;
    fill(meta, facts(r));
    const live = running(r.status), again = !r.legacy && !(r.kind && !r.study);
    fill(tools,
      again && !live && button("Run again", () => act.again("retry", project, id), { icon: "rerun", title: "Run again with the project's current files" }),
      r.study && h("a.ui-button", { href: `#/p/${project}/study/${r.study}`, data: { size: "sm" } }, icon("study"), h("span", "Study")),
      menuButton(iconButton("more", "More", null, { data: { uiAlign: "end" } }), "Run", () => [
        again && !live && !r.kind && { label: "Reproduce from the saved inputs", icon: "rerun", run: () => act.again("rerun", project, id) },
        !live && { label: "Compare with other runs", icon: "compare", run: () => { location.hash = `#/p/${project}/runs`; } },
        !live && { label: "Write a report", icon: "report", run: () => reportDialog(project, [id]) },
        r.views?.length && { label: "Save all data as CSV", icon: "table", run: () => act.export(project, id, "csv") },
        !live && { label: "Save the whole run as a zip", icon: "folder", run: () => act.export(project, id, "zip") },
        live ? { label: "Cancel", icon: "stop", run: () => act.cancel(project, id) } : null,
        !live && { label: "Delete run", icon: "trash", danger: true, run: async () => { if (await act.remove(project, id, r.title)) location.hash = `#/p/${project}/runs`; } },
      ].filter(x => x !== false && x !== undefined && x !== 0)), flip);
  } });
  page.append(h("header.page-head.slim", h("div.grow", title, meta), tools), panel.el);
  ctx.el.append(page);
  ctx.keys = { cancel: () => rec && running(rec.status) && act.cancel(project, id), run: () => rec && !running(rec.status) && !rec.legacy && act.again("retry", project, id), digit: panel.act };
}
