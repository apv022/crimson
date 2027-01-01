// Values on a regular 2D grid, with optional arrows.

import { axisLabel, num, withUnit, h } from "../dom.js";
import { Chart, colorBar } from "./chart.js";
import { MAPS, autoMap, lut, range, spanFor } from "./color.js";
import { csv } from "./plot.js";

export function fieldView(view, { signal, wheel } = {}) {
  const f = view.field, full = range(f.values);
  let map = autoMap(full), smooth = f.nx * f.ny > 1600, arrows = !!(f.u?.length && f.v?.length), dark = null, img = null;
  const chart = new Chart({ signal, wheel, equal: true, pad: 0, grid: false, label: `${view.title}: ${f.name} from ${withUnit(full[0], f.unit)} to ${withUnit(full[1], f.unit)}` });
  chart.x = { label: axisLabel("x", f.xunit) };
  chart.panels = [{ label: axisLabel("y", f.xunit) }];
  // Values sit at grid points; each one colours the cell around it.
  chart.extent([f.x0 - f.dx / 2, f.x0 + (f.nx - 0.5) * f.dx], [[f.y0 - f.dy / 2, f.y0 + (f.ny - 0.5) * f.dy]]);

  const raster = t => {
    const c = h("canvas", { width: f.nx, height: f.ny }), g = c.getContext("2d"), im = g.createImageData(f.nx, f.ny), table = lut(map), [lo, hi] = spanFor(map, full);
    const nan = [1, 3, 5].map(i => parseInt(t.nan.slice(i, i + 2), 16));
    for (let j = 0; j < f.ny; j++) for (let i = 0; i < f.nx; i++) {
      const v = f.values[j * f.nx + i], o = ((f.ny - 1 - j) * f.nx + i) * 4;
      if (v == null || !isFinite(v)) { im.data[o] = nan[0]; im.data[o + 1] = nan[1]; im.data[o + 2] = nan[2]; }
      else { const k = Math.max(0, Math.min(255, Math.round((v - lo) / (hi - lo) * 255))) * 3; im.data[o] = table[k]; im.data[o + 1] = table[k + 1]; im.data[o + 2] = table[k + 2]; }
      im.data[o + 3] = 255;
    }
    g.putImageData(im, 0, 0);
    return c;
  };
  const picture = t => { if (!img || dark !== t) { img = raster(t); dark = t; } return img; };

  chart.rightMargin = () => 80;
  chart.paint = (g, p, t) => {
    const x0 = chart.px(f.x0 - f.dx / 2), x1 = chart.px(f.x0 + (f.nx - 0.5) * f.dx), y0 = chart.py(p, f.y0 - f.dy / 2), y1 = chart.py(p, f.y0 + (f.ny - 0.5) * f.dy);
    g.imageSmoothingEnabled = smooth;
    if (smooth) g.imageSmoothingQuality = "high";
    g.drawImage(picture(t), x0, y1, x1 - x0, y0 - y1);
    if (arrows) {
      const cell = Math.abs(x1 - x0) / f.nx, step = Math.max(1, Math.ceil(26 / Math.max(cell, Math.abs(y1 - y0) / f.ny)));
      let max = 0;
      for (let i = 0; i < f.u.length; i++) { const m = Math.hypot(f.u[i], f.v[i]); if (m > max) max = m; }
      const len = step * cell * 0.95 / (max || 1);
      for (const [color, w] of [["#ffffff", 2.6], ["#15181d", 1.2]]) {
        g.strokeStyle = color; g.lineWidth = w; g.globalAlpha = w > 2 ? 0.55 : 1; g.beginPath();
        for (let j = step >> 1; j < f.ny; j += step) for (let i = step >> 1; i < f.nx; i += step) {
          const k = j * f.nx + i, u = f.u[k], v = f.v[k], m = Math.hypot(u, v);
          if (!(m * len > 2)) continue;
          const x = chart.px(f.x0 + i * f.dx), y = chart.py(p, f.y0 + j * f.dy), dx = u * len, dy = -v * len, a = Math.atan2(dy, dx), s = Math.min(6, m * len * 0.4);
          const ex = x + dx / 2, ey = y + dy / 2;
          g.moveTo(x - dx / 2, y - dy / 2); g.lineTo(ex, ey);
          g.moveTo(ex - s * Math.cos(a - 0.5), ey - s * Math.sin(a - 0.5)); g.lineTo(ex, ey); g.lineTo(ex - s * Math.cos(a + 0.5), ey - s * Math.sin(a + 0.5));
        }
        g.stroke();
      }
      g.globalAlpha = 1;
    }
    const c = chart.cursor;
    if (c) { g.strokeStyle = "#fff"; g.lineWidth = 2; g.beginPath(); g.arc(c.x, c.y, 5, 0, 7); g.stroke(); g.strokeStyle = "#000"; g.lineWidth = 1; g.stroke(); }
  };
  chart.overlay = (g, t) => { const r = chart.panels[0].f.r; colorBar(g, t, r.x + r.w + 12, r.y, r.h, lut(map), spanFor(map, full), axisLabel(f.name, f.unit)); };
  chart.hover = (px, py) => {
    const p = chart.panels[0], x = chart.ix(px), y = chart.iy(p, py), i = Math.round((x - f.x0) / f.dx), j = Math.round((y - f.y0) / f.dy);
    if (i < 0 || j < 0 || i >= f.nx || j >= f.ny || px < p.f.r.x || px > p.f.r.x + p.f.r.w || py > p.f.r.y + p.f.r.h) return null;
    const k = j * f.nx + i, rows = [{ name: f.name, value: withUnit(num(f.values[k]), f.unit) }];
    if (f.u?.length) rows.push({ name: "vector", value: `${num(f.u[k], 3)}, ${num(f.v[k], 3)}` });
    return { x: chart.px(f.x0 + i * f.dx), y: chart.py(p, f.y0 + j * f.dy), title: `x ${withUnit(num(f.x0 + i * f.dx, 4), f.xunit)}, y ${withUnit(num(f.y0 + j * f.dy, 4), f.xunit)}`, rows };
  };
  const size = () => { const r = chart.panels[0].home, x = chart.x.home, a = (r.hi - r.lo) / (x.hi - x.lo); return a > 1 ? [900, Math.min(1100, 160 + 700 * a)] : [900, Math.max(320, 90 + 760 * a)]; };
  return {
    el: h("div.view-plot", chart.el), chart,
    toggles: [{ label: "smooth", on: () => smooth, set: v => { smooth = v; chart.draw(); } }, f.u?.length && { label: "arrows", on: () => arrows, set: v => { arrows = v; chart.draw(); } }].filter(Boolean),
    choices: [{ label: "Colours", value: () => map, options: MAPS, set: v => { map = v; img = null; chart.draw(); } }],
    exports: {
      png: () => chart.png(view.title, [], ...size()), svg: () => chart.svg(view.title, [], ...size()),
      csv: () => csv([[axisLabel("x", f.xunit), axisLabel("y", f.xunit), axisLabel(f.name, f.unit), ...(f.u?.length ? ["u", "v"] : [])],
        ...Array.from(f.values, (v, k) => [f.x0 + (k % f.nx) * f.dx, f.y0 + Math.floor(k / f.nx) * f.dy, v, ...(f.u?.length ? [f.u[k], f.v[k]] : [])])]),
    },
  };
}
