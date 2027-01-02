// The plots under a 3-D scene. They share its time: a line shows where the
// playback stands, a click moves it there, and each curve tells its value.

import { action, runURL } from "../api.js";
import { button, bytes, fill, h, iconButton, unit } from "../dom.js";
import { dialog } from "../dialogs.js";
import { toast } from "../notify.js";
import { plotView } from "./plot.js";
import { signals } from "./scene-data.js";

const MOST = 6, BIG = 48 << 20, tables = new Map(); // run -> promise of its telemetry

/** Every column a run recorded: {t, channels: [{name, unit, y}]}; null when it has no telemetry file. */
export function telemetry(project, rec, signal) {
  const key = `${project}/${rec.id}`, file = rec.artifacts?.find(a => a.path === "telemetry.csv");
  if (!file) return Promise.resolve(null);
  if (file.bytes > BIG) return Promise.reject(new Error(`This run's telemetry is ${bytes(file.bytes)}, too much for the page. Download it under Files.`));
  if (!tables.has(key)) {
    if (tables.size > 5) tables.delete(tables.keys().next().value);
    tables.set(key, fetch(runURL(project, rec.id, file.path), { signal }).then(r => r.ok ? r.text() : Promise.reject(new Error("The telemetry could not be read."))).then(columns).catch(e => { tables.delete(key); throw e; }));
  }
  return tables.get(key);
}
/** One line of CSV: names may be quoted and hold commas. */
function cells(line) {
  const out = [];
  let s = "", q = false;
  for (let i = 0; i < line.length; i++) { const c = line[i]; if (c === '"') { if (q && line[i + 1] === '"') { s += c; i++; } else q = !q; } else if (c === "," && !q) { out.push(s); s = ""; } else s += c; }
  return [...out, s.replace(/\r$/, "")];
}
function columns(text) {
  const lines = text.split("\n"), names = cells(lines[0]), y = names.map(() => []);
  for (let i = 1; i < lines.length; i++) {
    if (!lines[i].trim()) continue;
    const v = lines[i].split(",");
    for (let c = 0; c < names.length; c++) { const x = v[c]?.trim() ? +v[c] : NaN; y[c].push(isFinite(x) ? x : null); }
  }
  const all = names.map((n, i) => { const p = /^(.*) \[(.*)\]$/.exec(n); return { name: p ? p[1] : n, unit: p ? p[2] : "", y: y[i] }; });
  return all[0]?.unit === "s" && y[0].length ? { t: y[0], channels: all.slice(1) } : null;
}

