// Circuit editor: an auto-drawn ladder schematic, a component table with
// SPICE-style values (10k, 4.7u), transient settings, sweep and the netlist
// ngspice will see.

import { h, num, eng, parseEng, debounce } from "./util.js";
import { api } from "./api.js";
import { CodeEditor } from "./editor.js";
import { sweepCard } from "./scene.js";

const NS = "http://www.w3.org/2000/svg";
const s = (tag, attrs = {}, ...kids) => {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) if (v != null) el.setAttribute(k, v);
  for (const c of kids) if (c != null) el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  return el;
};
const UNITS = { R: "Ω", L: "H", C: "F", V: "V" };
const isGround = n => ["0", "gnd", "ground"].includes(String(n).trim().toLowerCase());

export class CircuitEditor {
  constructor({ text, path, onChange, onSave, onRun, onConvert }) {
    this.path = path;
    this.netlistFile = /\.(cir|sp|spice|net)$/i.test(path);
    this.onChange = onChange;
    this.onSave = onSave;
    this.onRun = onRun;
    this.onConvert = onConvert;
    this.mode = this.netlistFile ? "source" : "visual";
    this.el = h("div", { class: "model" });
    this.check = debounce(() => this.validate(), 200);
    this.setText(text);
  }

  get value() { return this.text; }

  setText(text) {
    this.text = text;
    this.model = null;
    if (!this.netlistFile) {
      try { this.model = JSON.parse(text); this.parseError = null; }
      catch (e) { this.parseError = e.message; this.mode = "source"; }
    }
    this.build();
    this.validate();
  }

  emit() {
    this.text = JSON.stringify(this.model, null, 2) + "\n";
    this.onChange?.(this.text);
    this.drawSchematic();
    this.check();
  }

  async validate() {
    if (!this.errEl) return;
    try {
      const r = await api.circuitCheck(this.text, this.path);
      this.errEl.className = r.error ? "err-line" : "ok-line";
      this.errEl.textContent = r.error || `Ready for ngspice: ${r.nodes.length} node${r.nodes.length === 1 ? "" : "s"} (${r.nodes.join(", ")}) plus ground.`;
      if (this.netPre) this.netPre.textContent = r.netlist || "(fix the error above to see the netlist)";
      if (this.netlistFile && r.circuit) { this.model = r.circuit; this.drawSchematic(); }
    } catch (e) { this.errEl.className = "err-line"; this.errEl.textContent = e.message; }
  }

  switchMode(mode) {
    if (mode === "visual" && !this.netlistFile) {
      try { this.model = JSON.parse(this.text); this.parseError = null; }
      catch (e) { this.parseError = e.message; this.errEl.className = "err-line"; this.errEl.textContent = e.message; return; }
    }
    this.mode = mode;
    this.build();
    this.validate();
  }

