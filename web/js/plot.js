// A small, fast canvas line plot: nice ticks with SI prefixes, hover
// readout, drag-to-zoom, double-click to reset, min/max decimation.

import { siScale, si, trimNum } from "./util.js";

export const PALETTE = ["#ff5b72", "#5fb4f0", "#f2c14e", "#6fd39a", "#c68cff", "#ff9a52", "#4fd1c5", "#e8e8ec", "#f78fb3", "#9bb5ff"];

function niceStep(range, target) {
  const raw = range / Math.max(1, target);
  const mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const r = raw / mag;
  return (r < 1.5 ? 1 : r < 3 ? 2 : r < 7 ? 5 : 10) * mag;
}

function ticks(lo, hi, target) {
  if (!(hi > lo)) return [lo];
  const step = niceStep(hi - lo, target);
  const out = [];
  for (let v = Math.ceil(lo / step) * step; v <= hi + step * 1e-9; v += step) out.push(Math.abs(v) < step * 1e-9 ? 0 : v);
  return out;
}

function lowerBound(arr, x) {
  let lo = 0, hi = arr.length;
  while (lo < hi) { const m = (lo + hi) >> 1; if (arr[m] < x) lo = m + 1; else hi = m; }
  return lo;
}

export class Plot {
  constructor(canvas, tip, { onEmpty } = {}) {
    this.canvas = canvas;
    this.tip = tip;
    this.series = [];
    this.view = null; // {x0,x1,y0,y1} when zoomed
    this.hoverX = null;
    this.drag = null;
    this.onEmpty = onEmpty;
    new ResizeObserver(() => this.draw()).observe(canvas);
    canvas.addEventListener("mousemove", e => this.move(e));
    canvas.addEventListener("mouseleave", () => { this.hoverX = null; this.drag = null; this.tip.hidden = true; this.draw(); });
    canvas.addEventListener("mousedown", e => { if (e.button === 0) { const p = this.local(e); this.drag = { x: p.x, y: p.y, x2: p.x, y2: p.y }; } });
    window.addEventListener("mouseup", () => this.finishDrag());
    canvas.addEventListener("dblclick", () => this.reset());
  }

  set(series, { keepView = false } = {}) {
    this.series = series.filter(s => s.x?.length && s.y?.length);
    for (const s of this.series) {
      s.sorted = true;
      for (let i = 1; i < s.x.length; i++) if (!(s.x[i] >= s.x[i - 1])) { s.sorted = false; break; }
    }
    if (!keepView) this.view = null;
    this.draw();
  }

  reset() { this.view = null; this.draw(); }

  local(e) {
    const r = this.canvas.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  }

  bounds() {
    let x0 = Infinity, x1 = -Infinity, y0 = Infinity, y1 = -Infinity;
    for (const s of this.series) {
      const n = Math.min(s.x.length, s.y.length);
      for (let i = 0; i < n; i++) {
        const x = s.x[i], y = s.y[i];
        if (!isFinite(x) || !isFinite(y)) continue;
        if (x < x0) x0 = x; if (x > x1) x1 = x;
        if (y < y0) y0 = y; if (y > y1) y1 = y;
      }
    }
    if (!isFinite(x0)) return null;
    if (x0 === x1) { x0 -= 0.5; x1 += 0.5; }
    if (y0 === y1) { const d = Math.abs(y0) * 0.1 || 1; y0 -= d; y1 += d; }
    const pad = (y1 - y0) * 0.06;
    return { x0, x1, y0: y0 - pad, y1: y1 + pad };
  }

  layout() {
    const dpr = window.devicePixelRatio || 1;
    const w = this.canvas.clientWidth, hgt = this.canvas.clientHeight;
    if (this.canvas.width !== Math.round(w * dpr) || this.canvas.height !== Math.round(hgt * dpr)) {
      this.canvas.width = Math.round(w * dpr);
      this.canvas.height = Math.round(hgt * dpr);
    }
    return { dpr, w, h: hgt, l: 62, r: 14, t: 12, b: 40 };
  }