/** V: the scene view's shared state (scene.js). */
export function plotStrip(V) {
  const { m, rec, project, ctx, signal, ghosts } = V, plots = new Set(), own = signals(m), recorded = (rec?.views || []).filter(v => v.type === "plot"), csv = !!rec?.artifacts?.some(a => a.path === "telemetry.csv");
  const el = h("div.scene-plots"), tag = g => ` · ${g.rec.id.slice(-6)}`;
  const choices = () => [...own.map(s => ["s" + s.key, s.title]), ...recorded.map(v => ["v" + v.index, v.title])];

  const curves = async (me, sig) => {
    if (me.channels) {
      const main = await telemetry(project, rec, signal), pick = t => me.channels.names.map(n => t?.channels.find(c => c.name === n && c.unit === me.channels.unit));
      const series = pick(main).map((c, i) => c && { name: c.name, x: main.t, y: c.y, hue: i }).filter(Boolean);
      for (const [n, g] of ghosts.entries()) { const t = await telemetry(project, g.rec, signal).catch(() => null); pick(t).forEach((c, i) => c && series.push({ name: c.name + tag(g), x: t.t, y: c.y, hue: me.channels.names.length === 1 ? n + 1 : i, style: "dashed" })); }
      return { title: me.title(), plot: { x: { label: "time", unit: "s" }, y: { label: me.channels.names.length === 1 ? me.channels.names[0] : "", unit: me.channels.unit }, series } };
    }
    if (me.key[0] === "s") {
      const s = own.find(x => x.key === me.key.slice(1)), make = (o, who, tag, i0) => o.series().map(([name, y], i) => ({ name: name + tag, x: who.time, y, hue: i + i0, style: tag ? "dashed" : "line" }));
      const series = make(s, m, "", 0);
      ghosts.forEach((g, n) => { const o = signals(g.m).find(x => x.key === s.key); if (o) series.push(...make(o, g.m, tag(g), s.n === 1 ? n + 1 : 0)); });
      return { title: s.title, plot: { x: { label: "time", unit: "s" }, y: { label: s.label, unit: s.unit }, series } };
    }
    const p = structuredClone(await action("view", { project, run: ctx.run, index: +me.key.slice(1), max_points: 4000 }, { signal: sig })), n = p.plot.series.length;
    for (const [i, g] of ghosts.entries()) {
      const ref = g.rec.views?.find(x => x.type === "plot" && x.title === p.title);
      if (!ref) continue;
      const o = await action("view", { project, run: g.rec.id, index: ref.index, max_points: 4000 }, { signal: sig });
      p.plot.series.push(...o.plot.series.map((s, j) => ({ ...s, name: s.name + tag(g), style: "dashed", hue: n === 1 ? i + 1 : j })));
    }
    return p;
  };

  const add = (key, channels) => {
    let end = null, v = null;
    const body = h("div.scene-plot-body"), line = h("i.time-line");
    const me = { key, channels, title: () => me.channels ? `${me.channels.names.join(", ")}` : choices().find(c => c[0] === me.key)?.[1] || "", cursor(read = true) {
      if (!v) return;
      const c = v.chart, t = V.playing ? V.t : V.shown(), on = me.timed && !V.posing;
      if (read) v.at(on ? V.shown() : null);
      line.hidden = !(on && c.fx && t >= c.x.lo - 1e-9 && t <= c.x.hi + 1e-9);
      if (!line.hidden) line.style.transform = `translateX(${c.px(t)}px)`;
    }, async draw() {
      end?.abort(); end = new AbortController();
      const sig = end.signal;
      let p;
      try { p = await curves(me, sig); } catch (e) { if (!sig.aborted && e.name !== "AbortError") fill(body, h("p.muted.pad", e.message)); return; }
      if (sig.aborted || signal?.aborted) return;
      me.timed = p.plot.x.unit === "s";
      v = plotView(p, { signal: sig, wheel: false, values: me.timed });
      v.chart.onView = () => me.cursor();
      // A click moves the time there; a drag zooms, as in every plot.
      let down = null;
      const c = v.chart.canvas;
      c.addEventListener("pointerdown", e => { down = [e.clientX, e.clientY]; });
      c.addEventListener("pointerup", e => { if (down && me.timed && !V.posing && Math.hypot(e.clientX - down[0], e.clientY - down[1]) < 4) { V.stop(); V.seek(v.chart.ix(e.clientX - c.getBoundingClientRect().left), true); } down = null; });
      c.addEventListener("pointercancel", () => { down = null; });
      v.chart.el.append(line);
      fill(body, v.el);
      me.cursor();
    } };
    const name = () => me.channels ? h("span.scene-plot-name.ui-truncate", { title: me.title() }, me.title()) : h("select.ui-select.mini", { "aria-label": "What to plot", onchange: e => { me.key = e.target.value; me.draw(); } }, choices().map(([k, n]) => h("option", { value: k, selected: k === me.key }, n)));
    me.el = h("section.scene-plot", { "aria-label": "Plot" }, h("header", name(), h("span.grow"), iconButton("close", "Remove this plot", () => { end?.abort(); plots.delete(me); me.el.remove(); tidy(); })), body);
    plots.add(me);
    el.insertBefore(me.el, tools);
    me.draw(); tidy();
  };

  // ---------- choosing channels ----------
  const choose = async () => {
    let t;
    try { t = await telemetry(project, rec, signal); } catch (e) { return toast(e.message, { tone: "danger" }); }
    if (!t) return toast("This run has no telemetry to choose from.");
    const picked = new Set(), groups = new Map();
    for (const c of t.channels) if (c.y.some(x => x != null)) (groups.get(c.unit) || groups.set(c.unit, []).get(c.unit)).push(c);
    const rows = [], list = h("div.channel-list", [...groups].map(([u, cs]) => h("fieldset", h("legend", unit(u) || "no unit"), cs.map(c => { const row = h("label.check", h("input", { type: "checkbox", onchange: e => { e.target.checked ? picked.add(c) : picked.delete(c); } }), h("span", c.name)); rows.push([row, c]); return row; }))));
    const find = h("input.ui-input", { type: "search", placeholder: "Find a channel", "aria-label": "Find a channel", oninput: () => { const q = find.value.toLowerCase(); rows.forEach(([r, c]) => { r.hidden = !c.name.toLowerCase().includes(q); }); list.querySelectorAll("fieldset").forEach(f => { f.hidden = ![...f.querySelectorAll("label")].some(l => !l.hidden); }); } });
    dialog({ title: "Choose channels", ok: "Plot", wide: true, body: [h("p.muted.small", `Everything this run recorded, ${t.t.length} times. Channels with the same unit share a plot.`), find, list], onsubmit: async () => {
      if (!picked.size) throw new Error("Tick at least one channel.");
      const by = new Map();
      for (const c of picked) (by.get(c.unit) || by.set(c.unit, []).get(c.unit)).push(c);
      if (plots.size + by.size > MOST) throw new Error(`At most ${MOST} plots fit. Remove one, or pick channels of fewer units.`);
      for (const [u, cs] of by) add(null, { unit: u, names: cs.map(c => c.name) });
    } });
    find.focus();
  };
  const more = button("Add a plot", () => { const free = choices().find(c => ![...plots].some(p => p.key === c[0])); add((free || choices()[0])[0]); }, { icon: "plus", quiet: true }), pick = csv && button("Choose channels", choose, { icon: "plot", quiet: true });
  const tools = h("div.scene-plot-tools", more, pick);
  const tidy = () => { el.hidden = !choices().length; more.hidden = plots.size >= MOST; if (pick) pick.hidden = plots.size >= MOST; el.dataset.n = plots.size; V.dirty(); };
  el.append(tools);
  signal?.addEventListener("abort", () => { for (const p of plots) p.draw = () => {}; });
  tidy();
  return { el, any: own.length > 0, start: () => add(choices()[0][0]), cursor: read => plots.forEach(p => p.cursor(read)), redraw: () => plots.forEach(p => p.draw()) };
}
