// Mass-spring scene editor: a drawn preview that can replay a run, plus
// forms for masses, springs, drive and the parameter sweep.

import { h, num, debounce } from "./util.js";
import { api } from "./api.js";
import { CodeEditor } from "./editor.js";

const NS = "http://www.w3.org/2000/svg";
const s = (tag, attrs = {}, ...kids) => {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) if (v != null) el.setAttribute(k, v);
  for (const c of kids) if (c != null) el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  return el;
};

export function sweepOptions(m) {
  const opts = [{ value: "duration", label: "duration" }, { value: "dt", label: "output step dt" }];
  (m.masses || []).forEach(x => ["mass", "x0", "v0"].forEach(k => opts.push({ value: `masses[${x.name}].${k}`, label: `${x.name} · ${k}` })));
  (m.springs || []).forEach((sp, i) => {
    opts.push({ value: `springs[${i}].k`, label: `spring ${i + 1} (${sp.a}–${sp.b}) · k` });
    opts.push({ value: `springs[${i}].c`, label: `spring ${i + 1} (${sp.a}–${sp.b}) · c` });
  });
  if (m.drive) ["amplitude", "frequency"].forEach(k => opts.push({ value: `drive.${k}`, label: `drive · ${k}` }));
  return opts;
}

export class SceneEditor {
  constructor({ text, onChange, onSave, onRun }) {
    this.onChange = onChange;
    this.onSave = onSave;
    this.onRun = onRun;
    this.mode = "visual";
    this.el = h("div", { class: "model" });
    this.run = null;
    this.frame = 0;
    this.playing = false;
    this.check = debounce(() => this.validate(), 250);
    this.setText(text);
  }

  get value() { return this.text; }

  setText(text) {
    this.text = text;
    try { this.model = JSON.parse(text); this.parseError = null; }
    catch (e) { this.model = null; this.parseError = e.message; this.mode = "json"; }
    this.build();
    this.validate();
  }

  emit() {
    this.text = JSON.stringify(this.model, null, 2) + "\n";
    this.onChange?.(this.text);
    this.drawScene();
    this.check();
  }

  async validate() {
    if (!this.errEl) return;
    if (this.parseError) { this.errEl.className = "err-line"; this.errEl.textContent = this.parseError; return; }
    try {
      const r = await api.sceneCheck(this.text);
      this.errEl.className = r.error ? "err-line" : "ok-line";
      this.errEl.textContent = r.error || "Scene is valid.";
    } catch (e) { this.errEl.textContent = e.message; }
  }

  /** Show positions from a run of this scene (or clear with null). */
  setRun(run) {
    this.stop();
    this.run = run && run.status === "done" ? run : null;
    this.frame = this.run ? 0 : 0;
    if (this.slider) {
      const n = this.run?.signals?.[0]?.time?.length || 1;
      this.slider.max = String(n - 1);
      this.slider.value = "0";
      this.animBar.hidden = !this.run;
      this.timeLabel.textContent = this.run ? `t = 0 s · ${this.run.title}` : "";
    }
    this.drawScene();
  }

