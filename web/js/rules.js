// Editing pass or fail rules: a study's checks and a project's requirements.

import { button, fill, h, iconButton } from "./dom.js";

const OPS = { "<=": "at most", ">=": "at least", "<": "below", ">": "above", within: "within tolerance of", between: "between", "==": "exactly" };
const read = t => { const s = t.trim(), n = Number(s); return s && !isNaN(n) ? n : s; };

/** list is changed in place. metrics: names offered. studies: set for requirements. */
export function rules({ list, metrics = [], studies, onchange, noun = "check" }) {
  const el = h("div.rules"), ids = "m" + Math.random().toString(36).slice(2, 7);
  const names = typeof metrics === "function" ? metrics : () => metrics;
  const draw = () => fill(el, list.map((r, i) => {
    const text = (label, key, props = {}, set = v => v) => h("label.field", { class: props.cls }, h("span.field-label", label), h("input.ui-input", { value: r[key] ?? "", autocomplete: "off", placeholder: props.placeholder, list: props.list, oninput: e => { const v = set(e.target.value); if (v === "" || v == null) delete r[key]; else r[key] = v; onchange?.(); } }));
    const value = r.op === "between"
      ? h("div.row.tight", [0, 1].map(k => h("input.ui-input", { "aria-label": k ? "Upper limit" : "Lower limit", value: Array.isArray(r.value) ? r.value[k] ?? "" : "", oninput: e => { const v = Array.isArray(r.value) ? [...r.value] : ["", ""]; v[k] = read(e.target.value); r.value = v; onchange?.(); } })))
      : h("input.ui-input", { "aria-label": "Value", placeholder: "10 mm", value: Array.isArray(r.value) ? "" : r.value ?? "", oninput: e => { r.value = read(e.target.value); onchange?.(); } });
    return h("div.rule", h("div.rule-main",
      studies && h("label.field", h("span.field-label", "Study"), h("select.ui-select", { onchange: e => { r.study = e.target.value; onchange?.(); draw(); } }, !studies.some(s => s.id === r.study) && h("option", { value: r.study || "" }, r.study || "Choose…"), studies.map(s => h("option", { value: s.id, selected: s.id === r.study }, s.title)))),
      text("Metric", "metric", { list: ids + i, placeholder: names(r)[0]?.name || "max_stress" }), h("datalist", { id: ids + i }, names(r).map(m => h("option", { value: m.name }, m.description || ""))),
      h("label.field", h("span.field-label", "Must be"), h("select.ui-select", { onchange: e => { r.op = e.target.value; if (r.op === "between" !== Array.isArray(r.value)) r.value = r.op === "between" ? [r.value ?? "", ""] : r.value?.[0] ?? ""; onchange?.(); draw(); } }, Object.entries(OPS).map(([k, t]) => h("option", { value: k, selected: k === r.op }, t)))),
      h("div.field", h("span.field-label", "Value"), value),
      ["within", "=="].includes(r.op) && text("Tolerance", "tolerance", { placeholder: "2 %" })),
      h("div.rule-more", text(studies ? "In words" : "Name", studies ? "text" : "name", { cls: "grow", placeholder: studies ? "The bracket must not yield" : "optional" }), text("Where the value comes from", "source", { cls: "grow", placeholder: "Formula or reference" }), iconButton("trash", `Remove this ${noun}`, () => { list.splice(i, 1); onchange?.(); draw(); })));
  }), button(`Add a ${noun}`, () => { list.push({ metric: "", op: studies ? "<=" : "within", value: "", ...(studies ? { study: studies[0]?.id || "" } : { tolerance: "1 %" }) }); onchange?.(); draw(); el.querySelector(".rule:last-of-type input")?.focus(); }, { icon: "plus", quiet: true }));
  draw();
  return { el, draw };
}
