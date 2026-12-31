// Axes, zoom, pan, hover and export shared by the plot, field and animation
// views. A chart has one x axis and one or more panels stacked over it.

import { h } from "../dom.js";
import { on } from "../store.js";
import { THEMES, theme } from "./color.js";
import { SvgCtx } from "./svgctx.js";

const FONT = "11px system-ui, sans-serif";

/** Tick positions (in axis space: log10 for log axes) with labels. */
export function ticks(lo, hi, count, log) {
  if (log && hi - lo >= 1) {
    const step = Math.max(1, Math.ceil((hi - lo) / count)), out = [];
    for (let e = Math.ceil(lo - 1e-9); e <= hi + 1e-9; e += step) out.push({ at: e, label: decade(e) });
    if (step === 1) for (let e = Math.floor(lo); e <= hi; e++) for (let k = 2; k < 10; k++) { const at = e + Math.log10(k); if (at > lo && at < hi) out.push({ at, minor: true }); }
    return out;
  }
  if (log) return ticks(10 ** lo, 10 ** hi, count, false).filter(t => +t.v > 0).map(t => ({ ...t, at: Math.log10(t.v) }));
  const raw = (hi - lo) / Math.max(1, count), mag = 10 ** Math.floor(Math.log10(raw)), n = raw / mag;
  const step = (n < 1.5 ? 1 : n < 3.5 ? 2 : n < 7.5 ? 5 : 10) * mag;
  const out = [], big = Math.max(Math.abs(lo), Math.abs(hi));
  const exp = big >= 1e5 || big < 1e-3 ? Math.floor(Math.log10(big) / 3) * 3 : 0, scale = 10 ** exp;
  const dec = Math.max(0, -Math.floor(Math.log10(step / scale) + 1e-9));
  if (!(step > 0) || !(big / step < 1e13)) return out; // nothing sensible fits between the ends
  const first = Math.ceil(lo / step - 1e-9);
  for (let k = 0; k < 100 && (first + k) * step <= hi + step * 1e-9; k++) {
    const v = (first + k) * step;
    out.push({ at: v, v, label: v === 0 ? "0" : (v / scale).toFixed(Math.min(dec, 12)).replace("-", "−") });
  }
  out.exp = exp;
  return out;
}
const SUP = "⁰¹²³⁴⁵⁶⁷⁸⁹";
const decade = e => e >= -2 && e <= 3 ? String(+(10 ** e).toPrecision(1)) : "10" + (e < 0 ? "⁻" : "") + [...String(Math.abs(e))].map(c => SUP[c]).join("");

export class Chart {
  /** opts: {signal, wheel: always when false only after a click, equal, label} */
  constructor(opts = {}) {
    this.opts = opts;
    this.x = { lo: 0, hi: 1 };
    this.panels = [{ lo: 0, hi: 1 }];
    this.canvas = h("canvas", { tabindex: 0, role: "img", "aria-label": opts.label || "Chart" });
    this.tip = h("div.chart-tip", { hidden: true });
    this.el = h("div.chart", this.canvas, this.tip);
    this.ro = new ResizeObserver(() => this.draw());
    this.ro.observe(this.el);
    opts.signal?.addEventListener("abort", () => this.ro.disconnect());
    on("theme", () => { this.restyle?.(); this.draw(); }, opts.signal);
    this.bind();
  }

  theme() { return theme(); }

  // ---------- to be provided by a view ----------
  paint() {}               // paint(ctx, panel, theme): draw inside the panel
  overlay() {}             // overlay(ctx, theme): draw after all panels
  hover() { return null; } // hover(px, py): {x, y, rows|text} or null
  rightMargin() { return 16; }

  // ---------- scales ----------
  /** Data to pixels. */
  px(v) { const { a, r } = this.fx; return r.x + ((this.x.log ? Math.log10(v) : v) - a.lo) / (a.hi - a.lo) * r.w; }
  py(p, v) { const { a, r } = p.f; return r.y + r.h - ((p.log ? Math.log10(v) : v) - a.lo) / (a.hi - a.lo) * r.h; }
  ix(px) { const { a, r } = this.fx, v = a.lo + (px - r.x) / r.w * (a.hi - a.lo); return this.x.log ? 10 ** v : v; }
  iy(p, py) { const { a, r } = p.f, v = a.lo + (r.y + r.h - py) / r.h * (a.hi - a.lo); return p.log ? 10 ** v : v; }