  draw() {
    const ctx = this.canvas.getContext("2d");
    const L = this.layout();
    ctx.setTransform(L.dpr, 0, 0, L.dpr, 0, 0);
    ctx.clearRect(0, 0, L.w, L.h);
    const b = this.view || this.bounds();
    this.onEmpty?.(!b);
    if (!b || L.w < 80 || L.h < 60) { this.frame = null; return; }
    const pw = L.w - L.l - L.r, ph = L.h - L.t - L.b;
    const X = x => L.l + (x - b.x0) / (b.x1 - b.x0) * pw;
    const Y = y => L.t + (1 - (y - b.y0) / (b.y1 - b.y0)) * ph;
    this.frame = { b, L, X, Y, pw, ph };

    const [xs, xp] = siScale(Math.max(Math.abs(b.x0), Math.abs(b.x1)));
    const [ys, yp] = siScale(Math.max(Math.abs(b.y0), Math.abs(b.y1)));
    const xt = ticks(b.x0, b.x1, Math.max(3, Math.floor(pw / 90)));
    const yt = ticks(b.y0, b.y1, Math.max(3, Math.floor(ph / 46)));

    ctx.font = "11px Inter, system-ui, sans-serif";
    ctx.lineWidth = 1;
    // grid
    ctx.strokeStyle = "#1e232c";
    ctx.beginPath();
    for (const v of xt) { const x = Math.round(X(v)) + 0.5; ctx.moveTo(x, L.t); ctx.lineTo(x, L.t + ph); }
    for (const v of yt) { const y = Math.round(Y(v)) + 0.5; ctx.moveTo(L.l, y); ctx.lineTo(L.l + pw, y); }
    ctx.stroke();
    if (b.y0 < 0 && b.y1 > 0) {
      ctx.strokeStyle = "#323946";
      ctx.beginPath(); const y = Math.round(Y(0)) + 0.5; ctx.moveTo(L.l, y); ctx.lineTo(L.l + pw, y); ctx.stroke();
    }
    ctx.strokeStyle = "#2c323d";
    ctx.strokeRect(L.l + 0.5, L.t + 0.5, pw, ph);

    // tick labels
    ctx.fillStyle = "#7d8595";
    ctx.textAlign = "center"; ctx.textBaseline = "top";
    for (const v of xt) ctx.fillText(trimNum((v / xs).toPrecision(4)), X(v), L.t + ph + 6);
    ctx.textAlign = "right"; ctx.textBaseline = "middle";
    for (const v of yt) ctx.fillText(trimNum((v / ys).toPrecision(4)), L.l - 7, Y(v));

    // axis titles
    const first = this.series[0] || {};
    const xUnit = first.xunit ?? "s";
    const xName = first.xlabel || "time";
    ctx.textAlign = "center"; ctx.textBaseline = "bottom"; ctx.fillStyle = "#99a1b0";
    ctx.fillText(`${xName}${xp || xUnit ? ` (${xp}${xUnit})` : ""}`, L.l + pw / 2, L.h - 4);
    const units = [...new Set(this.series.map(s => s.unit || ""))];
    const yTitle = units.length === 1 ? (units[0] || yp ? `${yp}${units[0]}` : "") : (yp ? `×${si(ys)}` : "");
    if (yTitle) {
      ctx.save(); ctx.translate(13, L.t + ph / 2); ctx.rotate(-Math.PI / 2);
      ctx.textBaseline = "middle"; ctx.fillText(yTitle, 0, 0); ctx.restore();
    }

    // series
    ctx.save();
    ctx.beginPath(); ctx.rect(L.l, L.t, pw, ph); ctx.clip();
    for (const s of this.series) this.drawSeries(ctx, s, b, X, Y, pw);
    ctx.restore();

    // hover
    if (this.hoverX != null && !this.drag) {
      const x = X(this.hoverX);
      ctx.strokeStyle = "rgba(220, 224, 232, .35)"; ctx.setLineDash([3, 3]);
      ctx.beginPath(); ctx.moveTo(Math.round(x) + 0.5, L.t); ctx.lineTo(Math.round(x) + 0.5, L.t + ph); ctx.stroke();
      ctx.setLineDash([]);
      for (const s of this.series) {
        const p = this.nearest(s, this.hoverX);
        if (!p) continue;
        ctx.fillStyle = s.color; ctx.strokeStyle = "#0d0f13"; ctx.lineWidth = 2;
        ctx.beginPath(); ctx.arc(X(p[0]), Y(p[1]), 3.5, 0, Math.PI * 2); ctx.fill(); ctx.stroke();
      }
    }
    if (this.drag) {
      const d = this.drag;
      ctx.fillStyle = "rgba(255, 91, 114, .10)"; ctx.strokeStyle = "rgba(255, 91, 114, .6)"; ctx.lineWidth = 1;
      const x = Math.min(d.x, d.x2), y = Math.min(d.y, d.y2);
      ctx.fillRect(x, y, Math.abs(d.x2 - d.x), Math.abs(d.y2 - d.y));
      ctx.strokeRect(x + 0.5, y + 0.5, Math.abs(d.x2 - d.x), Math.abs(d.y2 - d.y));
    }
  }

