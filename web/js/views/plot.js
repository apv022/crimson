// x/y curves. A right-hand axis is drawn as its own panel below, sharing x:
// two scales over one another invite false readings.

import { axisLabel, h, num, withUnit } from "../dom.js";
import { Chart } from "./chart.js";
import { seriesColor, seriesDash } from "./color.js";

/** A series may name its place in the palette (hue), so that one quantity of two runs keeps its colour. */
export function plotView(view, { signal, wheel, values } = {}) { // values: room for the numbers that at(x) shows
  const p = view.plot, all = p.series.map((s, i) => ({ ...s, i: s.hue ?? i, on: true, y2: s.axis === "y2" }));
  const both = all.some(s => s.y2) && all.some(s => !s.y2);
  const chart = new Chart({ signal, wheel, equal: p.equal, label: `${view.title}: ${all.map(s => s.name).join(", ")}` });
  chart.x = { log: !!p.x.log, label: axisLabel(p.x.label, p.x.unit) };
  const y2 = p.y2 || {};
  chart.panels = both ? [{ log: !!p.y.log, label: axisLabel(p.y.label, p.y.unit) }, { log: !!y2.log, label: axisLabel(y2.label, y2.unit) }]
    : [{ log: !!(all[0]?.y2 ? y2 : p.y).log, label: all[0]?.y2 ? axisLabel(y2.label, y2.unit) : axisLabel(p.y.label, p.y.unit) }];
  const panelOf = s => both && s.y2 ? 1 : 0;
  const ok = (v, log) => v != null && isFinite(v) && (!log || v > 0);

  for (const s of all) { s.sorted = true; for (let i = 1; i < s.x.length; i++) if (s.x[i] < s.x[i - 1]) { s.sorted = false; break; } }
  const refit = () => {
    const fix = ([lo, hi], log) => log && !(lo > 0) ? [1e-3, 1] : [lo, hi];
    const loose = all.some(s => s.style === "points");
    chart.opts.xpad = loose ? 0.04 : 0;
    chart.extent(fix(rangeOf(all.filter(s => s.on).map(s => s.x), chart.x.log), chart.x.log),
      chart.panels.map((q, i) => fix(rangeOf(all.filter(s => s.on && panelOf(s) === i).map(s => s.y), q.log), q.log)));
  };
  const rangeOf = (lists, log) => {
    let lo = Infinity, hi = -Infinity;
    for (const l of lists) for (const v of l) if (ok(v, log)) { if (v < lo) lo = v; if (v > hi) hi = v; }
    return lo <= hi ? [lo, hi] : [log ? 0.1 : 0, 1];
  };
  refit();

  chart.paint = (g, panel, t) => {
    const k = chart.panels.indexOf(panel), xl = chart.x.log, yl = panel.log;
    for (const s of all) {
      if (!s.on || panelOf(s) !== k) continue;
      const n = Math.min(s.x.length, s.y.length), color = seriesColor(t, s.i);
      g.strokeStyle = color; g.fillStyle = color; g.lineJoin = "round";
      const pts = s.style === "points";
      if (!pts || n > 1) {
        g.lineWidth = pts ? 1 : 1.75;
        g.globalAlpha = pts ? 0.45 : 1;
        g.setLineDash(s.style === "dashed" ? [6, 4] : seriesDash(s.i));
        g.beginPath();
        let pen = false;
        if (!pts || s.sorted) for (let i = 0; i < n; i++) {
          if (!ok(s.x[i], xl) || !ok(s.y[i], yl)) { pen = false; continue; }
          const x = chart.px(s.x[i]), y = Math.max(-1e5, Math.min(1e5, chart.py(panel, s.y[i])));
          pen ? g.lineTo(x, y) : g.moveTo(x, y);
          pen = true;
        }
        g.stroke();
        g.setLineDash([]);
        g.globalAlpha = 1;
      }
      if (pts || n === 1) for (let i = 0; i < n; i++) {
        if (!ok(s.x[i], xl) || !ok(s.y[i], yl)) continue;
        g.beginPath(); g.arc(chart.px(s.x[i]), chart.py(panel, s.y[i]), n > 400 ? 2 : 4, 0, 2 * Math.PI); g.fill();
      }
    }
    const c = chart.cursor;
    if (c) {
      g.strokeStyle = t.muted; g.lineWidth = 1;
      if (!c.free) { g.beginPath(); g.moveTo(c.x, panel.f.r.y); g.lineTo(c.x, panel.f.r.y + panel.f.r.h); g.stroke(); }
      for (const m of c.marks) if (m.panel === panel) { g.beginPath(); g.arc(m.x, m.y, 4, 0, 2 * Math.PI); g.fillStyle = seriesColor(t, m.i); g.fill(); g.strokeStyle = t.bg; g.lineWidth = 2; g.stroke(); }
    }
  };

  chart.hover = (px, py) => {
    const r = chart.fx.r;
    if (px < r.x - 8 || px > r.x + r.w + 8 || !chart.panelAt(py)) return null;
    const shown = all.filter(s => s.on && s.x.length), free = p.equal || shown.some(s => !s.sorted);
    const xl = chart.x.log, marks = [];
    const near = (s, i) => { const q = chart.panels[panelOf(s)]; return ok(s.x[i], xl) && ok(s.y[i], q.log) ? { s, i: s.i, k: i, panel: q, x: chart.px(s.x[i]), y: chart.py(q, s.y[i]) } : null; };
    if (free) {
      let best = null, bd = 30 * 30;
      for (const s of shown) for (let i = 0; i < s.x.length; i++) { const m = near(s, i); if (!m) continue; const d = (m.x - px) ** 2 + (m.y - py) ** 2; if (d < bd) { bd = d; best = m; } }
      if (!best) return null;
      marks.push(best);
    } else {
      const X = chart.ix(px);
      let snap = null;
      for (const s of shown) {
        let lo = 0, hi = s.x.length - 1;
        while (hi - lo > 1) { const mid = (lo + hi) >> 1; s.x[mid] < X ? lo = mid : hi = mid; }
        const m = Math.abs(chart.px(s.x[lo]) - px) <= Math.abs(chart.px(s.x[hi]) - px) ? near(s, lo) : near(s, hi);
        if (m && (!snap || Math.abs(m.x - px) < Math.abs(snap.x - px))) snap = m;
        if (m) marks.push(m);
      }
      if (!snap) return null;
      px = snap.x;
      // Only series that have a point here; a sparse one would show a value from elsewhere.
      for (let i = marks.length; i--;) if (Math.abs(marks[i].x - px) > 12) marks.splice(i, 1);
    }
    const t = marks.slice(0, 14), first = t[0];
    return { x: free ? first.x : px, y: py, free, marks,
      title: `${p.x.label || "x"} = ${withUnit(num(first.s.x[first.k], 6), p.x.unit)}`,
      rows: t.map(m => ({ name: m.s.name, color: seriesColor(chart.theme(), m.i), value: withUnit(num(m.s.y[m.k], 6), unitOf(m.s)) })) };
  };
  const unitOf = s => s.unit || (s.y2 ? y2.unit : p.y.unit) || "";

  const legend = values || all.length > 1 || (all[0]?.name && all[0].name !== p.y.label) ? h("div.legend", { role: "group", "aria-label": "Curves" }, all.map(s => {
    const key = h("i", { data: { style: s.style || (seriesDash(s.i).length ? "dashed" : "line") } });
    const paint = () => { key.style.setProperty("--c", seriesColor(chart.theme(), s.i)); };
    (chart.keys ||= []).push(paint);
    const b = h("button", { type: "button", "aria-pressed": "true", title: "Click to hide or show; double-click for this one only", onclick: () => { s.on = !s.on; if (!all.some(x => x.on)) all.forEach(x => x.on = true); sync(); },
      ondblclick: () => { all.forEach(x => x.on = x === s); sync(); } }, key, h("span", s.name), values && (s.now = h("b.num")));
    s.button = b;
    return b;
  })) : null;
  const sync = () => { all.forEach(s => s.button?.setAttribute("aria-pressed", String(s.on))); if (!chart.zoomed) refit(); chart.draw(); };
  const restyle = () => (chart.keys || []).forEach(f => f());
  chart.restyle = t => { if (!t) restyle(); };
  restyle();

  const keys = () => all.filter(s => s.on).map(s => ({ name: s.name, color: t => seriesColor(t, s.i), dash: s.style === "dashed" ? [6, 4] : seriesDash(s.i) }));
  const logs = [["x", chart.x], ...chart.panels.map((q, i) => [both ? (i ? "lower y" : "upper y") : "y", q])];
  return {
    el: h("div.view-plot", chart.el, legend), chart,
    /** Show every curve's last recorded value at or before x, next to its name. */
    at: x => { for (const s of all) {
      let lo = -1, hi = Math.min(s.x.length, s.y.length);
      if (s.sorted) while (hi - lo > 1) { const c = (lo + hi) >> 1; s.x[c] <= x + 1e-9 * Math.abs(x) + 1e-12 ? lo = c : hi = c; }
      const text = x == null || lo < 0 ? "" : withUnit(num(s.y[lo], 5), unitOf(s));
      if (s.now && s.now.textContent !== text) s.now.textContent = text;
    } },
    /** After values were appended to the series' own x and y lists. */
    refresh: () => { if (!chart.zoomed) refit(); chart.draw(); },
    toggles: p.equal ? [] : logs.filter(([, a]) => a.log || a.lo > 0).map(([name, a]) => ({ label: `log ${name}`, on: () => a.log, set: v => { a.log = v; refit(); chart.draw(); } })),
    exports: {
      png: () => chart.png(view.title, keys()), svg: () => chart.svg(view.title, keys()),
      csv: () => {
        // Curves with the same x share it; others get their own column pair.
        const groups = [];
        for (const s of all.filter(x => x.on)) { const g = groups.find(q => q.x.length === s.x.length && q.x.every((v, i) => v === s.x[i])); g ? g.s.push(s) : groups.push({ x: s.x, s: [s] }); }
        const head = groups.flatMap(g => [axisLabel(p.x.label || "x", p.x.unit), ...g.s.map(s => axisLabel(s.name, unitOf(s)))]);
        const rows = [head];
        for (let i = 0; i < Math.max(0, ...groups.map(g => g.x.length)); i++) rows.push(groups.flatMap(g => [g.x[i] ?? "", ...g.s.map(s => s.y[i] ?? "")]));
        return csv(rows);
      },
    },
  };
}

/** CSV text; a leading formula sign in text is defused for spreadsheets. */
export const csv = rows => rows.map(r => r.map(v => {
  if (typeof v === "number") return String(v);
  let s = v == null ? "" : String(v);
  if (/^[=+\-@\t\r]/.test(s) && isNaN(+s)) s = "'" + s;
  return /[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}).join(",")).join("\n") + "\n";