  build() {
    this.stop();
    const inner = h("div", { class: "model-inner" });
    const seg = h("div", { class: "seg" },
      h("button", { class: this.mode === "visual" ? "on" : "", onclick: () => this.switchMode("visual") }, "Editor"),
      h("button", { class: this.mode === "json" ? "on" : "", onclick: () => this.switchMode("json") }, "JSON"));
    this.errEl = h("div", { class: "err-line" });

    if (this.mode === "json" || !this.model) {
      const ed = new CodeEditor({
        text: this.text, kind: "scene",
        onChange: t => { this.text = t; this.onChange?.(t); try { this.model = JSON.parse(t); this.parseError = null; } catch (e) { this.parseError = e.message; } this.check(); },
        onSave: this.onSave, onRun: this.onRun,
      });
      this.el.replaceChildren(h("div", { class: "banner" }, h("span", { class: "grow" }, "Scene JSON"), seg), this.errEl, ed.el);
      this.el.style.display = "flex"; this.el.style.flexDirection = "column";
      ed.el.style.minHeight = "0";
      return;
    }
    this.el.style.display = ""; this.el.style.flexDirection = "";
    const m = this.model;
    m.masses ||= []; m.springs ||= [];

    const title = h("input", { class: "title-input", value: m.title || "", placeholder: "Untitled scene", oninput: e => { m.title = e.target.value; this.emit(); } });
    inner.append(h("div", { class: "model-head" }, title, seg));

    this.svg = s("svg", { viewBox: "0 0 900 210", role: "img", "aria-label": "Mass-spring preview" });
    this.slider = h("input", { type: "range", min: 0, max: 1, value: 0, oninput: e => { this.frame = +e.target.value; this.drawScene(); } });
    this.playBtn = h("button", { class: "btn small ghost", onclick: () => this.playing ? this.stop() : this.play() }, "Play");
    this.timeLabel = h("span", { class: "mono" });
    this.animBar = h("div", { class: "anim-bar" }, this.playBtn, this.slider, this.timeLabel);
    inner.append(h("div", { class: "canvas-card" }, this.svg, this.animBar));

    // Settings
    const field = (label, unit, value, set, attrs = {}) => h("label", { class: "field" },
      h("span", {}, label, unit ? h("span", { class: "unit" }, ` (${unit})`) : null),
      h("input", { class: "num", value: num(value), inputmode: "decimal", ...attrs, oninput: e => { const v = Number(e.target.value); e.target.classList.toggle("bad", !isFinite(v) || e.target.value.trim() === ""); if (isFinite(v) && e.target.value.trim() !== "") { set(v); this.emit(); } } }));
    const solverSel = h("select", { class: "sel", onchange: e => { m.solver = e.target.value; this.emit(); } },
      h("option", { value: "builtin", selected: (m.solver || "builtin") === "builtin" }, "Built-in RK4"),
      h("option", { value: "scipy", selected: m.solver === "scipy" }, "SciPy DOP853 (optional)"));
    inner.append(h("div", { class: "card" },
      h("div", { class: "card-head" }, "Simulation", h("span", { class: "hint" }, "Positions are displacements from rest")),
      h("div", { class: "card-body grid-form" },
        field("Duration", "s", m.duration, v => m.duration = v),
        field("Output step", "s", m.dt, v => m.dt = v),
        h("label", { class: "field" }, h("span", {}, "Solver"), solverSel))));

    // Masses
    const massRows = m.masses.map((x, i) => h("tr", {},
      h("td", {}, h("input", { class: "txt", value: x.name, oninput: e => { const old = x.name; x.name = e.target.value.trim(); m.springs.forEach(sp => { if (sp.a === old) sp.a = x.name; if (sp.b === old) sp.b = x.name; }); if (m.drive?.target === old) m.drive.target = x.name; this.emit(); }, onchange: () => this.build() })),
      ...["mass", "x0", "v0"].map(k => h("td", {}, h("input", { class: "num", value: num(x[k]), oninput: e => { const v = Number(e.target.value); e.target.classList.toggle("bad", !isFinite(v)); if (isFinite(v)) { x[k] = v; this.emit(); } } }))),
      h("td", { class: "del" }, h("button", { class: "icon", title: "Remove mass", onclick: () => {
        m.masses.splice(i, 1);
        m.springs = m.springs.filter(sp => sp.a !== x.name && sp.b !== x.name);
        this.emit(); this.build();
      } }, "×"))));
    inner.append(h("div", { class: "card" },
      h("div", { class: "card-head" }, "Masses", h("span", { class: "hint" }, "kg · m · m/s")),
      h("div", { class: "card-body" },
        h("table", { class: "edit" }, h("thead", {}, h("tr", {}, ["Name", "Mass (kg)", "x₀ (m)", "v₀ (m/s)", ""].map(t => h("th", {}, t)))), h("tbody", {}, massRows)),
        h("div", { class: "add-row" }, h("button", { class: "btn small", onclick: () => {
          let k = m.masses.length + 1; while (m.masses.some(x => x.name === `m${k}`)) k++;
          const prev = m.masses[m.masses.length - 1];
          m.masses.push({ name: `m${k}`, mass: 1, x0: 0, v0: 0 });
          m.springs.push({ a: prev ? prev.name : "wall", b: `m${k}`, k: 40, c: 0.5 });
          this.emit(); this.build();
        } }, "Add mass")))));

    // Springs
    const ends = ["wall", ...m.masses.map(x => x.name)];
    const endSel = (sp, key) => h("select", { class: "sel", onchange: e => { sp[key] = e.target.value; this.emit(); } }, ends.map(n => h("option", { value: n, selected: sp[key] === n }, n)));
    const springRows = m.springs.map((sp, i) => h("tr", {},
      h("td", { class: "mono", style: { color: "var(--faint)" } }, i + 1),
      h("td", {}, endSel(sp, "a")), h("td", {}, endSel(sp, "b")),
      ...["k", "c"].map(k => h("td", {}, h("input", { class: "num", value: num(sp[k] ?? 0), oninput: e => { const v = Number(e.target.value); e.target.classList.toggle("bad", !isFinite(v) || v < 0); if (isFinite(v) && v >= 0) { sp[k] = v; this.emit(); } } }))),
      h("td", { class: "del" }, h("button", { class: "icon", title: "Remove spring", onclick: () => { m.springs.splice(i, 1); this.emit(); this.build(); } }, "×"))));
    inner.append(h("div", { class: "card" },
      h("div", { class: "card-head" }, "Springs and dampers", h("span", { class: "hint" }, "k in N/m · c in N·s/m")),
      h("div", { class: "card-body" },
        h("table", { class: "edit" }, h("thead", {}, h("tr", {}, ["#", "From", "To", "Stiffness k", "Damping c", ""].map(t => h("th", {}, t)))), h("tbody", {}, springRows)),
        h("div", { class: "add-row" }, h("button", { class: "btn small", onclick: () => { m.springs.push({ a: "wall", b: m.masses[0]?.name || "wall", k: 40, c: 0 }); this.emit(); this.build(); } }, "Add spring")))));

    // Drive
    const d = m.drive;
    inner.append(h("div", { class: "card" },
      h("div", { class: "card-head" }, "Drive force", h("span", { class: "hint" }, "F(t) = A·sin(2πft)")),
      h("div", { class: "card-body" }, d
        ? h("div", { class: "grid-form" },
          h("label", { class: "field" }, h("span", {}, "Target"), h("select", { class: "sel", onchange: e => { d.target = e.target.value; this.emit(); } }, m.masses.map(x => h("option", { value: x.name, selected: d.target === x.name }, x.name)))),
          field("Amplitude", "N", d.amplitude, v => d.amplitude = v),
          field("Frequency", "Hz", d.frequency, v => d.frequency = v),
          h("div", { class: "field" }, h("span", {}, " "), h("button", { class: "btn small ghost", onclick: () => { delete m.drive; this.emit(); this.build(); } }, "Remove drive")))
        : h("button", { class: "btn small", onclick: () => { m.drive = { target: m.masses[m.masses.length - 1]?.name || "", amplitude: 10, frequency: 1 }; this.emit(); this.build(); } }, "Add drive force"))));

    // Sweep
    inner.append(sweepCard(m, sweepOptions(m), () => this.emit()));
    inner.append(this.errEl);
    this.el.replaceChildren(inner);
    this.setRun(this.run);
  }