  drawSeries(ctx, s, b, X, Y, pw) {
    const n = Math.min(s.x.length, s.y.length);
    let i0 = 0, i1 = n;
    if (s.sorted) {
      i0 = Math.max(0, lowerBound(s.x, b.x0) - 1);
      i1 = Math.min(n, lowerBound(s.x, b.x1) + 2);
    }
    const visible = i1 - i0;
    ctx.strokeStyle = s.color;
    ctx.lineWidth = s.width || 1.6;
    ctx.lineJoin = "round";
    ctx.setLineDash(s.dash || []);
    ctx.beginPath();
    if (s.sorted && visible > pw * 3) {
      // min/max per pixel column keeps peaks while drawing few segments
      let col = -1, mn = 0, mx = 0, started = false;
      const flush = () => {
        if (col < 0) return;
        if (!started) { ctx.moveTo(col, Y(mn)); started = true; } else ctx.lineTo(col, Y(mn));
        ctx.lineTo(col, Y(mx));
      };
      for (let i = i0; i < i1; i++) {
        const y = s.y[i];
        if (!isFinite(y)) continue;
        const c = Math.round(X(s.x[i]));
        if (c !== col) { flush(); col = c; mn = mx = y; }
        else { if (y < mn) mn = y; if (y > mx) mx = y; }
      }
      flush();
    } else {
      let pen = false;
      for (let i = i0; i < i1; i++) {
        const y = s.y[i];
        if (!isFinite(y)) { pen = false; continue; }
        if (!pen) { ctx.moveTo(X(s.x[i]), Y(y)); pen = true; } else ctx.lineTo(X(s.x[i]), Y(y));
      }
    }
    ctx.stroke();
    ctx.setLineDash([]);
  }

  nearest(s, x) {
    const n = Math.min(s.x.length, s.y.length);
    if (!n) return null;
    if (!s.sorted) {
      let best = 0;
      for (let k = 1; k < n; k++) if (Math.abs(s.x[k] - x) < Math.abs(s.x[best] - x)) best = k;
      return [s.x[best], s.y[best]];
    }
    let i = lowerBound(s.x, x);
    if (i >= n) i = n - 1;
    if (i > 0 && Math.abs(s.x[i - 1] - x) < Math.abs(s.x[i] - x)) i--;
    return [s.x[i], s.y[i]];
  }

  move(e) {
    const p = this.local(e);
    if (this.drag) { this.drag.x2 = p.x; this.drag.y2 = p.y; this.draw(); return; }
    const f = this.frame;
    if (!f || p.x < f.L.l || p.x > f.L.l + f.pw || p.y < f.L.t || p.y > f.L.t + f.ph) {
      this.hoverX = null; this.tip.hidden = true; this.draw(); return;
    }
    this.hoverX = f.b.x0 + (p.x - f.L.l) / f.pw * (f.b.x1 - f.b.x0);
    this.draw();
    const first = this.series[0] || {};
    const rows = [`<div style="color:#8d95a5">${esc(first.xlabel || "time")} = ${si(this.hoverX, first.xunit ?? "s")}</div>`];
    for (const s of this.series.slice(0, 12)) {
      const q = this.nearest(s, this.hoverX);
      if (q) rows.push(`<div><span class="sw" style="background:${s.color}"></span>${esc(s.label)}: <b>${si(q[1], s.unit)}</b></div>`);
    }
    this.tip.innerHTML = rows.join("");
    this.tip.hidden = false;
    const wrap = this.canvas.getBoundingClientRect();
    const tw = this.tip.offsetWidth;
    let left = p.x + 14;
    if (left + tw > wrap.width - 4) left = p.x - tw - 14;
    this.tip.style.left = `${Math.max(4, left)}px`;
    this.tip.style.top = `${Math.max(4, Math.min(p.y - 10, wrap.height - this.tip.offsetHeight - 4))}px`;
  }

  finishDrag() {
    const d = this.drag, f = this.frame;
    this.drag = null;
    if (!d || !f) return;
    if (Math.abs(d.x2 - d.x) < 6) { this.draw(); return; }
    const toX = px => f.b.x0 + (px - f.L.l) / f.pw * (f.b.x1 - f.b.x0);
    const toY = py => f.b.y0 + (1 - (py - f.L.t) / f.ph) * (f.b.y1 - f.b.y0);
    const v = { x0: toX(Math.min(d.x, d.x2)), x1: toX(Math.max(d.x, d.x2)), y0: f.b.y0, y1: f.b.y1 };
    if (Math.abs(d.y2 - d.y) >= 12) { v.y0 = toY(Math.max(d.y, d.y2)); v.y1 = toY(Math.min(d.y, d.y2)); }
    this.view = v;
    this.draw();
  }
}

function esc(s) { return String(s).replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])); }