  /** Set the full extent; the view starts there. */
  extent(x, ys) {
    const fit = (axis, [lo, hi], pad) => {
      if (axis.log) { lo = Math.log10(lo); hi = Math.log10(hi); }
      // Values that differ only by rounding are one value, not a curve.
      if (!(hi - lo > 1e-9 * Math.max(Math.abs(lo), Math.abs(hi)))) { const c = (lo + hi) / 2 || 0, d = Math.abs(c) * 0.1 || 1; lo = c - d; hi = c + d; }
      const m = (hi - lo) * pad;
      axis.home = { lo: lo - m, hi: hi + m };
      Object.assign(axis, axis.home);
    };
    const pad = this.opts.pad ?? 0.05;
    fit(this.x, x, this.opts.equal ? pad : this.opts.xpad || 0);
    this.panels.forEach((p, i) => fit(p, ys[i], pad));
  }
  get zoomed() { return [this.x, ...this.panels].some(a => a.home && (Math.abs(a.lo - a.home.lo) + Math.abs(a.hi - a.home.hi)) > 1e-9 * (a.home.hi - a.home.lo)); }
  reset() { for (const a of [this.x, ...this.panels]) if (a.home) { a.lo = a.home.lo; a.hi = a.home.hi; } this.draw(); }

  zoom(factor, cx, cy, axes = "xy") {
    const about = (a, at) => { const lo = at + (a.lo - at) * factor, hi = at + (a.hi - at) * factor; if (hi - lo > 1e-10 * Math.max(Math.abs(lo), Math.abs(hi))) { a.lo = lo; a.hi = hi; } };
    this.freeze();
    const { r } = this.fx;
    const tx = cx == null ? (this.x.lo + this.x.hi) / 2 : this.x.lo + (cx - r.x) / r.w * (this.x.hi - this.x.lo);
    if (axes.includes("x")) about(this.x, tx);
    const p = cy == null ? null : this.panelAt(cy);
    if (axes.includes("y")) for (const q of p ? [p] : this.panels) {
      const g = q.f.r;
      about(q, cy == null ? (q.lo + q.hi) / 2 : q.lo + (g.y + g.h - cy) / g.h * (q.hi - q.lo));
    }
    this.draw();
  }
  pan(dx, dy, panel) {
    this.freeze();
    const mx = -dx / this.fx.r.w * (this.x.hi - this.x.lo);
    this.x.lo += mx; this.x.hi += mx;
    for (const p of panel ? [panel] : this.panels) { const my = dy / p.f.r.h * (p.hi - p.lo); p.lo += my; p.hi += my; }
    this.draw();
  }
  /** With equal scales the drawn range is wider than asked; adopt it before changing it. */
  freeze() { if (this.opts.equal) { Object.assign(this.x, this.fx.a); this.panels.forEach(p => Object.assign(p, p.f.a)); } }
  panelAt(y) { return this.panels.find(p => y >= p.f.r.y - 6 && y <= p.f.r.y + p.f.r.h + 6); }

  // ---------- drawing ----------
  draw() {
    cancelAnimationFrame(this.raf);
    this.raf = requestAnimationFrame(() => {
      const w = this.el.clientWidth, h2 = this.el.clientHeight, dpr = Math.min(3, devicePixelRatio || 1);
      if (w < 20 || h2 < 20) return;
      if (this.canvas.width !== Math.round(w * dpr) || this.canvas.height !== Math.round(h2 * dpr)) { this.canvas.width = Math.round(w * dpr); this.canvas.height = Math.round(h2 * dpr); }
      const g = this.canvas.getContext("2d");
      g.setTransform(dpr, 0, 0, dpr, 0, 0);
      this.render(g, w, h2, theme(), 0);
      if (this.box) { const b = this.box; g.fillStyle = theme().series[0]; g.globalAlpha = 0.15; g.fillRect(b.x, b.y, b.w, b.h); g.globalAlpha = 1; g.strokeStyle = theme().series[0]; g.lineWidth = 1; g.strokeRect(b.x, b.y, b.w, b.h); }
      this.onDraw?.();
    });
  }

