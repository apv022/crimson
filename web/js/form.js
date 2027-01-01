// Forms made from an operation's parameter schema (internal/schema). The
// value keeps what the person typed ("4.7 kohm"); the server converts it.

import { action } from "./api.js";
import { bytes, h, icon, iconButton, unit, withUnit, add, button } from "./dom.js";
import { editor } from "./editor.js";
import { files, on, state } from "./store.js";
import { toast } from "./notify.js";

const names = s => [...(s.order || []), ...Object.keys(s.properties || {}).filter(k => !s.order?.includes(k)).sort()];
const isNum = s => ["number", "integer", "quantity"].includes(s?.type);
const isAny = s => !s?.type || s.type === "any"; // a number, or text such as "4.7 uF"
const scalar = s => isNum(s) || isAny(s) || s?.type === "boolean" || (s?.type === "string" && !["code", "multiline", "file", "dir"].includes(s.format));
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
const clone = v => v === undefined ? undefined : JSON.parse(JSON.stringify(v));
export const titleOf = (s, name) => s.title || name.replace(/_/g, " ").replace(/^./, c => c.toUpperCase());
const typed = (s, text) => { const t = text.trim(); if (!t) return undefined; const n = Number(t); return isNaN(n) ? t : n; };
const shown = v => v == null ? "" : typeof v === "object" ? JSON.stringify(v) : String(v);

/** schemaForm({schema, value, onchange, readonly, signal}) */
export function schemaForm({ schema, value, onchange, signal, project = state.id }) {
  const root = clone(value) || {}, fields = new Map(); // path -> {el, error(), resolved()}
  const changed = () => onchange?.(root);
  const ctx = { fields, changed, signal, project };
  const el = h("div.form", group(ctx, schema, root, ""));
  return {
    el,
    value: () => root,
    /** Show an error at a path, or clear with null. Returns false when no field matches. */
    error(path, message) {
      for (const f of fields.values()) f.error(null);
      if (!path) return true;
      let p = path;
      while (p) { if (fields.has(p)) { fields.get(p).error(message); return true; } const cut = Math.max(p.lastIndexOf("."), p.lastIndexOf("[")); p = cut < 0 ? "" : p.slice(0, cut); }
      return false;
    },
    /** Titles of required parameters that are still empty. */
    missing: () => lacking(schema, root),
    resolved(r) { for (const [p, f] of fields) f.resolved?.(r && lookup(r, p)); },
    focus(path) { fields.get(path)?.focus(); },
  };
}
function lacking(schema, v) {
  return names(schema).flatMap(k => {
    const s = schema.properties[k], x = v?.[k] ?? s.default;
    if (x === undefined || x === "") return schema.required?.includes(k) ? [titleOf(s, k)] : [];
    return s.type === "object" && s.properties ? lacking(s, x) : [];
  });
}
const lookup = (v, path) => path.split(/[.[\]]+/).filter(Boolean).reduce((o, k) => o?.[k], v);

function group(ctx, schema, model, path, inList) {
  const basic = [], advanced = [], unused = [];
  for (const k of names(schema)) {
    const s = schema.properties[k], p = path ? `${path}.${k}` : k;
    // In a list of parts, settings a part does not use are folded away.
    const idle = inList && !s.advanced && !schema.required?.includes(k) && s.type !== "boolean" && (model[k] === undefined || model[k] === "" || same(model[k], s.default));
    (s.advanced ? advanced : idle ? unused : basic).push(field(ctx, s, k, p, { get: () => model[k], set: v => { if (v === undefined) delete model[k]; else model[k] = v; ctx.changed(); } }, schema.required?.includes(k)));
  }
  if (!names(schema).length) return h("p.muted", "This operation has no parameters.");
  let fold = null;
  if (advanced.length) {
    fold = h("details.fold", h("summary", `Advanced (${advanced.length})`), h("div.fields", advanced));
    fold.addEventListener("fold:open", () => { fold.open = true; });
    // Say so when a folded field differs from its default.
    if (names(schema).some(k => schema.properties[k].advanced && model[k] !== undefined && !same(model[k], schema.properties[k].default))) fold.open = true;
  }
  return [h("div.fields", basic), unused.length > 0 && h("details.fold", h("summary", `More settings (${unused.length})`), h("div.fields", unused)), fold];
}