  switchMode(mode) {
    if (mode === "visual") {
      try { this.model = JSON.parse(this.text); this.parseError = null; }
      catch (e) { this.parseError = e.message; this.validate(); return; }
    }
    this.mode = mode;
    this.build();
    this.validate();
  }

  play() {
    if (!this.run) return;
    const t = this.run.signals[0].time;
    const n = t.length;
    if (this.frame >= n - 1) this.frame = 0;
    this.playing = true;
    this.playBtn.textContent = "Pause";
    const start = performance.now(), t0 = t[this.frame], span = t[n - 1] - t[0];
    const speed = span > 0 ? Math.max(1, span / 6) : 1; // replay long runs in about 6 s
    const tick = now => {
      if (!this.playing) return;
      const target = t0 + (now - start) / 1000 * speed;
      while (this.frame < n - 1 && t[this.frame] < target) this.frame++;
      this.slider.value = String(this.frame);
      this.drawScene();
      if (this.frame >= n - 1) { this.stop(); return; }
      this.raf = requestAnimationFrame(tick);
    };
    this.raf = requestAnimationFrame(tick);
  }

  stop() {
    this.playing = false;
    cancelAnimationFrame(this.raf);
    if (this.playBtn) this.playBtn.textContent = "Play";
  }

  drawScene() {
    if (!this.svg || !this.model) return;
    const m = this.model;
    const masses = m.masses || [];
    const W = 900, top = 40, groundY = 168;
    const wallX = 46;
    const n = Math.max(1, masses.length);
    const spacing = Math.min(220, (W - wallX - 90) / n);
    const maxMass = Math.max(...masses.map(x => x.mass || 1), 1);
    const size = x => 34 + 30 * Math.sqrt((x.mass || 1) / maxMass);
    // Displacement scale: fit the largest motion of the run (or initial state).
    let maxDisp = 0;
    const disp = {};
    masses.forEach(x => {
      let d = x.x0 || 0;
      if (this.run) {
        const sig = this.run.signals.find(g => g.label === `${x.name} position`);
        if (sig) {
          d = sig.values[Math.min(this.frame, sig.values.length - 1)];
          for (const v of sig.values) maxDisp = Math.max(maxDisp, Math.abs(v));
        }
      } else maxDisp = Math.max(maxDisp, Math.abs(d));
      disp[x.name] = d;
    });
    const scale = maxDisp > 0 ? spacing * 0.28 / maxDisp : 0;
    const centers = {};
    masses.forEach((x, i) => { centers[x.name] = wallX + spacing * (i + 1) + (disp[x.name] || 0) * scale; });
    const edge = (name, side) => {
      if (name === "wall") return wallX;
      const x = masses.find(q => q.name === name);
      return centers[name] + (side * size(x)) / 2;
    };
    const kids = [];
    // ground and wall
    kids.push(s("line", { x1: wallX, y1: groundY, x2: W - 20, y2: groundY, stroke: "#2b313c", "stroke-width": 2 }));
    for (let y = 22; y < groundY; y += 12) kids.push(s("line", { x1: wallX - 12, y1: y + 10, x2: wallX, y2: y, stroke: "#3a4150", "stroke-width": 1.5 }));
    kids.push(s("line", { x1: wallX, y1: 18, x2: wallX, y2: groundY, stroke: "#5a6273", "stroke-width": 3 }));
    // springs (lanes avoid overlap)
    const lanes = [];
    (m.springs || []).forEach((sp, i) => {
      const ia = sp.a === "wall" ? -1 : masses.findIndex(x => x.name === sp.a);
      const ib = sp.b === "wall" ? -1 : masses.findIndex(x => x.name === sp.b);
      if ((sp.a !== "wall" && ia < 0) || (sp.b !== "wall" && ib < 0)) return;
      const [l, r] = ia <= ib ? [sp.a, sp.b] : [sp.b, sp.a];
      const x1 = edge(l, 1), x2 = edge(r, -1);
      const span = [Math.min(ia, ib), Math.max(ia, ib)];
      let lane = 0;
      while (lanes.some(o => o.lane === lane && o.span[0] < span[1] && span[0] < o.span[1])) lane++;
      lanes.push({ lane, span });
      const y = top + 34 + lane * 26 - (sp.c > 0 ? 9 : 0);
      kids.push(spring(x1, x2, y, `k${i + 1}`));
      if (sp.c > 0) kids.push(damper(x1, x2, y + 20));
    });
    // masses
    masses.forEach((x, i) => {
      const sz = size(x), cx = centers[x.name];
      const g = s("g", {});
      g.append(s("rect", { x: cx - sz / 2, y: groundY - sz - 2, width: sz, height: sz, rx: 6, fill: i % 2 ? "#3a1c24" : "#4a1a26", stroke: "#ff5b72", "stroke-width": 1.5 }));
      g.append(s("text", { x: cx, y: groundY - sz / 2 + 2, "text-anchor": "middle", "dominant-baseline": "middle", fill: "#ffe3e7", "font-size": 16, "font-weight": 600, "font-family": "Inter, system-ui" }, x.name));
      g.append(s("text", { x: cx, y: groundY + 18, "text-anchor": "middle", fill: "#7d8595", "font-size": 14, "font-family": "JetBrains Mono, ui-monospace, monospace" }, `${num(x.mass)} kg`));
      kids.push(g);
    });
    if (m.drive && masses.some(x => x.name === m.drive.target)) {
      const x = masses.find(q => q.name === m.drive.target);
      const cx = centers[x.name] + size(x) / 2 + 6, y = groundY - size(x) / 2 - 2;
      kids.push(s("path", { d: `M${cx} ${y} h26 m-8 -6 l8 6 l-8 6`, stroke: "#f2c14e", "stroke-width": 2, fill: "none" }));
      kids.push(s("text", { x: cx + 32, y: y + 4, fill: "#f2c14e", "font-size": 14, "font-family": "Inter, system-ui" }, "F(t)"));
    }
    this.svg.replaceChildren(...kids);
    if (this.run && this.timeLabel) {
      const t = this.run.signals[0].time[this.frame] ?? 0;
      this.timeLabel.textContent = `t = ${t.toFixed(3)} s · ${this.run.title}`;
    }
  }
}