  render(g, w, height, t, top) {
    g.save();
    g.fillStyle = t.bg;
    g.fillRect(0, 0, w, height);
    g.font = FONT;
    const yCount = p => Math.max(2, Math.min(8, Math.floor(p.f.r.h / 42)));
    const gap = 12, bottom = this.x.label ? 38 : 24, right = this.rightMargin(g);
    top += 10;
    const total = height - top - bottom - gap * (this.panels.length - 1), weights = this.panels.reduce((s, p) => s + (p.weight || 1), 0);
    let y = top;
    for (const p of this.panels) { const ph = Math.max(20, total * (p.weight || 1) / weights); p.f = { a: { lo: p.lo, hi: p.hi }, r: { x: 0, y, w: 0, h: ph } }; y += ph + gap; }
    let left = 0;
    for (const p of this.panels) { p.t = ticks(p.lo, p.hi, yCount(p), p.log); left = Math.max(left, ...p.t.filter(k => k.label).map(k => g.measureText(k.label).width)); }
    left = Math.ceil(left) + (this.panels.some(p => p.label) ? 28 : 14);
    const pw = Math.max(20, w - left - right);
    this.fx = { a: { lo: this.x.lo, hi: this.x.hi }, r: { x: left, w: pw } };
    if (this.opts.equal) {
      const p = this.panels[0], sx = (this.x.hi - this.x.lo) / pw, sy = (p.hi - p.lo) / p.f.r.h, s = Math.max(sx, sy);
      const grow = (a, px) => { const c = (a.lo + a.hi) / 2, d = s * px / 2; return { lo: c - d, hi: c + d }; };
      this.fx.a = grow(this.x, pw); p.f.a = grow(p, p.f.r.h);
      p.t = ticks(p.f.a.lo, p.f.a.hi, yCount(p), false);
    }
    const xt = ticks(this.fx.a.lo, this.fx.a.hi, Math.max(2, Math.floor(pw / 80)), this.x.log);
    for (const p of this.panels) {
      const r = Object.assign(p.f.r, { x: left, w: pw });
      g.lineWidth = 1;
      if (this.opts.grid !== false) {
        g.strokeStyle = t.grid;
        for (const minor of [true, false]) {
          g.globalAlpha = minor ? 0.5 : 1;
          g.beginPath();
          for (const k of xt) if (!!k.minor === minor) { const x = Math.round(left + (k.at - this.fx.a.lo) / (this.fx.a.hi - this.fx.a.lo) * pw) + 0.5; g.moveTo(x, r.y); g.lineTo(x, r.y + r.h); }
          for (const k of p.t) if (!!k.minor === minor) { const v = Math.round(r.y + r.h - (k.at - p.f.a.lo) / (p.f.a.hi - p.f.a.lo) * r.h) + 0.5; g.moveTo(left, v); g.lineTo(left + pw, v); }
          g.stroke();
        }
        g.globalAlpha = 1;
      }
      g.save();
      g.beginPath(); g.rect(left, r.y, pw, r.h); g.clip();
      this.paint(g, p, t);
      g.restore();
      g.strokeStyle = t.axis; g.lineWidth = 1;
      g.beginPath(); g.moveTo(left + 0.5, r.y); g.lineTo(left + 0.5, r.y + r.h + 0.5); g.lineTo(left + pw, r.y + r.h + 0.5); g.stroke();
      g.fillStyle = t.muted; g.textAlign = "right"; g.textBaseline = "middle";
      for (const k of p.t) if (k.label) g.fillText(k.label, left - 6, r.y + r.h - (k.at - p.f.a.lo) / (p.f.a.hi - p.f.a.lo) * r.h);
      if (p.label || p.t.exp) {
        g.save(); g.translate(11, r.y + r.h / 2); g.rotate(-Math.PI / 2); g.textAlign = "center"; g.fillStyle = t.text;
        g.fillText(fit(g, (p.label || "") + power(p.t.exp), r.h), 0, 0); g.restore();
      }
    }
    const base = this.panels.at(-1).f.r;
    g.fillStyle = t.muted; g.textAlign = "center"; g.textBaseline = "top";
    let end = -Infinity;
    for (const k of xt) if (k.label) {
      const x = left + (k.at - this.fx.a.lo) / (this.fx.a.hi - this.fx.a.lo) * pw, tw = g.measureText(k.label).width;
      if (x - tw / 2 < end + 6 || x + tw / 2 > w) continue;
      g.fillText(k.label, x, base.y + base.h + 6); end = x + tw / 2;
    }
    if (this.x.label) { g.fillStyle = t.text; g.fillText(fit(g, this.x.label + power(xt.exp), pw), left + pw / 2, base.y + base.h + 21); }
    this.overlay(g, t);
    g.restore();
  }

