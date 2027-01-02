// DOM and formatting helpers. Text always goes in as text, never as HTML,
// and styles only through the CSSOM, so the page works under a strict CSP.

const SVG = "http://www.w3.org/2000/svg";

/** h("button.ui-button", {onclick, disabled}, "text", child, [children]) */
export function h(spec, props, ...children) {
  const [tag, ...classes] = spec.split(".");
  const el = document.createElement(tag || "div");
  if (classes.length) el.className = classes.join(" ");
  if (props != null && (typeof props !== "object" || props instanceof Node || Array.isArray(props))) {
    children.unshift(props);
    props = null;
  }
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === "class") el.classList.add(...String(v).split(" ").filter(Boolean));
    else if (k === "style") for (const [p, x] of Object.entries(v)) p.startsWith("--") ? el.style.setProperty(p, x) : (el.style[p] = x);
    else if (k === "data") for (const [p, x] of Object.entries(v)) { if (x != null && x !== false) el.dataset[p] = x; }
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "value" || k === "checked" || k === "indeterminate") el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  add(el, children);
  return el;
}

export function add(el, ...children) {
  for (const c of children.flat(Infinity)) if (c != null && c !== false) el.append(c instanceof Node ? c : String(c));
  return el;
}

export function fill(el, ...children) { el.replaceChildren(); return add(el, children); }

/** Put both icon files into the page once, so icons need no requests later. */
export async function loadIcons() {
  const box = document.createElementNS(SVG, "svg"), texts = await Promise.all(["vendor/uikit/sprite.svg", "icons.svg"].map(u => fetch(u).then(r => r.text())));
  box.setAttribute("class", "offscreen");
  box.setAttribute("aria-hidden", "true");
  for (const t of texts) for (const s of new DOMParser().parseFromString(t, "image/svg+xml").querySelectorAll("symbol")) {
    s.id = "i-" + s.id;
    box.querySelector("#" + s.id)?.remove(); // ours win
    box.append(document.importNode(s, true));
  }
  document.body.append(box);
}

export function icon(name) {
  const svg = document.createElementNS(SVG, "svg");
  svg.setAttribute("class", "ui-icon");
  svg.setAttribute("aria-hidden", "true");
  const use = document.createElementNS(SVG, "use");
  use.setAttribute("href", "#i-" + name);
  svg.append(use);
  return svg;
}

/** A button. opts: icon, primary, quiet, danger, small, title, and any prop. */
export function button(label, onclick, { icon: ic, primary, quiet, danger, small = true, cls, ...props } = {}) {
  return h("button.ui-button", {
    type: "button", onclick, class: cls, ...props,
    data: { ...props.data, variant: primary ? "primary" : quiet ? "quiet" : danger ? "danger" : null, size: small ? "sm" : null },
  }, ic && icon(ic), label);
}

export function iconButton(name, label, onclick, props = {}) {
  return h("button.ui-button.ui-icon-button", { type: "button", onclick, "aria-label": label, ...props,
    data: { variant: "quiet", size: "sm", ...props.data } }, icon(name));
}

let ids = 0;
export const uid = p => `${p}-${++ids}`;

/** A button that opens a menu. items: {label, icon, run, danger, disabled, checked} or null for a line. */
export function menuButton(trigger, label, items) {
  const id = uid("menu");
  trigger.dataset.uiMenu = id;
  trigger.setAttribute("aria-haspopup", "menu");
  const menu = h("div.ui-menu", { id, role: "menu", popover: "auto", "aria-label": label });
  // The kit reads the items when the menu opens, so build them just before.
  const build = () => fill(menu, items().map(it => it === null ? h("div", { role: "separator" }) :
    h("button", { type: "button", role: it.checked == null ? "menuitem" : "menuitemradio", tabindex: -1,
      "aria-checked": it.checked == null ? null : String(!!it.checked), "aria-disabled": it.disabled ? "true" : null,
      data: { tone: it.danger ? "danger" : null }, onclick: () => !it.disabled && it.run() }, it.icon && icon(it.icon), it.label)));
  build();
  for (const t of ["pointerdown", "keydown"]) trigger.addEventListener(t, build);
  return h("span.menu-wrap", trigger, menu);
}