  build() {
    this.errEl = h("div", { class: "err-line" });
    this.svg = s("svg", { viewBox: "0 0 900 240", role: "img", "aria-label": "Schematic" });
    if (this.netlistFile) {
      const ed = new CodeEditor({ text: this.text, kind: "netlist", onChange: t => { this.text = t; this.onChange?.(t); this.check(); }, onSave: this.onSave, onRun: this.onRun });
      this.el.style.display = "flex"; this.el.style.flexDirection = "column";
      this.el.replaceChildren(
        h("div", { class: "banner" }, h("span", { class: "grow" }, "SPICE netlist. Run uses its R, L, C and V elements and its .tran line."),
          h("button", { class: "btn small", onclick: () => this.onConvert?.() }, "Convert to Crimson circuit")),
        h("div", { class: "canvas-card", style: { margin: "10px 14px 0", flex: "none" } }, this.svg),
        h("div", { style: { padding: "0 16px" } }, this.errEl),
        ed.el);
      ed.el.style.minHeight = "200px";
      this.drawSchematic();
      return;
    }
    const seg = h("div", { class: "seg" },
      h("button", { class: this.mode === "visual" ? "on" : "", onclick: () => this.switchMode("visual") }, "Editor"),
      h("button", { class: this.mode === "source" ? "on" : "", onclick: () => this.switchMode("source") }, "JSON"));
    if (this.mode === "source" || !this.model) {
      const ed = new CodeEditor({
        text: this.text, kind: "circuit",
        onChange: t => { this.text = t; this.onChange?.(t); this.check(); },
        onSave: this.onSave, onRun: this.onRun,
      });
      this.el.style.display = "flex"; this.el.style.flexDirection = "column";
      this.el.replaceChildren(h("div", { class: "banner" }, h("span", { class: "grow" }, "Circuit JSON"), seg), h("div", { style: { padding: "0 16px" } }, this.errEl), ed.el);
      return;
    }
    this.el.style.display = ""; this.el.style.flexDirection = "";
    const m = this.model;
    m.components ||= [];
    const inner = h("div", { class: "model-inner" });
    inner.append(h("div", { class: "model-head" },
      h("input", { class: "title-input", value: m.title || "", placeholder: "Untitled circuit", oninput: e => { m.title = e.target.value; this.emit(); } }), seg));
    inner.append(h("div", { class: "canvas-card" }, this.svg));

    // Components
    const rows = m.components.map((p, i) => {
      const valueInput = h("input", { class: "num", style: { width: "92px" }, value: eng(p.value), title: "SPICE suffixes work: 10k, 4.7u, 2meg", oninput: e => {
        const v = parseEng(e.target.value);
        e.target.classList.toggle("bad", !isFinite(v));
        if (isFinite(v)) { p.value = v; this.emit(); }
      } });
      return h("tr", {},
        h("td", {}, h("input", { class: "txt mono", value: p.ref, style: { width: "70px" }, oninput: e => { p.ref = e.target.value.toUpperCase(); this.emit(); } })),
        h("td", {}, h("select", { class: "sel", style: { minWidth: "112px" }, onchange: e => { p.kind = e.target.value; if (!p.ref.startsWith(p.kind)) p.ref = nextRef(m, p.kind); if (p.kind === "V") p.sourceMode ||= "step"; else delete p.sourceMode; this.emit(); this.build(); } },
          [["R", "Resistor"], ["C", "Capacitor"], ["L", "Inductor"], ["V", "Source"]].map(([k, l]) => h("option", { value: k, selected: p.kind === k }, l)))),
        h("td", {}, h("input", { class: "txt mono", style: { width: "84px" }, value: p.n1, oninput: e => { p.n1 = e.target.value; this.emit(); } })),
        h("td", {}, h("input", { class: "txt mono", style: { width: "84px" }, value: p.n2, oninput: e => { p.n2 = e.target.value; this.emit(); } })),
        h("td", {}, h("div", { style: { display: "flex", alignItems: "center", gap: "6px" } }, valueInput, h("span", { class: "unit", style: { color: "var(--faint)" } }, UNITS[p.kind] || ""))),
        h("td", {}, p.kind === "V"
          ? h("select", { class: "sel", style: { minWidth: "80px" }, onchange: e => { p.sourceMode = e.target.value; this.emit(); } },
            h("option", { value: "step", selected: p.sourceMode !== "dc" }, "Step"), h("option", { value: "dc", selected: p.sourceMode === "dc" }, "DC"))
          : ""),
        h("td", { class: "del" }, h("button", { class: "icon", title: "Remove", onclick: () => { m.components.splice(i, 1); this.emit(); this.build(); } }, "×")));
    });
    const add = (kind) => h("button", { class: "btn small", onclick: () => {
      const last = m.components[m.components.length - 1];
      const n1 = last ? (isGround(last.n2) ? last.n1 : last.n2) : "in";
      m.components.push({ ref: nextRef(m, kind), kind, n1, n2: "0", value: { R: 1000, C: 1e-6, L: 1e-3, V: 5 }[kind], ...(kind === "V" ? { sourceMode: "step" } : {}) });
      this.emit(); this.build();
    } }, `Add ${kind}`);
    inner.append(h("div", { class: "card" },
      h("div", { class: "card-head" }, "Components", h("span", { class: "hint" }, "Node 0 (or gnd) is ground")),
      h("div", { class: "card-body" },
        h("table", { class: "edit" }, h("thead", {}, h("tr", {}, ["Ref", "Type", "Node +", "Node −", "Value", "Source", ""].map(t => h("th", {}, t)))), h("tbody", {}, rows)),
        h("div", { class: "add-row" }, add("R"), add("C"), add("L"), add("V")))));

    const field = (label, unit, key) => h("label", { class: "field" }, h("span", {}, label, h("span", { class: "unit" }, ` (${unit})`)),
      h("input", { class: "num", value: eng(m[key]) + "", title: "SPICE suffixes work: 5m, 1u", oninput: e => { const v = parseEng(e.target.value); e.target.classList.toggle("bad", !isFinite(v) || v <= 0); if (isFinite(v) && v > 0) { m[key] = v; this.emit(); } } }));
    inner.append(h("div", { class: "card" },
      h("div", { class: "card-head" }, "Transient analysis", h("span", { class: "hint" }, "ngspice .tran")),
      h("div", { class: "card-body grid-form" }, field("Stop time", "s", "duration"), field("Time step", "s", "timeStep"))));

    const opts = m.components.map(p => ({ value: `components[${p.ref}].value`, label: `${p.ref} value (${UNITS[p.kind] || ""})` }));
    inner.append(sweepCard(m, opts, () => this.emit()));
    this.netPre = h("pre", {}, "");
    inner.append(this.errEl, h("details", { class: "netlist" }, h("summary", {}, "Netlist sent to ngspice"), this.netPre));
    this.el.replaceChildren(inner);
    this.drawSchematic();
  }