  // ---------- input ----------
  bind() {
    const c = this.canvas, touches = new Map();
    let start = null;
    const at = e => { const b = c.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
    c.addEventListener("wheel", e => {
      if (!this.fx || (this.opts.wheel === false && !e.ctrlKey && document.activeElement !== c)) return;
      e.preventDefault();
      const [x, y] = at(e), inX = y > this.panels.at(-1).f.r.y + this.panels.at(-1).f.r.h, inY = x < this.fx.r.x;
      this.zoom(Math.exp(Math.max(-60, Math.min(60, e.deltaY)) * 0.004), x, y, inX ? "x" : inY && !this.opts.equal ? "y" : "xy");
    }, { passive: false });
    c.addEventListener("pointerdown", e => {
      if (!this.fx || e.button > 1) return;
      const p = at(e);
      touches.set(e.pointerId, p);
      this.hide();
      const mouse = e.pointerType === "mouse";
      if (!mouse && touches.size === 1 && !this.zoomed) { this.point(...p); start = null; return; }
      c.setPointerCapture(e.pointerId);
      start = { x: p[0], y: p[1], panel: this.panelAt(p[1]), box: mouse && !this.opts.equal && !e.shiftKey && e.button === 0 };
    });
    c.addEventListener("pointermove", e => {
      const p = at(e), was = touches.get(e.pointerId);
      if (!was) { if (e.pointerType === "mouse" && this.fx) this.point(...p); return; }
      if (touches.size === 2) {
        const other = [...touches].find(([id]) => id !== e.pointerId)[1], d = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1]) || 1;
        touches.set(e.pointerId, p);
        this.zoom(d(was, other) / d(p, other), (p[0] + other[0]) / 2, (p[1] + other[1]) / 2);
        return;
      }
      touches.set(e.pointerId, p);
      if (!start) { this.point(...p); return; }
      if (start.box) {
        const r = start.panel?.f.r;
        if (!r) return;
        const cx = v => Math.max(r.x, Math.min(r.x + r.w, v)), cy = v => Math.max(r.y, Math.min(r.y + r.h, v));
        const x0 = cx(start.x), x1 = cx(p[0]), y0 = cy(start.y), y1 = cy(p[1]);
        // A mostly horizontal drag zooms time only, which is what one wants for signals.
        const flat = Math.abs(y1 - y0) < 12;
        this.box = { x: Math.min(x0, x1), w: Math.abs(x1 - x0), y: flat ? r.y : Math.min(y0, y1), h: flat ? r.h : Math.abs(y1 - y0), flat };
        this.draw();
      } else this.pan(p[0] - was[0], p[1] - was[1], start.panel);
    });
    const up = e => {
      touches.delete(e.pointerId);
      const b = this.box;
      this.box = null;
      if (b && b.w > 5) {
        const X = this.x, P = start.panel, a = v => X.lo + (v - this.fx.r.x) / this.fx.r.w * (X.hi - X.lo), q = v => P.lo + (P.f.r.y + P.f.r.h - v) / P.f.r.h * (P.hi - P.lo);
        const nx = [a(b.x), a(b.x + b.w)];
        if (!b.flat) [P.lo, P.hi] = [q(b.y + b.h), q(b.y)];
        [X.lo, X.hi] = nx;
      }
      if (b) this.draw();
      start = null;
    };
    c.addEventListener("pointerup", up);
    c.addEventListener("pointercancel", up);
    c.addEventListener("pointerleave", e => { if (e.pointerType === "mouse") this.hide(); });
    c.addEventListener("dblclick", () => this.reset());
    c.addEventListener("keydown", e => {
      const k = { ArrowLeft: [40, 0], ArrowRight: [-40, 0], ArrowUp: [0, 40], ArrowDown: [0, -40] }[e.key];
      if (k && this.zoomed) this.pan(...k);
      else if (e.key === "+" || e.key === "=") this.zoom(0.8);
      else if (e.key === "-") this.zoom(1.25);
      else if (e.key === "0") this.reset();
      else return;
      e.preventDefault();
    });
    this.onDraw = () => { c.style.touchAction = this.zoomed ? "none" : "pan-y"; this.onView?.(); };
  }

  point(px, py) {
    const at = this.hover(px, py);
    if (!at) return this.hide();
    this.cursor = at;
    this.draw();
    const tip = this.tip;
    tip.replaceChildren(...[at.title && h("div.chart-tip-title", at.title), ...(at.rows || []).map(r => h("div.chart-tip-row", r.color && h("i", { style: { background: r.color } }), h("span", r.name), h("b", r.value)))].filter(Boolean));
    tip.hidden = false;
    const w = this.el.clientWidth, H = this.el.clientHeight, b = tip.getBoundingClientRect();
    const x = at.x + 14 + b.width > w ? at.x - 14 - b.width : at.x + 14;
    tip.style.transform = `translate(${Math.max(2, x)}px, ${Math.max(2, Math.min(H - b.height - 2, at.y - b.height / 2))}px)`;
  }
  hide() { if (!this.tip.hidden) { this.tip.hidden = true; this.cursor = null; this.draw(); } }

  // ---------- export: always on white, with the title and legend drawn in ----------
  exportTo(g, w, height, title, legend = []) {
    const t = THEMES.light, cur = this.cursor;
    this.cursor = null;
    g.fillStyle = t.bg; g.fillRect(0, 0, w, height);
    let top = 0;
    const rows = [];
    g.font = "12px system-ui, sans-serif";
    if (legend.length > 1) { let row = [], x = 16; for (const l of legend) { const lw = g.measureText(l.name).width + 40; if (x + lw > w && row.length) { rows.push(row); row = []; x = 16; } row.push({ ...l, x }); x += lw; } rows.push(row); }
    top = (title ? 26 : 4) + rows.length * 18;
    this.restyle?.(t);
    this.render(g, w, height, t, top);
    if (title) { g.font = "600 14px system-ui, sans-serif"; g.fillStyle = t.text; g.textAlign = "left"; g.textBaseline = "top"; g.fillText(title, 16, 9); }
    g.font = "12px system-ui, sans-serif"; g.textBaseline = "middle"; g.textAlign = "left";
    rows.forEach((row, i) => row.forEach(l => { const y = 38 + i * 18; g.strokeStyle = l.color(t); g.lineWidth = 2; g.setLineDash(l.dash || []); g.beginPath(); g.moveTo(l.x, y); g.lineTo(l.x + 18, y); g.stroke(); g.setLineDash([]); g.fillStyle = t.text; g.fillText(l.name, l.x + 24, y); }));
    this.restyle?.();
    this.cursor = cur;
    this.draw();
  }
  svg(title, legend, w = 900, height = 560) { const g = new SvgCtx(w, height); this.exportTo(g, w, height, title, legend); return new Blob([g.toString()], { type: "image/svg+xml" }); }
  png(title, legend, w = 900, height = 560) {
    const c = document.createElement("canvas");
    c.width = w * 2; c.height = height * 2;
    const g = c.getContext("2d");
    g.scale(2, 2);
    this.exportTo(g, w, height, title, legend);
    return new Promise(r => c.toBlob(r, "image/png"));
  }
}

