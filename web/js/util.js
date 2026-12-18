// Small DOM and formatting helpers shared by the workbench modules.

export function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === "class") el.className = v;
    else if (k === "style" && typeof v === "object") Object.assign(el.style, v);
    else if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2), v);
    else if (k === "dataset") Object.assign(el.dataset, v);
    else if (k in el && typeof v !== "string") el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat(Infinity)) {
    if (c == null || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

export const $ = (sel, root = document) => root.querySelector(sel);

const PREFIXES = [[1e12, "T"], [1e9, "G"], [1e6, "M"], [1e3, "k"], [1, ""], [1e-3, "m"], [1e-6, "µ"], [1e-9, "n"], [1e-12, "p"], [1e-15, "f"]];

/** Pick an SI prefix for a magnitude: returns [scale, prefix]. */
export function siScale(maxAbs) {
  if (!isFinite(maxAbs) || maxAbs === 0) return [1, ""];
  for (const [s, p] of PREFIXES) if (maxAbs >= s * 0.9999) return [s, p];
  return [1e-15, "f"];
}

/** Format a value with SI prefix and unit, e.g. 0.0047 F -> "4.7 mF". */
export function si(value, unit = "", digits = 4) {
  if (value == null || !isFinite(value)) return "—";
  if (value === 0) return `0${unit ? " " + unit : ""}`;
  const [s, p] = siScale(Math.abs(value));
  const n = value / s;
  return `${trimNum(n.toPrecision(digits))}${unit || p ? " " : ""}${p}${unit}`;
}

export function trimNum(text) {
  if (!text.includes("e") && text.includes(".")) text = text.replace(/0+$/, "").replace(/\.$/, "");
  return text;
}

/** Plain number format for inputs. */
export function num(v) {
  if (v == null || !isFinite(v)) return "";
  const a = Math.abs(v);
  if (a !== 0 && (a < 1e-3 || a >= 1e7)) return trimNum(v.toExponential(6)).replace(/\.?0+e/, "e");
  return trimNum(String(+v.toPrecision(10)));
}

const SPICE = { t: 1e12, g: 1e9, meg: 1e6, k: 1e3, m: 1e-3, u: 1e-6, "µ": 1e-6, n: 1e-9, p: 1e-12, f: 1e-15 };
/** Parse numbers with optional SPICE/SI suffix: 10k, 4.7u, 2meg, 1e-6. */
export function parseEng(text) {
  const m = /^\s*([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?)\s*(meg|[tgkmuµnpf])?[a-zΩ]*\s*$/i.exec(String(text));
  if (!m) return NaN;
  return Number(m[1]) * (SPICE[(m[2] || "").toLowerCase()] ?? 1);
}

/** Engineering text for circuit values: 1000 -> "1k", 1e-6 -> "1u". */
export function eng(v) {
  if (!isFinite(v)) return "";
  if (v === 0) return "0";
  const table = [[1e12, "T"], [1e9, "G"], [1e6, "meg"], [1e3, "k"], [1, ""], [1e-3, "m"], [1e-6, "u"], [1e-9, "n"], [1e-12, "p"], [1e-15, "f"]];
  const a = Math.abs(v);
  for (const [s, p] of table) if (a >= s * 0.9999) return trimNum(String(+(v / s).toPrecision(6))) + p;
  return String(v);
}

export function ago(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  const s = (Date.now() - d.getTime()) / 1000;
  if (s < 45) return "just now";
  if (s < 3600) return `${Math.round(s / 60)}m ago`;
  if (s < 86400) return `${Math.round(s / 3600)}h ago`;
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

export function duration(ms) {
  if (!ms && ms !== 0) return "";
  if (ms < 1000) return `${ms} ms`;
  return `${(ms / 1000).toFixed(ms < 10000 ? 2 : 1)} s`;
}

export function debounce(fn, ms) {
  let t;
  return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
}

let toastRoot;
export function toast(message, kind = "info", ms = 4200) {
  toastRoot ||= document.getElementById("toasts");
  const el = h("div", { class: `toast ${kind}` }, message);
  toastRoot.append(el);
  setTimeout(() => el.remove(), ms);
}

/** Simple modal dialog. fields: [{name,label,value,placeholder}] -> values or null. */
export function ask({ title, fields = [], body, ok = "OK", cancel = "Cancel" }) {
  const dlg = document.getElementById("dialog");
  dlg.replaceChildren();
  const inputs = {};
  const form = h("form", { method: "dialog" },
    h("div", { class: "d-head" }, title),
    h("div", { class: "d-body" },
      body || null,
      fields.map(f => {
        const input = f.options
          ? h("select", { class: "sel", name: f.name }, f.options.map(o => h("option", { value: o.value, selected: o.value === f.value }, o.label)))
          : h("input", { class: "txt", name: f.name, value: f.value ?? "", placeholder: f.placeholder || "", autocomplete: "off", spellcheck: false });
        inputs[f.name] = input;
        return h("label", { class: "field" }, h("span", {}, f.label), input);
      })),
    h("div", { class: "d-foot" },
      cancel ? h("button", { class: "btn ghost", value: "cancel", type: "submit", formnovalidate: true }, cancel) : null,
      h("button", { class: "btn primary", value: "ok", type: "submit" }, ok)));
  dlg.append(form);
  return new Promise(resolve => {
    dlg.onclose = () => {
      if (dlg.returnValue !== "ok") return resolve(null);
      const out = {};
      for (const [k, el] of Object.entries(inputs)) out[k] = el.value;
      resolve(out);
    };
    dlg.returnValue = "";
    dlg.showModal();
    const first = Object.values(inputs)[0];
    if (first) { first.focus(); first.select?.(); }
  });
}