  drawSchematic() {
    if (!this.svg) return;
    const comps = (this.model?.components || []).filter(p => p && p.n1 != null && p.n2 != null);
    const kids = [];
    if (!comps.length) { this.svg.replaceChildren(s("text", { x: 450, y: 120, "text-anchor": "middle", fill: "#5c6474", "font-size": 13 }, "Add components to draw the circuit")); return; }
    const key = n => isGround(n) ? "0" : String(n).trim().toLowerCase();
    // Order non-ground nodes by walking series elements from the first source.
    const src = comps.find(p => p.kind === "V") || comps[0];
    const start = key(src.n1) !== "0" ? key(src.n1) : key(src.n2);
    const order = [];
    const seen = new Set(["0"]);
    const queue = [start];
    while (queue.length) {
      const n = queue.shift();
      if (seen.has(n)) continue;
      seen.add(n); order.push(n);
      for (const p of comps) {
        const a = key(p.n1), b = key(p.n2);
        if (a === n && !seen.has(b)) queue.push(b);
        if (b === n && !seen.has(a)) queue.push(a);
      }
    }
    for (const p of comps) for (const n of [key(p.n1), key(p.n2)]) if (!seen.has(n)) { seen.add(n); order.push(n); }
    const W = 900, railY = 64, gndY = 200;
    const shuntCount = {};
    comps.forEach(p => { const a = key(p.n1), b = key(p.n2); if (a === "0" || b === "0") { const n = a === "0" ? b : a; shuntCount[n] = (shuntCount[n] || 0) + 1; } });
    const widths = order.map(n => Math.max(1, shuntCount[n] || 1));
    const total = widths.reduce((x, y) => x + y, 0);
    const unit = Math.min(160, (W - 120) / Math.max(total + order.length - 1, 1));
    const xs = {};
    let cursor = 70;
    order.forEach((n, i) => { xs[n] = cursor + (widths[i] - 1) * unit / 2; cursor += widths[i] * unit + unit; });
    const used = {};
    const minX = Math.min(...Object.values(xs)) - 10, maxX = Math.max(...Object.values(xs)) + 10;
    kids.push(s("line", { x1: minX, y1: gndY, x2: maxX, y2: gndY, stroke: "#59627a", "stroke-width": 1.6 }));
    const gx = minX + 6;
    kids.push(s("path", { d: `M${gx} ${gndY} v8 m-10 0 h20 m-16 5 h12 m-8 5 h4`, stroke: "#59627a", "stroke-width": 1.6, fill: "none" }));
    const lanes = {};
    comps.forEach(p => {
      const a = key(p.n1), b = key(p.n2);
      const label = `${p.ref} ${eng(p.value)}${UNITS[p.kind] || ""}`;
      if (a === "0" || b === "0") {
        const n = a === "0" ? b : a;
        const k = used[n] = (used[n] || 0) + 1;
        const x = xs[n] + (k - 1 - ((shuntCount[n] || 1) - 1) / 2) * unit;
        if (Math.abs(x - xs[n]) > 1) kids.push(s("line", { x1: xs[n], y1: railY, x2: x, y2: railY, stroke: "#8d97ab", "stroke-width": 1.6 }));
        kids.push(part(p.kind, x, railY, x, gndY, label, p.kind === "V" && a === "0"));
      } else {
        const [l, r] = xs[a] <= xs[b] ? [a, b] : [b, a];
        const lk = `${l}|${r}`;
        const lane = lanes[lk] = (lanes[lk] ?? -1) + 1;
        const y = railY - lane * 34;
        if (lane > 0) {
          kids.push(s("path", { d: `M${xs[l]} ${railY} V${y} M${xs[r]} ${railY} V${y}`, stroke: "#8d97ab", "stroke-width": 1.6 }));
        }
        kids.push(part(p.kind, xs[l], y, xs[r], y, label, p.kind === "V" && key(p.n1) === r));
      }
    });
    for (const n of order) {
      kids.push(s("circle", { cx: xs[n], cy: railY, r: 3.4, fill: "#dfe3ea" }));
      kids.push(s("text", { x: xs[n] + 6, y: railY + 16, fill: "#ff8a9b", "font-size": 15, "font-family": "JetBrains Mono, ui-monospace, monospace" }, n));
    }
    this.svg.replaceChildren(...kids);
  }
}