let n = 0;
function field(ctx, s, name, path, ref, required) {
  const id = `f${++n}`, title = titleOf(s, name);
  const err = h("p.field-error", { id: id + "e", hidden: true }), hint = h("p.field-hint", { id: id + "h", hidden: !s.description }, s.description);
  const f = { focus: () => (input.focus ? input : el.querySelector("input,select,textarea,button"))?.focus() };
  const reset = s.default !== undefined && ref ? iconButton("undo", `Back to the default (${s.type === "quantity" && typeof s.default === "number" ? withUnit(s.default, s.unit) : shown(s.default).slice(0, 40)})`, () => { ref.set(undefined); replace(); }, { class: "reset", hidden: true }) : null;
  const dirty = () => { if (reset) reset.hidden = ref.get() === undefined || same(ref.get(), s.default); };
  const store = { get: () => ref.get() === undefined ? clone(s.default) : ref.get(), set: v => { ref.set(v); dirty(); }, own: () => { if (ref.get() === undefined || ref.get() === null) ref.set(clone(s.default) ?? (s.type === "array" ? [] : {})); return ref.get(); } };
  const make = () => control(ctx, s, { id, path, title, required, store, f });
  let made = make(), input = made.input || made.el;
  const wide = made.wide, el = h("div.field", { data: { wide: wide || null, kind: s.type } });
  const label = made.group ? h("div.field-label", { id: id + "l" }, title, !required && s.default === undefined && h("span.opt", "optional"), reset) :
    h("div.field-label", h("label", { for: id }, title, required && s.default === undefined && h("span.req", { title: "Required" }, " *")), !required && s.default === undefined && s.type !== "boolean" && h("span.opt", "optional"), reset);
  add(el, label, made.el, hint, err);
  const replace = () => { const next = make(); made.el.replaceWith(next.el); made = next; input = next.input || next.el; dirty(); };
  f.error = msg => {
    err.hidden = !msg; err.textContent = msg || "";
    el.classList.toggle("bad", !!msg);
    if (input.setAttribute) { msg ? input.setAttribute("aria-invalid", "true") : input.removeAttribute("aria-invalid"); input.setAttribute("aria-describedby", msg ? id + "e" : id + "h"); }
    if (msg) el.closest("details.fold")?.dispatchEvent(new Event("fold:open"));
  };
  if (s.type === "quantity") f.resolved = v => {
    const t = ref.get(), own = typeof t === "string" ? t.replace(/^[\d.eE+\- ]+/, "") : "";
    made.suffix.textContent = typeof v === "number" && own && own !== s.unit ? `= ${withUnit(v, s.unit)}` : own ? "" : unit(s.unit);
  };
  ctx.fields.set(path, f);
  dirty();
  return el;
}

