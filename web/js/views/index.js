// Turns any result view into a panel: title, controls, export, full screen.

import { action, runURL } from "../api.js";
import { copy, download, empty, h, icon, iconButton, menuButton, problem, slug } from "../dom.js";
import { state } from "../store.js";
import { toast } from "../notify.js";
import { animView } from "./anim.js";
import { fieldView } from "./field.js";
import { meshView } from "./mesh.js";
import { plotView } from "./plot.js";
import { sceneView } from "./scene.js";
import { tableView } from "./table.js";

const KINDS = { plot: plotView, field: fieldView, mesh: meshView, anim: animView, table: tableView, image: imageView, text: textView, scene: sceneView };
export const viewIcon = t => ({ plot: "plot", field: "field", mesh: "mesh", anim: "anim", table: "table", image: "image", text: "text", scene: "mesh" })[t] || "file";

const src = (view, ctx) => ctx.run && runURL(ctx.project, ctx.run, view.file);

function imageView(view, ctx) {
  const url = src(view, ctx);
  if (!url) return { el: empty("image", "Nothing to show", "This picture belongs to a run.") };
  let big = false;
  const img = h("img", { src: url, alt: view.title, onerror: () => img.replaceWith(empty("image", "The picture could not be read", view.file)) });
  const el = h("div.view-image", { onclick: () => { big = !big; el.classList.toggle("full", big); } }, img);
  return { el, file: url + "?download=1" };
}

function textView(view, ctx) {
  const pre = h("pre.output", { tabindex: 0 });
  if (view.text || !view.file) pre.textContent = view.text || "(empty)";
  else {
    pre.textContent = "Loading…";
    fetch(src(view, ctx), { signal: ctx.signal }).then(r => r.ok ? r.text() : Promise.reject(new Error("The file could not be read."))).then(t => { pre.textContent = t.length > 2e6 ? t.slice(0, 2e6) + "\n… (download the file for the rest)" : t; }, e => { if (e.name !== "AbortError") pre.textContent = e.message; });
  }
  return { el: pre, copy: () => pre.textContent, file: view.file && src(view, ctx) + "?download=1" };
}

const save = async (project, path, data) => {
  const text = typeof data === "string" ? { text: data } : { base64: await new Promise((ok, no) => { const r = new FileReader(); r.onload = () => ok(r.result.split(",")[1]); r.onerror = no; r.readAsDataURL(data); }) };
  await action("write_file", { project, path, ...text });
};

/** ctx: {project, run, rec: the run record, signal, wheel, title: show the title}. */
export function viewPanel(view, ctx = {}) {
  let v;
  try {
    if (!KINDS[view.type]) throw new Error(`This version of the page cannot show a “${view.type}” view.`);
    if (!["image", "text"].includes(view.type) && !view[view.type]) throw new Error("The view has no data.");
    v = KINDS[view.type](view, ctx);
    ctx.onview?.(v);
  } catch (e) { return h("div.view", problem(e)); }
  const name = `${slug(view.title)}${ctx.run ? "-" + ctx.run.slice(-6) : ""}`, project = ctx.project || state.id;
  const TYPES = { png: "image/png", svg: "image/svg+xml", csv: "text/csv" };
  const run = fn => async () => { try { await fn(); } catch (e) { toast(e.message || "The export failed.", { tone: "danger" }); } };
  const items = () => [
    ...Object.entries(v.exports || {}).map(([k, make]) => ({ label: `Download ${k.toUpperCase()}`, icon: "download", run: run(async () => download(`${name}.${k}`, await make(), TYPES[k])) })),
    v.file && { label: "Download the file", icon: "download", run: () => { const a = h("a", { href: v.file, download: "" }); document.body.append(a); a.click(); a.remove(); } },
    v.copy && { label: "Copy the text", icon: "copy", run: () => copy(v.copy(), ok => toast(ok ? "Copied" : "The browser refused to copy.")) },
    ...(v.exports && project ? [null, ...Object.entries(v.exports).map(([k, make]) => ({ label: `Save ${k.toUpperCase()} in the project`, icon: "folder", run: run(async () => { const path = `reports/${name}.${k}`; await save(project, path, await make()); toast(`Saved ${path}`, { action: { label: "Open", onAction: () => { location.hash = `#/p/${project}/file/${path}`; } } }); }) }))] : []),
  ].filter(x => x !== undefined && x !== false && x !== "");
  const panel = h("section.view", { "aria-label": view.title, data: { type: view.type } });
  const full = iconButton("expand", "Full screen", () => {
    const on = panel.classList.toggle("is-full");
    full.setAttribute("aria-label", on ? "Leave full screen" : "Full screen");
    full.setAttribute("aria-pressed", String(on));
    document.body.classList.toggle("has-full", on);
    v.chart?.draw?.();
  }, { "aria-keyshortcuts": "f", "aria-pressed": "false", class: "full-toggle" });
  const toggles = (v.toggles || []).map(t => h("button.chip", { type: "button", "aria-pressed": String(t.on()), onclick: e => { t.set(!t.on()); e.currentTarget.setAttribute("aria-pressed", String(t.on())); } }, t.label));
  const choices = (v.choices || []).map(c => h("select.ui-select.mini", { "aria-label": c.label, title: c.label, onchange: e => { c.set(e.target.value); if (c.momentary) e.target.value = ""; } },
    Object.entries(c.options).sort(([a], [b]) => (a === "") === (b === "") ? 0 : a === "" ? -1 : 1).map(([k, label]) => h("option", { value: k, selected: k === c.value(), hidden: c.momentary && k === "" }, label))));
  const exp = items().length ? menuButton(iconButton("download", "Export", null, { data: { uiAlign: "end" } }), "Export", items) : null;
  panel.append(h("header.view-bar", ctx.title !== false && h("h2", icon(viewIcon(view.type)), h("span", view.title)), v.tools, h("div.view-tools", choices, toggles,
    v.chart && [iconButton("minus", "Zoom out", () => v.chart.zoom(1.3)), iconButton("plus", "Zoom in", () => v.chart.zoom(1 / 1.3)), iconButton("fit", "Show everything", () => v.chart.reset())], exp, full)), v.el);
  if (v.software) panel.append(h("p.note", "This browser has no WebGL, so the 3D view is drawn more slowly."));
  ctx.signal?.addEventListener("abort", () => { if (panel.classList.contains("is-full")) document.body.classList.remove("has-full"); });
  return panel;
}