function nextRef(m, kind) {
  let i = 1;
  while (m.components.some(p => String(p.ref).toUpperCase() === `${kind}${i}`)) i++;
  return `${kind}${i}`;
}

/** Draw a two-terminal part between two points (horizontal or vertical). */
function part(kind, x1, y1, x2, y2, label, flip) {
  const g = s("g", {});
  const len = Math.hypot(x2 - x1, y2 - y1);
  const ang = Math.atan2(y2 - y1, x2 - x1) * 180 / Math.PI;
  const body = Math.min(54, len * 0.6), lead = (len - body) / 2;
  const stroke = { stroke: "#8d97ab", "stroke-width": 1.6, fill: "none", "stroke-linejoin": "round", "stroke-linecap": "round" };
  const inner = s("g", { transform: `translate(${x1} ${y1}) rotate(${ang})` });
  inner.append(s("path", { d: `M0 0 H${lead} M${lead + body} 0 H${len}`, ...stroke }));
  const c = { ...stroke, stroke: kind === "V" ? "#f2c14e" : "#dfe3ea" };
  const L0 = lead, L1 = lead + body;
  if (kind === "R") {
    let d = `M${L0} 0`;
    const n = 6, st = body / n;
    for (let i = 0; i < n; i++) d += ` L${L0 + st * (i + 0.5)} ${i % 2 ? 7 : -7}`;
    d += ` L${L1} 0`;
    inner.append(s("path", { d, ...c }));
  } else if (kind === "C") {
    const m = (L0 + L1) / 2;
    inner.append(s("path", { d: `M${L0} 0 H${m - 4} M${m + 4} 0 H${L1} M${m - 4} -12 V12 M${m + 4} -12 V12`, ...c, "stroke-width": 2 }));
  } else if (kind === "L") {
    const n = 4, st = body / n;
    let d = `M${L0} 0`;
    for (let i = 0; i < n; i++) d += ` a${st / 2} ${st / 2} 0 0 1 ${st} 0`;
    inner.append(s("path", { d, ...c }));
  } else {
    const m = (L0 + L1) / 2, r = Math.min(15, body / 2);
    inner.append(s("path", { d: `M${L0} 0 H${m - r} M${m + r} 0 H${L1}`, ...c }));
    inner.append(s("circle", { cx: m, cy: 0, r, ...c }));
    // "+" sits toward n1 (the first terminal)
    const plus = flip ? m + r * 0.5 : m - r * 0.5, minus = flip ? m - r * 0.5 : m + r * 0.5;
    inner.append(s("path", { d: `M${plus - 3.5} 0 h7 M${plus} -3.5 v7 M${minus} -3.5 v7`, ...c, "stroke-width": 1.4 }));
  }
  g.append(inner);
  const vertical = Math.abs(x2 - x1) < 1;
  const lx = vertical ? x1 + 24 : (x1 + x2) / 2, ly = vertical ? (y1 + y2) / 2 + 5 : y1 - 18;
  g.append(s("text", { x: lx, y: ly, "text-anchor": vertical ? "start" : "middle", fill: "#c1c7d2", "font-size": 15, "font-family": "JetBrains Mono, ui-monospace, monospace" }, label));
  return g;
}

void num;