/** A button with a small panel below it that stays open while it is used. contents() is asked each time. */
export function popButton(label, contents, { icon: ic = "chevron-down", ...props } = {}) {
  const id = uid("pop"), b = h("button.chip.pop-button", { type: "button", "aria-haspopup": "dialog", "aria-expanded": "false", ...props }, label, icon(ic));
  const panel = h("div.ui-popover.pop", { id, popover: "auto", role: "dialog", "aria-label": props["aria-label"] || label });
  b.setAttribute("popovertarget", id);
  panel.addEventListener("beforetoggle", e => {
    b.setAttribute("aria-expanded", String(e.newState === "open"));
    if (e.newState !== "open") return;
    fill(panel, contents());
    const r = b.getBoundingClientRect(), below = innerHeight - r.bottom, up = below < 260 && r.top > below;
    Object.assign(panel.style, { left: `${Math.max(8, Math.min(r.left, innerWidth - 260))}px`, top: up ? "auto" : `${r.bottom + 4}px`, bottom: up ? `${innerHeight - r.top + 4}px` : "auto", maxHeight: `${(up ? r.top : below) - 12}px` });
  });
  return h("span.menu-wrap", b, panel);
}

export function debounce(fn, ms) {
  let t;
  const f = (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
  f.cancel = () => clearTimeout(t);
  return f;
}

// ---------- formatting ----------

const NBSP = "\u00a0";

/** Readable number with `digits` significant digits. */
export function num(v, digits = 5) {
  if (v == null || v === "") return "–";
  if (typeof v !== "number") return String(v);
  if (!isFinite(v)) return "–";
  if (v === 0) return "0";
  const a = Math.abs(v);
  if (a < 1e-4 || a >= 1e7) return v.toExponential(Math.max(0, digits - 1)).replace(/\.?0+e/, "e").replace("e+", "e").replace("e", "×10^").replace(/\^(-?\d+)$/, (_, e) => sup(e)).replace(/^-/, "−");
  const s = v.toPrecision(digits);
  return (s.includes("e") ? String(+s) : s.includes(".") ? s.replace(/\.?0+$/, "") : s).replace("-", "−");
}
const SUP = { "-": "⁻", 0: "⁰", 1: "¹", 2: "²", 3: "³", 4: "⁴", 5: "⁵", 6: "⁶", 7: "⁷", 8: "⁸", 9: "⁹" };
const sup = e => [...e].map(c => SUP[c]).join("");

/** Units as an engineer writes them: "N*mm^2" -> "N·mm²". */
export function unit(u) {
  if (!u || u === "1") return "";
  return u.replace(/\^(-?\d+)/g, (_, e) => sup(e)).replace(/\*/g, "·").replace(/\bohm\b/g, "Ω").replace(/([kMGm])ohm\b/g, "$1Ω")
    .replace(/\bdegC\b/g, "°C").replace(/\bdegF\b/g, "°F").replace(/\bdeg\b/g, "°").replace(/\bu(?=[A-Zmsg])/g, "µ");
}
export function withUnit(v, u) {
  const s = typeof v === "number" || v == null ? num(v) : v;
  const t = unit(u);
  return t ? s + (t === "°" || t === "%" ? "" : NBSP) + t : s;
}
export const axisLabel = (label, u) => [label, unit(u) && `[${unit(u)}]`].filter(Boolean).join(" ");

export function bytes(n) {
  if (n == null) return "";
  for (const [s, p] of [[1 << 30, "GB"], [1 << 20, "MB"], [1024, "kB"]]) if (n >= s) return `${(n / s).toFixed(n / s < 10 ? 1 : 0)}${NBSP}${p}`;
  return `${n}${NBSP}B`;
}
export function seconds(s) {
  if (s == null) return "";
  if (s < 1) return `${Math.round(s * 1000)}${NBSP}ms`;
  if (s < 60) return `${s.toFixed(s < 10 ? 1 : 0)}${NBSP}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m${NBSP}${Math.floor(s % 60)}s`;
  return `${Math.floor(s / 3600)}h${NBSP}${Math.floor((s % 3600) / 60)}m`;
}
export function ago(iso) {
  const d = new Date(iso), s = (Date.now() - d) / 1000;
  if (!iso || isNaN(s)) return "";
  if (s < 45) return "just now";
  if (s < 3600) return `${Math.max(1, Math.round(s / 60))}${NBSP}min ago`;
  if (s < 86400) return `${Math.round(s / 3600)}${NBSP}h ago`;
  if (s < 7 * 86400) return `${Math.round(s / 86400)}${NBSP}d ago`;
  return d.toLocaleDateString(undefined, { year: d.getFullYear() === new Date().getFullYear() ? undefined : "numeric", month: "short", day: "numeric" });
}
export const time = iso => h("time", { datetime: iso, title: new Date(iso).toLocaleString() }, ago(iso));
export const plural = (n, one, many = one + "s") => `${n} ${n === 1 ? one : many}`;

export function copy(text, done) {
  const fallback = () => {
    const t = h("textarea.offscreen", { value: text });
    (document.querySelector("dialog[open]") || document.body).append(t);
    t.select();
    const ok = document.execCommand("copy");
    t.remove();
    return ok;
  };
  if (!navigator.clipboard) return done?.(fallback());
  navigator.clipboard.writeText(text).then(() => done?.(true), () => done?.(fallback()));
}

export function download(name, data, type = "text/plain") {
  const url = URL.createObjectURL(data instanceof Blob ? data : new Blob([data], { type }));
  const a = h("a", { href: url, download: name });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 30000);
}