function spring(x1, x2, y, label) {
  const len = x2 - x1;
  const g = s("g", {});
  if (len < 8) return g;
  const lead = Math.min(14, len * 0.15), coils = 9, amp = 8;
  const start = x1 + lead, body = len - 2 * lead, step = body / (coils * 2);
  let d = `M${x1} ${y} L${start} ${y}`;
  for (let k = 0; k < coils * 2; k++) d += ` L${(start + step * (k + 0.5)).toFixed(1)} ${y + (k % 2 ? amp : -amp)}`;
  d += ` L${start + body} ${y} L${x2} ${y}`;
  g.append(s("path", { d, fill: "none", stroke: "#9aa6ba", "stroke-width": 1.6, "stroke-linejoin": "round" }));
  g.append(s("text", { x: (x1 + x2) / 2, y: y - 13, "text-anchor": "middle", fill: "#8891a2", "font-size": 13, "font-family": "JetBrains Mono, ui-monospace, monospace" }, label));
  return g;
}

function damper(x1, x2, y) {
  const len = x2 - x1, mid = x1 + len / 2;
  const g = s("g", { stroke: "#6f7a8e", "stroke-width": 1.5, fill: "none" });
  if (len < 30) return g;
  g.append(s("path", { d: `M${x1} ${y} H${mid - 6} M${mid - 14} ${y - 7} H${mid + 6} V${y + 7} H${mid - 14} M${mid - 4} ${y - 5} V${y + 5} M${mid - 4} ${y} H${x2}` }));
  return g;
}

