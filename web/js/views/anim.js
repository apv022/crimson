// 2D shapes over time, with a play bar.

import { axisLabel, h, iconButton, icon, num, withUnit, fill } from "../dom.js";
import { Chart } from "./chart.js";
import { range, seriesColor } from "./color.js";
import { csv } from "./plot.js";

export function animView(view, { signal, wheel } = {}) {
  const a = view.anim, T = a.time, n = T.length;
  const chart = new Chart({ signal, wheel, equal: true, pad: 0.06, label: view.title });
  chart.x = { label: axisLabel("x", a.unit) };
  chart.panels = [{ label: axisLabel("y", a.unit) }];
  const xs = [], ys = [];
  for (const s of a.shapes) {
    const pad = s.kind === "circle" ? s.r || 0 : s.kind === "rect" ? Math.hypot(s.w || 0, s.h || 0) / 2 : 0;
    for (const f of s.frames) for (let i = 0; i + 1 < (s.kind === "rect" || s.kind === "circle" || s.kind === "point" ? 2 : f.length); i += 2) { xs.push(f[i] - pad, f[i] + pad); ys.push(f[i + 1] - pad, f[i + 1] + pad); }
  }
  chart.extent(range(xs), [range(ys)]);
  let k = 0, playing = false, speed = 1, clock = 0, was = 0, names = a.shapes.length < 5;
  const frame = s => s.frames[Math.min(k, s.frames.length - 1)] || [];

  chart.paint = (g, p, t) => {
    const X = v => chart.px(v), Y = v => chart.py(p, v), scale = chart.fx.r.w / (chart.fx.a.hi - chart.fx.a.lo);
    a.shapes.forEach((s, i) => {
      const f = frame(s), c = seriesColor(t, i);
      if (!f.length || f[0] == null) return;
      g.strokeStyle = c; g.fillStyle = c; g.lineWidth = 2; g.lineJoin = "round";
      if (s.trail) {
        g.globalAlpha = 0.45; g.lineWidth = 1.25; g.beginPath();
        for (let j = 0; j <= k && j < s.frames.length; j++) { const q = s.frames[j]; j ? g.lineTo(X(q[0]), Y(q[1])) : g.moveTo(X(q[0]), Y(q[1])); }
        g.stroke(); g.globalAlpha = 1; g.lineWidth = 2;
      }
      g.beginPath();
      let tx = X(f[0]), ty = Y(f[1]);
      const solid = s.kind === "circle" || s.kind === "rect";
      if (s.kind === "circle") g.arc(tx, ty, Math.max(2, (s.r || 0) * scale), 0, 2 * Math.PI);
      else if (s.kind === "point") g.arc(tx, ty, 5, 0, 2 * Math.PI);
      else if (s.kind === "rect") {
        const an = f[2] || 0, co = Math.cos(an), si = Math.sin(an);
        [[-1, -1], [1, -1], [1, 1], [-1, 1]].forEach(([u, v], q) => { const lx = u * s.w / 2, ly = v * s.h / 2, x = X(f[0] + lx * co - ly * si), y = Y(f[1] + lx * si + ly * co); q ? g.lineTo(x, y) : g.moveTo(x, y); });
        g.closePath();
      } else { for (let q = 0; q + 1 < f.length; q += 2) q ? g.lineTo(X(f[q]), Y(f[q + 1])) : g.moveTo(X(f[q]), Y(f[q + 1])); const q = f.length - 2; tx = (X(f[0]) + X(f[q])) / 2; ty = (Y(f[1]) + Y(f[q + 1])) / 2; }
      if (solid) { g.globalAlpha = 0.22; g.fill(); g.globalAlpha = 1; g.stroke(); } else if (s.kind === "point") g.fill(); else g.stroke();
      if (names && s.name) { g.fillStyle = t.text; g.font = "11px system-ui, sans-serif"; g.textAlign = solid ? "center" : "left"; g.textBaseline = "middle"; g.fillText(s.name, tx + (solid ? 0 : 9), ty - (s.kind === "segment" ? 9 : 0)); }
    });
  };

  const slider = h("input", { type: "range", min: 0, max: Math.max(0, n - 1), value: 0, "aria-label": "Time", oninput: () => { k = +slider.value; clock = T[k]; show(); } });
  const now = h("output.num");
  const play = iconButton("play", "Play", () => { playing = !playing; if (playing && k >= n - 1) k = 0; clock = T[k]; was = 0; label(); if (playing) requestAnimationFrame(tick); });
  const label = () => { fill(play, icon(playing ? "pause" : "play")); play.setAttribute("aria-label", playing ? "Pause" : "Play"); };
  const show = () => { slider.value = k; now.textContent = withUnit(num(T[k] ?? 0, 4), "s"); slider.setAttribute("aria-valuetext", now.textContent); chart.draw(); };
  const tick = ts => {
    if (!playing || signal?.aborted || !chart.el.isConnected) { playing = false; label(); return; }
    if (was) clock += Math.min(0.1, (ts - was) / 1000) * speed;
    was = ts;
    while (k < n - 1 && T[k + 1] <= clock) k++;
    if (k >= n - 1) { k = 0; clock = T[0]; }
    show();
    requestAnimationFrame(tick);
  };
  const rate = h("select.ui-select", { "aria-label": "Speed", onchange: () => { speed = +rate.value; } }, [0.1, 0.25, 0.5, 1, 2, 5, 10].map(v => h("option", { value: v, selected: v === 1 }, v + "×")));
  show();
  return {
    el: h("div.view-plot", chart.el, h("div.playbar", play, slider, now, rate)), chart,
    toggles: [{ label: "names", on: () => names, set: v => { names = v; chart.draw(); } }],
    exports: { png: () => chart.png(`${view.title}, t = ${withUnit(num(T[k], 4), "s")}`, []), svg: () => chart.svg(`${view.title}, t = ${withUnit(num(T[k], 4), "s")}`, []),
      csv: () => csv([["time [s]", ...a.shapes.flatMap(s => (s.frames[0] || []).map((_, i) => `${s.name} ${s.kind === "rect" && i === 2 ? "angle [rad]" : (i % 2 ? "y" : "x") + (s.frames[0].length > 3 ? Math.floor(i / 2) + 1 : "")}`))], ...T.map((t, i) => [t, ...a.shapes.flatMap(s => s.frames[Math.min(i, s.frames.length - 1)] || [])])]) },
  };
}