export const slug = s => (s || "file").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 60) || "file";

// ---------- shared small parts ----------

const STATUS = {
  queued: ["Queued", "timer", "muted"], running: ["Running", null, "live"], paused: ["Paused", "pause", "warn"],
  succeeded: ["Done", "check", "ok"], failed: ["Failed", "error", "bad"], cancelled: ["Cancelled", "stop", "muted"],
  interrupted: ["Interrupted", "warning", "warn"], timeout: ["Timed out", "timer", "bad"],
};
export function status(s, { check, label = true } = {}) {
  let [text, ic, tone] = STATUS[s] || [s, "info", "muted"];
  if (s === "succeeded" && check === "fail") [text, ic, tone] = ["Check failed", "warning", "bad"];
  else if (s === "succeeded" && check === "pass") text = "Checks pass";
  else if (s === "succeeded" && check === "unknown") [text, ic, tone] = ["Unchecked", "info", "warn"];
  return h("span.status", { data: { tone }, title: label ? null : text }, ic ? icon(ic) : h("span.spin"), h("span", { class: label ? "" : "ui-visually-hidden" }, text));
}
export function verdict(s) {
  const [text, ic, tone] = { pass: ["Pass", "check", "ok"], fail: ["Fail", "error", "bad"] }[s] || ["No result", "dash", "muted"];
  return h("span.status", { data: { tone } }, icon(ic), h("span", text));
}
export const domainName = d => ({ cfd: "Fluid flow (CFD)", fem: "Finite elements (FEM)", cad: "CAD", ui: "UI" })[d] || d.replace(/^./, c => c.toUpperCase()).replace(/[-_]/g, " ");
export const relation = op => ({ "<=": "at most", ">=": "at least", "<": "below", ">": "above", "==": "exactly", within: "within tolerance of" })[op] || op;
/** The server names a missing tool in a full sentence; this is just its name. */
export const toolNames = list => list.map(m => m.split(" is not available")[0]).join(", ");
export const running = s => s === "queued" || s === "running" || s === "paused";

export function actor(a) {
  if (typeof a === "string") { const [kind, ...id] = a.split(" "); a = { kind, id: id.join(" ") }; }
  if (!a?.kind) return h("span.actor", "–");
  const person = a.kind === "person";
  const via = a.via && !["web", "api", "ui"].includes(a.via) ? ` via ${a.via}` : "";
  // Sol names an agent by a long key id; show enough of it to tell them apart.
  const id = a.id || a.kind, name = person ? "You" : id.length > 24 ? `Agent ${id.slice(0, 8)}` : id;
  return h("span.actor", { data: { kind: a.kind }, title: `${a.kind} ${a.id || ""}${via}` }, icon(person ? "user" : "agent"), h("span", name));
}

export function empty(ic, title, text, ...actions) {
  return h("div.empty", icon(ic), h("h3", title), text && h("p", text), actions.length ? h("div.row", actions) : null);
}
export function problem(err, retry) {
  return h("div.empty", { role: "alert", data: { tone: "bad" } }, icon("error"), h("h3", "That did not work"), h("p", err?.message || String(err)), retry && button("Try again", retry, { icon: "refresh" }));
}
export const loading = (text = "Loading") => h("div.empty", { role: "status" }, h("span.spin"), h("p", text));