/** Shared sweep card used by scene and circuit editors. */
export function sweepCard(m, options, emit) {
  const sw = m.sweep;
  const body = h("div", { class: "card-body" });
  const render = () => {
    body.replaceChildren();
    if (!m.sweep) {
      body.append(h("button", { class: "btn small", onclick: () => { m.sweep = { param: options[options.length - 1]?.value || "", start: 0, stop: 1, count: 5 }; emit(); render(); } }, "Set up a sweep"));
      return;
    }
    const sw = m.sweep;
    if (!options.some(o => o.value === sw.param)) options = [{ value: sw.param, label: sw.param }, ...options];
    const numField = (label, key) => h("label", { class: "field" }, h("span", {}, label),
      h("input", { class: "num", value: num(sw[key]), oninput: e => { const v = Number(e.target.value); e.target.classList.toggle("bad", !isFinite(v)); if (isFinite(v)) { sw[key] = key === "count" ? Math.round(v) : v; emit(); } } }));
    body.append(h("div", { class: "grid-form" },
      h("label", { class: "field", style: { gridColumn: "span 2" } }, h("span", {}, "Parameter"),
        h("select", { class: "sel", onchange: e => { sw.param = e.target.value; emit(); } }, options.map(o => h("option", { value: o.value, selected: o.value === sw.param }, o.label)))),
      numField("From", "start"), numField("To", "stop"), numField("Runs", "count")),
      h("div", { class: "add-row" }, h("button", { class: "btn small ghost", onclick: () => { delete m.sweep; emit(); render(); } }, "Remove sweep")));
  };
  render();
  void sw;
  return h("div", { class: "card" }, h("div", { class: "card-head" }, "Parameter sweep", h("span", { class: "hint" }, "Press Sweep to run every value and overlay them")), body);
}
