// Live plots of a run: what has been sampled so far is fetched, then the
// event stream adds to it. After a reload or a lost connection the page asks
// for what it missed, so nothing is drawn twice and no gap stays.

import { action } from "./api.js";
import { fill, h } from "./dom.js";
import { on } from "./store.js";
import { plotView } from "./views/plot.js";

const KEEP = 6000;
// What the simulator's groups of live values are (docs/LAB.md). Its samples carry no units.
const SAID = { joint: "joint position [rad, sliding: m]", current: "motor current [A]", temperature: "winding temperature [°C]", speed: "rotor speed [rad/s]", torque: "torque [N·m, sliding: N]" };
const said = (name, keys) => SAID[name] || (keys.every(k => "xyz".includes(k)) ? `${name.replace(/_/g, " ")} position [m]` : name.replace(/_/g, " "));

/** opts: {signal, onfirst: the first sample arrived} */
export function livePane(project, run, { signal, onfirst } = {}) {
  const grid = h("div.live-plots"), note = h("p.note.pad", "A preview while the run is active. The recorded plots replace it at the end."), el = h("div.live-pane", note, grid);
  const groups = new Map(); // "joint" -> {series: Map, plot, end}
  let next = 0, ready = false, busy = false, again = false, queue = [], raf = 0;

  const take = samples => {
    for (const s of samples) for (const [name, y] of Object.entries(s.v || {})) {
      const dot = name.indexOf("."), g = dot > 0 ? name.slice(0, dot) : name, key = dot > 0 ? name.slice(dot + 1) : name;
      const q = groups.get(g) || groups.set(g, { series: new Map(), stale: true }).get(g);
      let c = q.series.get(key);
      if (!c) { q.series.set(key, c = { name: key, x: [], y: [] }); q.stale = true; }
      c.x.push(s.t); c.y.push(y);
      if (c.x.length > KEEP) for (const a of [c.x, c.y]) { let j = 0; for (let i = 0; i < a.length; i += 2) a[j++] = a[i]; a.length = j; } // every other one is enough to follow
    }
    if (samples.length && groups.size) { onfirst?.(); onfirst = null; cancelAnimationFrame(raf); raf = requestAnimationFrame(draw); }
  };
  const draw = () => {
    if (!el.isConnected) return;
    for (const [name, g] of groups) {
      if (g.stale) { // a new curve: build this plot again
        g.end?.abort(); g.end = new AbortController(); signal?.addEventListener("abort", () => g.end.abort(), { once: true });
        g.view = plotView({ title: name, plot: { x: { label: "time", unit: "s" }, y: { label: said(name, [...g.series.keys()]) }, series: [...g.series.values()] } }, { signal: g.end.signal, wheel: false });
        g.box ||= grid.appendChild(h("section.scene-plot", { "aria-label": `Live: ${name}` }));
        fill(g.box, g.view.el);
        g.stale = false;
      } else g.view.refresh();
    }
  };
  /** Everything from sample `next` on. */
  const fetchOn = async () => {
    if (busy) { again = true; return; }
    busy = true;
    try {
      do {
        again = false;
        for (;;) { const r = await action("telemetry", { project, run, after: next, limit: 5000 }, { signal }); take(r.samples); next = Math.max(next, r.next); if (r.samples.length < 5000) break; }
      } while (again);
      ready = true;
    } catch { /* the next event or reconnect asks again */ }
    busy = false;
    for (const e of queue.splice(0)) hear(e);
  };
  const hear = ({ first, samples }) => {
    if (busy) return queue.push({ first, samples });
    if (first + samples.length <= next) return;
    if (!ready || first > next) return fetchOn(); // some were missed
    take(samples.slice(next - first)); next = first + samples.length;
  };
  on("telemetry", e => { if (e.run === run && e.project === project) hear(e); }, signal);
  on("reset", fetchOn, signal);
  fetchOn();
  return { el, any: () => groups.size > 0, shown: () => { cancelAnimationFrame(raf); raf = requestAnimationFrame(draw); } };
}
