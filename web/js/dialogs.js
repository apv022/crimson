// Small dialogs built from fields, and the new project dialog.

import { action } from "./api.js";
import { button, h, iconButton } from "./dom.js";
import { open } from "../vendor/uikit/js/dialog.js";
import { toast } from "./notify.js";
import { isOwner, loadProjects, state } from "./store.js";

/** A dialog with body nodes. Returns {dialog, close}. onsubmit may throw to keep it open. */
export function dialog({ title, body, ok = "Save", onsubmit, wide, cls }) {
  const id = "d" + Math.random().toString(36).slice(2, 8), err = h("p.field-error", { hidden: true, role: "alert" });
  const go = ok && h("button.ui-button", { type: "submit", data: { variant: "primary" } }, ok);
  const form = h("form", { novalidate: true, onsubmit: async e => {
    e.preventDefault();
    if (!onsubmit || go.getAttribute("aria-busy")) return;
    go.setAttribute("aria-busy", "true"); err.hidden = true;
    try { await onsubmit(); d.close("ok"); } catch (x) { err.textContent = x.message; err.hidden = false; }
    go.removeAttribute("aria-busy");
  } }, h("div.ui-dialog-header", h("h2", { id }, title), iconButton("close", "Close", () => d.close(), { data: { uiTip: "off" } })), h("div.ui-dialog-body", body, err),
    ok && h("div.ui-dialog-footer", button("Cancel", () => d.close(), { small: false, quiet: true }), go));
  const d = h("dialog.ui-dialog", { "aria-labelledby": id, class: cls, data: { size: wide ? "wide" : null, uiCompactSheet: "" } }, form);
  d.addEventListener("close", () => setTimeout(() => d.remove(), 0));
  document.body.append(d);
  open(d);
  return { dialog: d, close: () => d.close() };
}

export const input = (label, props = {}, hint) => { const i = h("input.ui-input", { autocomplete: "off", ...props }); return { el: h("label.field", h("span.field-label", label), i, hint && h("span.field-hint", hint)), input: i }; };

export async function askText({ title, label, value = "", hint, ok }) {
  return new Promise(done => {
    let out = null;
    const f = input(label, { value }, hint);
    const { dialog: d } = dialog({ title, body: f.el, ok, onsubmit: async () => { if (!f.input.value.trim()) throw new Error("Type something first."); out = f.input.value.trim(); } });
    f.input.focus(); f.input.select();
    d.addEventListener("close", () => done(out));
  });
}

export function newProject(example = "") {
  const start = state.examples.find(e => e.id === example);
  const name = input("Name", { value: start?.name || "", maxlength: 80 });
  const pick = h("select.ui-select", { onchange: () => { const e = state.examples.find(x => x.id === pick.value); if (e && (!name.input.value || state.examples.some(x => x.name === name.input.value))) name.input.value = e.name; about.textContent = e?.description || ""; } },
    h("option", { value: "" }, "An empty project"), state.examples.map(e => h("option", { value: e.id, selected: e.id === example }, `Example: ${e.name}`)));
  const about = h("span.field-hint", start?.description || "");
  dialog({ title: "New project", ok: "Create project", body: [name.el, h("label.field", h("span.field-label", "Start from"), pick, about), h("p.muted.small", `It becomes a normal folder in ${state.home}.`)], onsubmit: async () => {
    const p = await action("project_create", { name: name.input.value, example: pick.value });
    await loadProjects();
    location.hash = `#/p/${p.id}`;
  } });
  name.input.focus();
}

export function openFolder() {
  const f = input("Folder on the computer running Crimson", { placeholder: "/home/you/projects/bracket" }, "Nothing in the folder runs or changes when it is opened.");
  dialog({ title: "Open a folder", ok: "Open", body: f.el, onsubmit: async () => { const p = await action("project_open", { path: f.input.value.trim() }); await loadProjects(); location.hash = `#/p/${p.id}`; } });
  f.input.focus();
}

export function projectSettings(p) {
  const trust = h("input", { type: "checkbox", role: "switch", class: "ui-switch", checked: !!p.agentCode, onchange: async () => { try { await action("project_trust", { project: p.id, agent_code: trust.checked }); p.agentCode = trust.checked; } catch (e) { trust.checked = !trust.checked; toast(e.message, { tone: "danger" }); } } });
  const d = dialog({ title: "Project settings", ok: "", body: [
    h("dl.kv", h("div", h("dt", "Name"), h("dd", p.name)), h("div", h("dt", "Folder"), h("dd.mono", p.path))),
    isOwner() && h("label.setting", h("span", h("b", "Agents may run code without asking"), h("span.field-hint", "Scripts and simulator decks that can run programs start without your approval in this project. Deleting always asks.")), trust),
    isOwner() && h("div.setting", h("span", h("b", "Remove from the list"), h("span.field-hint", "The folder and its files stay where they are.")), button("Remove", async () => { try { await action("project_forget", { project: p.id }); d.close(); await loadProjects(); location.hash = "#/"; } catch (e) { toast(e.message, { tone: "danger" }); } })),
  ] });
}