function control(ctx, s, o) {
  const { id, store, title, path } = o;
  if (s.type === "boolean") {
    const input = h("input", { id, type: "checkbox", role: "switch", class: "ui-switch", checked: !!store.get(), onchange: () => store.set(input.checked) });
    return { el: input, input };
  }
  if (s.enum?.length) {
    const cur = store.get() ?? "";
    const input = h("select.ui-select", { id, onchange: () => store.set(input.value || undefined) }, !s.enum.includes(cur) && h("option", { value: cur }, cur || "Choose…"), s.enum.map(v => h("option", { value: v, selected: v === cur }, v || "(none)")));
    return { el: input, input };
  }
  if (s.type === "string" && (s.format === "file" || s.format === "dir")) return filePicker(ctx, s, o);
  if (s.type === "string" && s.format === "code") {
    const ed = editor({ text: store.get() || "", kind: s.language, minLines: 5, maxLines: 24, label: title, onchange: v => store.set(v || undefined) });
    ed.input.id = id;
    return { el: ed.el, input: ed.input, wide: true };
  }
  if (s.type === "string" && s.format === "multiline") {
    const input = h("textarea.ui-textarea", { id, rows: 3, value: store.get() || "", oninput: () => store.set(input.value || undefined) });
    return { el: input, input, wide: true };
  }
  if (isNum(s)) {
    const input = h("input.ui-input", { id, type: "text", inputmode: s.type === "quantity" ? null : "decimal", autocomplete: "off", spellcheck: "false", value: shown(store.get()), oninput: () => store.set(typed(s, input.value)) });
    const suffix = h("span.suffix", unit(s.unit) || "");
    return { el: h("div.with-suffix", input, suffix), input, suffix };
  }
  if (s.type === "string") {
    const input = h("input.ui-input", { id, type: "text", autocomplete: "off", value: store.get() || "", oninput: () => store.set(input.value || undefined) });
    return { el: input, input };
  }
  if (s.type === "object" && names(s).length) {
    const el = h("fieldset.sub", { "aria-labelledby": id + "l" }, group(ctx, s, proxy(store), path));
    return { el, wide: true, group: true };
  }
  if (s.type === "array") return arrayField(ctx, s, o);
  const now = store.get();
  if (isAny(s) && (now == null || typeof now !== "object")) {
    const input = h("input.ui-input", { id, type: "text", autocomplete: "off", spellcheck: "false", value: shown(now), oninput: () => store.set(loose(input.value)) });
    return { el: input, input };
  }
  if (s.type === "object" && Object.values(now || {}).every(v => typeof v !== "object")) {
    const input = h("textarea.ui-textarea.mono", { id, rows: Math.max(2, Object.keys(now || {}).length), spellcheck: "false", placeholder: "name = value, one per line", value: Object.entries(now || {}).map(([k, v]) => `${k} = ${v}`).join("\n"), oninput: () => {
      const pairs = input.value.split("\n").map(l => l.trim()).filter(Boolean).map(l => { const i = l.indexOf("="); return i < 1 ? null : [l.slice(0, i).trim(), loose(l.slice(i + 1))]; });
      if (pairs.includes(null)) return o.f.error("Write each line as name = value.");
      o.f.error(null);
      store.set(pairs.length ? Object.fromEntries(pairs) : undefined);
    } });
    return { el: input, input, wide: true };
  }
  return jsonField(s, o);
}
/** Text to a number, a truth value, JSON or just the text. */
function loose(text) {
  const t = text.trim();
  if (!t) return undefined;
  if (/^(true|false)$/.test(t)) return t === "true";
  if (/^[[{"]/.test(t)) try { return JSON.parse(t); } catch { /* text it is */ }
  return isNaN(Number(t)) ? t : Number(t);
}

/** An object that is only written into its parent when something in it changes. */
function proxy(store) {
  return new Proxy({}, {
    get: (_, k) => store.get()?.[k],
    set: (_, k, v) => { const o = store.own(); o[k] = v; return true; },
    deleteProperty: (_, k) => { const o = store.own(); delete o[k]; return true; },
  });
}

function jsonField(s, { id, store, f }) {
  const input = h("textarea.ui-textarea.mono", { id, rows: 3, spellcheck: "false", placeholder: "JSON", value: store.get() === undefined ? "" : JSON.stringify(store.get(), null, 2), oninput: () => {
    const t = input.value.trim();
    if (!t) { f.error(null); return store.set(undefined); }
    try { store.set(JSON.parse(t)); f.error(null); } catch (e) { f.error("Not valid JSON: " + e.message); }
  } });
  return { el: input, input, wide: true };
}

function filePicker(ctx, s, { id, store }) {
  const dir = s.format === "dir";
  const input = h("select.ui-select", { id, onchange: () => { store.set(input.value || undefined); link(); } });
  const open = h("a.ui-button.ui-icon-button", { "aria-label": "Open the file", data: { variant: "quiet", size: "sm" } }, icon("external"));
  const link = () => { open.hidden = dir || !input.value; open.href = `#/p/${ctx.project}/file/${input.value}`; };
  const list = () => {
    const cur = store.get() || "", all = files(), ext = s.extensions || [];
    let paths = dir ? [...new Set(all.map(x => x.path.split("/").slice(0, -1).join("/")).filter(Boolean))].sort() : all.filter(x => !ext.length || ext.some(e => x.path.toLowerCase().endsWith(e.toLowerCase()))).map(x => x.path);
    if (cur && !paths.includes(cur)) paths = [cur, ...paths];
    input.replaceChildren(h("option", { value: "" }, paths.length ? "Choose from the project…" : `No ${ext.join(" or ") || (dir ? "folders" : "files")} in this project yet`), ...paths.map(p => h("option", { value: p, selected: p === cur }, p)));
    link();
  };
  list();
  on("files", list, ctx.signal);
  const up = h("input", { type: "file", hidden: true, accept: (s.extensions || []).join(",") || null, onchange: async () => { if (!up.files[0]) return; const p = await upload(ctx.project, up.files[0], "data"); if (p) { store.set(p); list(); } up.value = ""; } });
  return { el: h("div.file-field", input, open, !dir && iconButton("upload", "Add a file from this device", () => up.click()), up), input, wide: true };
}

/** Copy a file from this device into the project. Never replaces one. */
export async function upload(project, file, folder) {
  if (file.size > 8 << 20) { toast(`${file.name} is ${bytes(file.size)}; the limit here is 8 MB. Copy it into the project folder instead.`, { tone: "danger" }); return null; }
  const path = (folder ? folder + "/" : "") + file.name.replace(/[^\w.() -]+/g, "_");
  try {
    const url = await new Promise((ok, no) => { const r = new FileReader(); r.onload = () => ok(r.result); r.onerror = () => no(new Error("The file could not be read.")); r.readAsDataURL(file); });
    const base64 = url.slice(url.indexOf(",") + 1);
    await action("write_file", { project, path, create_only: true, ...(base64 && file.size ? { base64 } : { text: "" }) });
    toast(`Added ${path}`);
    return path;
  } catch (e) { toast(e.message, { tone: "danger" }); return null; }
}

function arrayField(ctx, s, o) {
  const { id, store, title, path } = o, item = s.items || {};
  if (scalar(item) && item.type !== "boolean" && !item.enum) {
    const list = isNum(item), input = h("input.ui-input", { id, type: "text", autocomplete: "off", spellcheck: "false", placeholder: list ? "1, 2, 3" : "one, two", value: (store.get() || []).map(shown).join(", "), oninput: () => {
      const parts = input.value.split(item.type === "quantity" || !list ? /[,;\n]+/ : /[,;\s]+/).map(x => x.trim()).filter(Boolean);
      store.set(parts.length ? parts.map(x => list ? typed(item, x) : x) : undefined);
    } });
    const suffix = h("span.suffix", unit(item.unit) || "");
    return { el: unit(item.unit) ? h("div.with-suffix", input, suffix) : input, input, wide: (store.get() || []).length > 5 };
  }
  if (item.type === "array" && isNum(item.items)) {
    const input = h("textarea.ui-textarea.mono", { id, rows: Math.min(10, Math.max(2, (store.get() || []).length)), spellcheck: "false", wrap: "off", placeholder: "one row per line", value: (store.get() || []).map(r => (r || []).map(shown).join("  ")).join("\n"), oninput: () => {
      const rows = input.value.split("\n").map(l => l.trim()).filter(Boolean).map(l => l.split(item.items.type === "quantity" ? /[,;\t]+| {2,}/ : /[,;\s]+/).map(x => typed(item.items, x)).filter(x => x !== undefined));
      store.set(rows.length ? rows : undefined);
    } });
    return { el: input, input, wide: true };
  }
  // A list of anything else: one line per item when it is short, else a block.
  const props = item.type === "object" ? names(item) : null;
  const flat = props && props.length <= 6 && props.every(k => scalar(item.properties[k]) || item.properties[k].format === "file");
  const box = h("div.list-field", { "aria-labelledby": id + "l", role: "group" });
  const draw = () => {
    for (const k of [...ctx.fields.keys()]) if (k.startsWith(path + "[")) ctx.fields.delete(k);
    const list = store.get() || [];
    const at = i => ({ get: () => (store.get() || [])[i], set: v => { const own = store.own(); own[i] = v ?? null; store.set(own); } });
    const tools = i => h("div.row.tight", i > 0 && iconButton("chevron-up", `Move ${title} ${i + 1} up`, () => edit(l => l.splice(i - 1, 2, l[i], l[i - 1]))), iconButton("trash", `Remove ${title} ${i + 1}`, () => edit(l => l.splice(i, 1))));
    const edit = fn => { const own = store.own(); fn(own); store.set(own); draw(); };
    const row = i => {
      const st = at(i);
      if (!props) return h("div.list-item", field(ctx, { ...item, title: `${i + 1}` }, "", `${path}[${i}]`, st, true), tools(i));
      const model = new Proxy({}, { get: (_, k) => st.get()?.[k], set: (_, k, v) => { st.set({ ...st.get(), [k]: v }); return true; }, deleteProperty: (_, k) => { const c = { ...st.get() }; delete c[k]; st.set(c); return true; } });
      return flat ? null : h("div.list-item.block", h("div.block-head", h("b", [model.ref ?? model.name ?? model.id, model.kind ?? model.type].filter(x => typeof x === "string" && x).join(", ") || `${title} ${i + 1}`), tools(i)), group(ctx, item, model, `${path}[${i}]`, true));
    };
    if (flat && list.length) {
      const cell = (k, i) => { const st = at(i), sub = item.properties[k]; const f = field(ctx, sub, k, `${path}[${i}].${k}`, { get: () => st.get()?.[k], set: v => { const c = { ...st.get() }; if (v === undefined) delete c[k]; else c[k] = v; st.set(c); } }, item.required?.includes(k)); return h("td", f); };
      box.replaceChildren(h("div.table-wrap", h("table.edit-table", h("thead", h("tr", props.map(k => h("th", { scope: "col" }, titleOf(item.properties[k], k), item.properties[k].unit && h("span.muted", ` ${unit(item.properties[k].unit)}`))), h("th", h("span.ui-visually-hidden", "Actions")))), h("tbody", list.map((_, i) => h("tr", props.map(k => cell(k, i)), h("td", tools(i))))))));
    } else box.replaceChildren(...list.map((_, i) => row(i)));
    if (!list.length) box.append(h("p.muted.small", "None yet."));
    if (!s.maxItems || list.length < s.maxItems) box.append(button("Add", () => { edit(l => l.push(blank(item))); box.querySelectorAll("tr:last-child input, .list-item:last-of-type input")[0]?.focus(); }, { icon: "plus", quiet: true }));
  };
  draw();
  return { el: box, wide: true, group: true };
}
const blank = s => s.default !== undefined ? clone(s.default) : s.type === "object" ? Object.fromEntries(names(s).filter(k => s.properties[k].default !== undefined).map(k => [k, clone(s.properties[k].default)])) : s.type === "array" ? [] : s.type === "string" ? "" : isNum(s) ? 0 : null;

/** Parameters a sweep can vary, numbers first: [{path, title, schema}]. */
export const sweepable = (schema, value) => leaves(schema, value).sort((a, b) => !!a.schema.enum - !!b.schema.enum);
function leaves(schema, value, prefix = "", label = "") {
  const out = [];
  for (const k of names(schema)) {
    const s = schema.properties[k], v = value?.[k] ?? s.default, p = prefix ? `${prefix}.${k}` : k, t = (label ? label + " › " : "") + titleOf(s, k);
    // Text that starts with a number is a value too ("4.7k" of a component).
    if (isNum(s) || s.enum?.length > 1 || (isAny(s) && /^[-+]?\.?\d/.test(v ?? "")) || (s.type === "string" && !s.format && /^[-+]?\.?\d.*[a-z%]/i.test(v || ""))) out.push({ path: p, title: t, schema: s, value: v, own: value?.[k] !== undefined });
    else if (s.type === "object" && s.properties) out.push(...leaves(s, v, p, t));
    else if (s.type === "array" && s.items?.type === "object" && Array.isArray(v)) v.forEach((x, i) => { const key = [x?.ref, x?.name, x?.id].find(q => typeof q === "string" && /^[^\]]+$/.test(q)); out.push(...leaves(s.items, x, key ? `${p}[${key}]` : `${p}.${i}`, `${t} ${key || i + 1}`)); });
  }
  return out;
}