const power = e => e ? ` ×10${e < 0 ? "⁻" : ""}${[...String(Math.abs(e))].map(c => SUP[c]).join("")}` : "";
function fit(g, s, w) { if (g.measureText(s).width <= w) return s; while (s.length > 3 && g.measureText(s + "…").width > w) s = s.slice(0, -1); return s + "…"; }

/** A vertical colour bar at the right edge, drawn on the chart. */
export function colorBar(g, t, x, y, height, table, [lo, hi], label) {
  const steps = Math.min(128, Math.round(height));
  for (let i = 0; i < steps; i++) {
    const k = Math.round((1 - i / (steps - 1)) * 255) * 3;
    g.fillStyle = `rgb(${table[k]},${table[k + 1]},${table[k + 2]})`;
    g.fillRect(x, y + i * height / steps, 12, height / steps + 0.6);
  }
  g.font = FONT; g.fillStyle = t.muted; g.textAlign = "left"; g.textBaseline = "middle";
  const tk = ticks(lo, hi, Math.max(2, Math.floor(height / 45)), false);
  for (const k of tk) g.fillText(k.label, x + 17, y + height - (k.at - lo) / (hi - lo) * height);
  g.save(); g.translate(x + 60, y + height / 2); g.rotate(-Math.PI / 2); g.textAlign = "center"; g.fillStyle = t.text;
  g.fillText(fit(g, label + power(tk.exp), height), 0, 0); g.restore();
}
