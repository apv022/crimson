// The 3-D workspace: plays a recorded scene back, shows what acted on it,
// plots its signals in step, compares runs, and moves joints by hand.
// Everything shown comes from the run; nothing is simulated in the page.

import { action } from "../api.js";
import { button, fill, h, icon, iconButton, num, unit, withUnit } from "../dom.js";
import { loadScene, saveStart, simulate } from "../experiment.js";
import { toast } from "../notify.js";
import { emit, on, sortedRuns, state } from "../store.js";
import { THEMES, lut, seriesColor, theme } from "./color.js";
import { csv, plotView } from "./plot.js";
import { Camera, Lines, Renderer, arrow, place } from "./scene-gl.js";
import { Motion, add, conj, cross, dot, fromRPY, qaxis, qmul, qrot, radius, signals, toRPY, touching, unitVec } from "./scene-data.js";

const rgb = s => [1, 3, 5].map(i => parseInt(s.slice(i, i + 2), 16) / 255), mix = (a, b, k) => a.map((x, i) => x * (1 - k) + b[i] * k);
const DEG = 180 / Math.PI, nice = v => { const e = 10 ** Math.floor(Math.log10(v)), k = v / e; return (k >= 5 ? 5 : k >= 2 ? 2 : 1) * e; };
const tidy = (v, d) => +v.toFixed(d), runName = r => `${r.point ? `${r.point.param} = ${r.point.value}` : r.title} · ${r.id.slice(-6)}`;
const LOOK = { light: { ground: "#eef0f4", line: "#d3d7de", body: "#8d98aa" }, dark: { ground: "#1a1e25", line: "#2f3540", body: "#8b97ab" } };

/** ctx: {project, run, rec, signal, wheel, ghosts: run ids to overlay} */
export function sceneView(view, ctx = {}) {
  const { signal, project, rec } = ctx, m = new Motion(view.scene), S = view.scene;
  const ghosts = []; // {m, rec, hue}
  const experiment = rec?.params?.experiment || rec?.resolved?.experiment || "";
  const movable = m.joints.filter(j => (j.type === "hinge" || j.type === "slide") && j.bi >= 0);
  const loose = m.bodies.filter(b => b.joints.some(j => j.type === "free"));
  const canPose = movable.length + loose.length > 0;
  let T = m.time, t = T[0], k = 0, playing = false, speed = 1, selected = -1, follow = -1, followAt = null, shapes = "visual", posing = false, saved = false;
  let pose = { joints: {}, bodies: {} };
  const show = { forces: !!S.contacts, joints: m.still, rays: true, trails: false, markers: true, paths: true, cameras: true, names: false };

  // ---------- extent ----------
  const extent = (bodies, ks) => {
    const lo = [Infinity, Infinity, Infinity], hi = [-Infinity, -Infinity, -Infinity], take = (p, r) => { for (let i = 0; i < 3; i++) { lo[i] = Math.min(lo[i], p[i] - r); hi[i] = Math.max(hi[i], p[i] + r); } };
    for (const b of bodies) { const g = (b.geoms || []).filter(x => x.type !== "plane").map(x => [x.pos?.length ? x.pos : [0, 0, 0], radius(x)]); for (const i of ks) { const w = m.pose(b, i); if (g.length) for (const [p, r] of g) take(add(w.p, qrot(w.q, p)), r); else if (b.pi >= 0) take(w.p, 0); } }
    return lo[0] <= hi[0] ? { c: lo.map((x, i) => (x + hi[i]) / 2), r: Math.max(1e-3, Math.hypot(...lo.map((x, i) => hi[i] - x)) / 2) } : { c: [0, 0, 0], r: 1 };
  };
  const every = Math.max(1, Math.floor(T.length / 100)), all = extent(m.bodies, T.map((_, i) => i).filter(i => i % every === 0));
  const near = new Set(), climb = i => { for (; i >= 0 && !near.has(i); i = m.bodies[i].pi) near.add(i); };
  m.joints.forEach(j => climb(j.bi));
  const rig = Math.min(all.r, near.size ? extent(m.bodies.filter(b => near.has(b.i) && !b.geoms?.some(g => g.type === "plane")), [0]).r : all.r * 0.4);
  const planes = m.bodies.flatMap(b => (b.geoms || []).filter(g => g.type === "plane").map(g => ({ b, g })));
  const cam = new Camera(), home = () => { const w = viewport.clientWidth || 800, H = viewport.clientHeight || 500; Object.assign(cam, { az: -0.9, el: 0.42, target: [...all.c], dist: all.r / Math.sin(cam.fov / 2 * Math.min(1, w / H)) * 0.9 }); follow = -1; followPick.value = "-1"; dirty(); };

  // ---------- shapes ----------
  const visualOf = b => { const g = (b.geoms || []).filter(x => x.type !== "plane"), v = g.filter(x => x.role !== "collision"); return v.length ? v : g; };
  const collisionOf = b => (b.geoms || []).filter(x => x.type !== "plane" && (x.role === "collision" || x.role === "both" || !x.role));
  const colour = (b, g, th) => g.rgba?.length ? g.rgba.map(x => x ?? 1) : [...mix(rgb(LOOK[th].body), rgb(THEMES[th].series[b.i % 8]), 0.38), 1];

  // ---------- forces: one scale for the whole run, so arrows can be compared ----------
  const sizes = S.contacts?.points ? Array.from({ length: S.contacts.points.length / 6 }, (_, i) => Math.hypot(S.contacts.points[i * 6 + 3], S.contacts.points[i * 6 + 4], S.contacts.points[i * 6 + 5])).filter(x => x > 0).sort((a, b) => a - b) : [];
  const perMetre = sizes.length ? nice(sizes[Math.floor(sizes.length * 0.9)] / (rig * 0.4)) : 1, longest = rig * 1.5;

  // ---------- the picture ----------
  const surface = h("canvas.mesh-gl"), over = h("canvas", { tabindex: 0, role: "img", "aria-label": `${view.title}: 3-D scene of ${m.bodies.length} bodies. Arrow keys turn, Shift and arrows move, plus and minus zoom${m.still ? "" : ", Space plays, comma and full stop step"}. Choose a body with the Inspect list.` });
  const key = h("div.scene-key"), cams = h("div.scene-cams"), viewport = h("div.chart.mesh.scene-port", surface, over, key, cams);
  const gl = new Renderer(surface);
  let raf = 0, size = { w: 0, h: 0 };
  const dirty = () => { cancelAnimationFrame(raf); raf = requestAnimationFrame(now); };
  const world = (q = m, at = null) => { const { k, f } = at ?? q.at(t); return q === m && posing ? m.moved(0, pose.joints, pose.bodies) : q.poses(k, playing ? f : 0); };
  const grow = (lines, mo, W, i, c, upto, ends) => { // the path of a body so far
    const b = mo.bodies[i], n = Math.min(upto, b.pos.length / 3 - 1), step = Math.max(1, Math.floor(n / 500)), pts = [];
    for (let j = 0; j < n; j += step) pts.push(b.pos.slice(j * 3, j * 3 + 3));
    if (ends) pts.push(W[i].p);
    lines.strip(pts, c, 2);
  };
  const trailed = mo => { if (selected >= 0) { const i = mo.index.get(m.bodies[selected].name); return i >= 0 ? [i] : []; } const parents = new Set(mo.bodies.map(b => b.pi)); return mo.bodies.filter(b => b.pos.length > 3 && (b.joints.some(j => j.type === "free") || b.joints.length && !parents.has(b.i))).slice(0, 6).map(b => b.i); };
  const scene = (th, W) => {
    const solids = [], lines = new Lines(), c = THEMES[th], look = LOOK[th], labels = [], hue = i => rgb(c.series[i]);
    const f = { bg: rgb(c.bg), solids, lines, ghosts: [], ground: null, shade: null };
    for (const { b, g } of planes) {
      const w = W[b.i], q = qmul(w.q, g.quat?.length ? g.quat : [1, 0, 0, 0]), o = add(w.p, qrot(w.q, g.pos?.length ? g.pos : [0, 0, 0])), X = qrot(q, [1, 0, 0]), Y = qrot(q, [0, 1, 0]), Z = qrot(q, [0, 0, 1]);
      const mid = add(all.c, o, -1), span = all.r * 3, step = nice(all.r / 4), E = [0, 1].map(i => g.size?.[i] > 0 ? [-g.size[i], g.size[i]] : (x => [Math.floor((x - span) / step) * step, Math.ceil((x + span) / step) * step])(dot(mid, [X, Y][i])));
      const at = (x, y) => add(add(o, X, x), Y, y);
      if (dot(cam.b.eye, Z) > dot(o, Z) && !f.ground) f.ground = { shape: "box", S: [(E[0][1] - E[0][0]) / 2, (E[1][1] - E[1][0]) / 2, 1e-5], p: at((E[0][0] + E[0][1]) / 2, (E[1][0] + E[1][1]) / 2), q, C: [...rgb(look.ground), 1], id: -1 };
      if (Z[2] > 0.9999 && cam.b.eye[2] > o[2]) f.shade = o[2];
      for (const [i, j] of [[0, 1], [1, 0]]) for (let n = Math.ceil(E[i][0] / step); n <= E[i][1] / step + 1e-9; n++) { const a = [0, 0], e = [0, 0]; a[i] = e[i] = n * step; a[j] = E[j][0]; e[j] = E[j][1]; lines.add(at(...a), at(...e), [...rgb(look.line), 1], n ? 1 : 2); }
    }
    for (const b of m.bodies) {
      const w = W[b.i], on = b.i === selected;
      if (shapes !== "collision") for (const g of visualOf(b)) { const C = colour(b, g, th); place(solids, g, w, on ? [...mix(C.slice(0, 3), hue(0), 0.55), C[3] ?? 1] : C, b.i); }
      if (shapes !== "visual") for (const g of collisionOf(b)) place(solids, g, w, [...hue(1), shapes === "both" ? 0.3 : 0.75], b.i);
    }
    ghosts.forEach(g => {
      const at = g.m.at(t), GW = posing ? g.m.poses(0) : world(g.m), out = [], C = [...hue(g.hue), 0.34];
      for (const b of g.m.bodies) { const same = m.index.get(b.name); if (same >= 0 && !moves(b) && !moves(m.bodies[same])) continue; for (const x of visualOf(b)) place(out, x, GW[b.i], C, -1); }
      f.ghosts.push(out);
      if (show.trails && !posing) for (const i of trailed(g.m)) grow(lines, g.m, GW, i, [...hue(g.hue), 0.9], at.k, true);
    });
    if (show.paths) for (const p of S.paths || []) { const q = p.points, pts = []; for (let i = 0; i < q.length; i += 3) pts.push(q.slice(i, i + 3)); const C = p.rgba?.length ? p.rgba : [...rgb(c.muted), 1]; lines.strip(pts, C, 2); if (show.names && pts.length) labels.push([pts[0], p.name]); }
    if (show.markers) for (const x of S.markers || []) { place(solids, { type: "sphere", size: [x.radius || rig * 0.05] }, { p: x.pos, q: [1, 0, 0, 0] }, x.rgba?.length ? x.rgba : [...hue(2), 0.7], -1); if (show.names) labels.push([x.pos, x.name]); }
    if (show.trails && !posing && !m.still) for (const i of trailed(m)) grow(lines, m, W, i, [...rgb(c.text), 0.75], k, true);
    if (show.joints) for (const j of m.joints) joint(j, W[j.bi], lines, solids, hue, labels);
    if (!posing) {
      if (show.rays) for (const r of S.rays || []) for (let i = r.index[k] ?? 0; i < (r.index[k + 1] ?? 0); i++) { const s = r.segments, hit = r.hit ? r.hit[i] : 1; lines.add(s.slice(i * 6, i * 6 + 3), s.slice(i * 6 + 3, i * 6 + 6), [...(hit ? hue(7) : rgb(c.muted)), hit ? 0.5 : 0.18], 1); }
      if (show.forces) { const list = m.contacts(k).filter(x => x.n > 0).sort((a, b) => b.n - a.n); list.forEach((x, i) => { const l = Math.min(longest, x.n / perMetre); arrow(solids, lines, x.p, x.f.map(v => v / x.n * l), [...hue(5), 1], rig * 0.09); if (i < 6 && l > rig * 0.1) labels.push([add(x.p, x.f, l / x.n), withUnit(num(x.n, 3), "N")]); }); }
    }
    if (show.names) for (const b of m.bodies) if (visualOf(b).length) labels.push([W[b.i].p, b.name]);
    if (selected >= 0 && !show.names) labels.push([W[selected].p, m.bodies[selected].name]);
    return { f, labels };
  };
  const moves = b => b.pos.length > 3 || b.quat.length > 4;
  /** A joint: its axis, and where between its limits it stands. */
  const joint = (j, w, lines, solids, hue, labels) => {
    if (!w || j.type === "free") return;
    const o = add(w.p, qrot(w.q, j.anchor)), L = rig * 0.16, v = posing ? pose.joints[j.name] ?? m.q(j, 0) : m.q(j, k), [lo, hi] = j.range?.length === 2 ? j.range : [], edge = lo != null && (v <= lo + 0.01 * (hi - lo) || v >= hi - 0.01 * (hi - lo));
    const C = [...hue(edge ? 7 : 3), 1];
    if (show.names) labels.push([o, j.name]);
    if (j.type === "ball") return place(solids, { type: "sphere", size: [L * 0.2] }, { p: o, q: w.q }, C, -1);
    const a = unitVec(qrot(w.q, j.axis));
    if (j.type === "slide") {
      const s = lo != null ? [lo - v, hi - v] : [-L, L];
      lines.add(add(o, a, s[0]), add(o, a, s[1]), C, 3);
      if (lo != null) for (const e of s) { const x = unitVec(cross(a, Math.abs(a[2]) < 0.9 ? [0, 0, 1] : [1, 0, 0])); lines.add(add(add(o, a, e), x, -L * 0.25), add(add(o, a, e), x, L * 0.25), C, 3); }
      return place(solids, { type: "sphere", size: [L * 0.1] }, { p: o, q: w.q }, C, -1);
    }
    lines.add(add(o, a, -L), add(o, a, L), C, 3);
    solids.push({ shape: "cone", S: [L * 0.1, L * 0.1, L * 0.3], p: add(o, a, L * 0.85), q: fromZ(a), C, id: -1 });
    // The arc is the allowed range, fixed to the parent; the needle is now.
    const e = unitVec(cross(a, Math.abs(a[2]) < 0.9 ? [0, 0, 1] : [1, 0, 0])), dir = qrot(w.q, qrot(conj(w.q), e)), at = x => add(o, qrot(qaxis(a, x - v), dir), L * 0.9);
    if (lo != null && hi - lo < 2 * Math.PI + 0.01) lines.strip(Array.from({ length: 41 }, (_, i) => at(lo + (hi - lo) * i / 40)), [...C.slice(0, 3), 0.8], 2);
    lines.add(o, at(v), C, 2);
  };
  const fromZ = a => { const ax = cross([0, 0, 1], a), s = Math.hypot(...ax); return s < 1e-6 ? a[2] > 0 ? [1, 0, 0, 0] : [0, 1, 0, 0] : qaxis(ax, Math.atan2(s, a[2])); };

  const paint = (w, H, th, scale) => { // into both canvases; returns the overlay's context
    for (const c of [surface, over]) { const a = Math.round(w * scale), b = Math.round(H * scale); if (c.width !== a || c.height !== b) { c.width = a; c.height = b; } }
    const W = world(), c = THEMES[th];
    if (follow >= 0) { const p = W[follow].p; if (followAt) cam.target = add(cam.target, add(p, followAt, -1)); followAt = [...p]; }
    cam.set(w, H, all.r * 1.5 + Math.hypot(...add(cam.target, all.c, -1)));
    const { f, labels } = scene(th, W);
    last = f.solids;
    if (gl.ok) gl.draw(cam, f);
    const g = over.getContext("2d");
    g.setTransform(scale, 0, 0, scale, 0, 0); g.clearRect(0, 0, w, H);
    g.font = "600 11px system-ui, sans-serif"; g.textAlign = "left"; g.textBaseline = "middle"; g.lineJoin = "round";
    const used = [];
    if (gl.ok) for (const [p, text] of labels) { const q = cam.project(p); if (!q || q[0] < 0 || q[0] > w || q[1] < 0 || q[1] > H) continue; const x = q[0] + 8, y = q[1] - 8; if (used.some(([a, b]) => Math.abs(a - x) < 50 && Math.abs(b - y) < 12)) continue; used.push([x, y]); g.strokeStyle = c.bg; g.lineWidth = 3.5; g.strokeText(text, x, y); g.fillStyle = c.text; g.fillText(text, x, y); }
    // Directions, and the length of a force
    const o = [34, H - 34];
    g.textAlign = "center"; g.lineWidth = 2;
    [0, 1, 2].sort((a, b) => cam.b.d[a] - cam.b.d[b]).forEach(i => { const x = cam.b.r[i], y = -cam.b.u[i]; g.strokeStyle = g.fillStyle = [c.series[7], c.series[5], c.series[0]][i]; g.beginPath(); g.moveTo(...o); g.lineTo(o[0] + x * 20, o[1] + y * 20); g.stroke(); g.fillText("xyz"[i], o[0] + x * 28, o[1] + y * 28); });
    g.textAlign = "left"; g.fillStyle = c.muted; g.font = "11px system-ui, sans-serif";
    const notes = [planes.length && `Grid ${withUnit(nice(all.r / 4), "m")}`, show.forces && sizes.length && !posing && `Arrows: 0.1 m is ${withUnit(num(perMetre * 0.1, 3), "N")}, cut at ${withUnit(num(longest, 2), "m")}`].filter(Boolean);
    notes.forEach((s, i) => g.fillText(s, 74, H - 14 - (notes.length - 1 - i) * 15));
    return g;
  };
  let last = [];
  const now = () => {
    const w = viewport.clientWidth, H = viewport.clientHeight;
    if (w < 30 || H < 30) return;
    if (!size.w) { size = { w, h: H }; home(); cancelAnimationFrame(raf); }
    paint(w, H, theme() === THEMES.dark ? "dark" : "light", Math.min(2, devicePixelRatio || 1));
    pictures(); card?.update?.(); plots.forEach(p => p.cursor());
  };

  // ---------- camera pictures ----------
  const pics = (S.images || []).map(im => { const c = h("canvas", { width: im.width, height: im.height, role: "img", "aria-label": `${im.name}: picture at this time, ${num(im.min, 3)} to ${withUnit(num(im.max, 3), im.unit)}` }); let at = -1; cams.append(h("figure", c, h("figcaption", `${im.name}: dark ${num(im.min, 3)}, light ${withUnit(num(im.max, 3), im.unit)}`))); return () => { const i = m.image(im, t); if (i === at || !im.data[i]) return; at = i; const g = c.getContext("2d"), d = g.createImageData(im.width, im.height); im.data[i].forEach((v, j) => { d.data[j * 4] = d.data[j * 4 + 1] = d.data[j * 4 + 2] = v; d.data[j * 4 + 3] = 255; }); g.putImageData(d, 0, 0); }; });
  const pictures = () => { cams.hidden = !show.cameras || posing || !pics.length; if (!cams.hidden) pics.forEach(f => f()); };

  // ---------- time ----------
  const slider = h("input", { type: "range", min: 0, max: Math.max(1, T.length - 1), step: 1, value: 0, "aria-label": "Time", oninput: () => { stop(); seek(T[+slider.value]); } });
  const clock = h("output.num"), playBtn = iconButton("play", "Play", () => playing ? stop() : play());
  const index = () => { let i = 0, j = T.length - 1; while (i < j) { const c = (i + j + 1) >> 1; T[c] <= t + 1e-12 ? i = c : j = c - 1; } return i; };
  const tell = () => { const i = index(); slider.value = i; clock.textContent = `${num(playing ? t : T[i], 4)} / ${withUnit(num(T.at(-1), 4), "s")}`; slider.setAttribute("aria-valuetext", clock.textContent); };
  const seek = x => { t = Math.max(T[0], Math.min(T.at(-1), x)); k = m.at(t).k; tell(); dirty(); };
  const step = n => { stop(); seek(T[Math.max(0, Math.min(T.length - 1, index() + n))]); };
  const label = () => { fill(playBtn, icon(playing ? "pause" : "play")); playBtn.setAttribute("aria-label", playing ? "Pause" : "Play"); };
  let was = 0;
  const stop = () => { if (!playing) return; playing = false; label(); seek(T[index()]); };
  const play = () => { if (m.still && !ghosts.length || posing) return; if (t >= T.at(-1)) t = T[0]; playing = true; was = 0; label(); requestAnimationFrame(tick); };
  const tick = ts => {
    if (!playing) return;
    if (signal?.aborted || !viewport.isConnected) return stop();
    if (was) { t += Math.min(0.1, (ts - was) / 1000) * speed; if (t >= T.at(-1)) { t = T.at(-1); return stop(); } seek(t); }
    was = ts;
    requestAnimationFrame(tick);
  };
  const rate = h("select.ui-select", { "aria-label": "Speed", onchange: () => { speed = +rate.value; } }, [0.05, 0.1, 0.25, 0.5, 1, 2, 5].map(v => h("option", { value: v, selected: v === 1 }, v + "×")));
  const playbar = h("div.playbar.scene-play", iconButton("skip-prev", "Back to the start", () => { stop(); seek(T[0]); }), iconButton("chevron-start", "One step back", () => step(-1)), playBtn, iconButton("chevron-end", "One step forward", () => step(1)), slider, clock, rate);
  const timeline = () => { T = [m, ...ghosts.map(g => g.m)].reduce((a, b) => b.time.at(-1) > a.at(-1) || a.length < 2 ? b.time : a, m.time); slider.max = Math.max(1, T.length - 1); playbar.hidden = T.length < 2 || posing; seek(t); };

  // ---------- plots in step with the time ----------
  const strip = h("div.scene-plots"), plots = new Set(), own = signals(m), refs = (rec?.views || []).filter(v => v.type === "plot");
  const sources = () => [...own.map(s => ["s" + s.key, s.title]), ...refs.map(v => ["v" + v.index, v.title])];
  const addPlot = (key = sources().map(s => s[0]).find(k => ![...plots].some(p => p.key === k))) => {
    if (!key) return;
    let end = null, v = null;
    const body = h("div.scene-plot-body"), line = h("i.time-line"), me = { key, cursor() {
      if (!v) return;
      const c = v.chart, r = c.fx?.r, on = me.timed && r && !posing && t >= c.x.lo - 1e-9 && t <= c.x.hi + 1e-9;
      line.hidden = !on;
      if (on) line.style.transform = `translateX(${c.px(t)}px)`;
    }, async draw() {
      end?.abort(); end = new AbortController();
      const sig = end.signal;
      let p;
      try {
        if (me.key[0] === "s") {
          const s = own.find(x => x.key === me.key.slice(1)), make = (o, tag, i0) => o.s.series.map(([name, y], i) => ({ name: name + tag, x: o.m.time, y, hue: i + i0, style: tag ? "dashed" : "line" }));
          p = { title: s.title, plot: { x: { label: "time", unit: "s" }, y: { label: s.label, unit: s.unit }, series: make({ s, m }, "", 0) } };
          ghosts.forEach((g, n) => { const o = signals(g.m).find(x => x.key === s.key); if (o) p.plot.series.push(...make({ s: o, m: g.m }, ` · ${g.rec.id.slice(-6)}`, s.series.length === 1 ? n + 1 : 0)); });
        } else {
          p = structuredClone(await action("view", { project, run: ctx.run, index: +me.key.slice(1), max_points: 4000 }, { signal: sig }));
          const n = p.plot.series.length;
          for (const [i, g] of ghosts.entries()) { const ref = g.rec.views?.find(x => x.type === "plot" && x.title === p.title); if (!ref) continue; const o = await action("view", { project, run: g.rec.id, index: ref.index, max_points: 4000 }, { signal: sig }); p.plot.series.push(...o.plot.series.map((s, j) => ({ ...s, name: `${s.name} · ${g.rec.id.slice(-6)}`, style: "dashed", hue: n === 1 ? i + 1 : j }))); }
        }
      } catch (e) { if (!sig.aborted) fill(body, h("p.muted.pad", e.message)); return; }
      if (sig.aborted) return;
      me.timed = p.plot.x.unit === "s";
      v = plotView(p, { signal: sig, wheel: false });
      v.chart.onView = () => me.cursor();
      let down = null;
      v.chart.canvas.addEventListener("pointerdown", e => { down = [e.clientX, e.clientY]; });
      v.chart.canvas.addEventListener("pointerup", e => { if (down && me.timed && !posing && Math.hypot(e.clientX - down[0], e.clientY - down[1]) < 4) { stop(); seek(v.chart.ix(e.clientX - v.chart.canvas.getBoundingClientRect().left)); } });
      v.chart.el.append(line);
      fill(body, v.el);
    } };
    const pick = h("select.ui-select.mini", { "aria-label": "What to plot", onchange: () => { me.key = pick.value; me.draw(); } }, sources().map(([k, n]) => h("option", { value: k, selected: k === key }, n)));
    me.el = h("section.scene-plot", { "aria-label": "Plot" }, h("header", pick, h("span.grow"), iconButton("close", "Remove this plot", () => { end?.abort(); plots.delete(me); me.el.remove(); more(); })), body);
    plots.add(me); strip.insertBefore(me.el, adder); me.draw(); more();
  };
  const adder = button("Add a plot", () => addPlot(), { icon: "plus", quiet: true }), more = () => { const n = sources().length; adder.hidden = !n || plots.size >= Math.min(6, n); strip.hidden = !n; strip.dataset.n = plots.size; dirty(); };
  signal?.addEventListener("abort", () => plots.forEach(p => p.draw = () => {}));
  strip.append(adder);

  // ---------- other runs on the same timeline ----------
  const drawKey = () => fill(key, ghosts.length > 0 && [h("span", h("i", { class: "solid" }), rec ? runName(rec) : "This run"), ghosts.map(g => h("span", h("i", { style: { background: seriesColor(theme(), g.hue) } }), runName(g.rec), iconButton("close", `Stop comparing with ${runName(g.rec)}`, () => { ghosts.splice(ghosts.indexOf(g), 1); changed(); })))]);
  const changed = () => { drawKey(); timeline(); plots.forEach(p => p.draw()); };
  const overlay = async ids => {
    for (const id of ids) try {
      if (id === ctx.run || ghosts.some(g => g.rec.id === id)) continue;
      const o = await loadScene(project, id, { signal });
      if (!o.view) { toast(`${runName(o.rec)} has no 3-D scene.`, { tone: "danger" }); continue; }
      const hue = [1, 2, 4, 6, 0, 5].find(x => !ghosts.some(g => g.hue === x)) ?? 1;
      ghosts.push({ m: new Motion(o.view.scene), rec: o.rec, hue });
    } catch (e) { if (e.name !== "AbortError") toast(e.message, { tone: "danger" }); }
    if (!signal?.aborted) changed();
  };
  const others = ctx.run ? sortedRuns().filter(r => r.id !== ctx.run && r.operation === rec?.operation && r.status === "succeeded").slice(0, 40) : [];

  // ---------- inspect a body ----------
  let card = null;
  const side = h("div.scene-side"), row = (a, ...b) => h("div", h("dt", a), h("dd", b));
  const vec = (v, u, d = 4) => `${v.map(x => num(tidy(x, 9), d)).join(", ")}${u ? " " + unit(u) : ""}`;
  const angle = (j, v) => j.type === "slide" ? withUnit(num(v, 4), "m") : `${num(v * DEG, 4)}° (${withUnit(num(v, 4), "rad")})`;
  const inspect = b => {
    const live = h("dl.kv"), when = h("p.scene-now"), R = Math.max(2e-3, 0.03 * Math.max(0, ...(b.geoms || []).map(radius)));
    return { el: h("section.scene-card", { "aria-label": `Body ${b.name}` }, h("header", h("h2", b.name), h("span.grow"), iconButton("close", "Close", () => select(-1))),
      h("dl.kv", row("Mass", b.mass ? withUnit(num(b.mass, 5), "kg") : "not recorded"), b.inertia?.length > 0 && row(b.inertia.length === 3 ? "Inertia (principal)" : "Inertia", vec(b.inertia, "kg*m^2")), b.com?.length > 0 && row("Centre of mass", vec(b.com, "m")), b.parent && row("Attached to", b.parent), Object.entries(b.info || {}).map(([a, v]) => row(a.replace(/[_-]/g, " ").replace(/^./, c => c.toUpperCase()), v))), when, live),
      update() {
        const w = world()[b.i], touch = posing ? null : S.contacts && touching(b, w, m.contacts(k), R);
        when.textContent = posing ? "In this pose" : m.still ? "As placed" : `At ${withUnit(num(T[index()], 4), "s")}`;
        fill(live, row("Position", vec(w.p, "m")), row("Roll, pitch, yaw", vec(toRPY(w.q).map(x => x * DEG), "deg", 3)),
          b.joints.filter(j => j.type !== "free").map(j => { const v = posing ? pose.joints[j.name] ?? m.q(j, 0) : m.q(j, k), f = posing ? null : m.force(j, k); return [row(`Joint ${j.name}`, j.type === "ball" ? "ball" : angle(j, v)), j.range?.length === 2 && row("Limits", j.type === "slide" ? vec(j.range, "m") : vec(j.range.map(x => x * DEG), "deg")), f != null && row("Actuator", withUnit(num(f, 4), j.type === "slide" ? "N" : "N*m"), j.limit ? h("span.muted", ` of ${withUnit(num(j.limit, 4), j.type === "slide" ? "N" : "N*m")}`) : null)]; }),
          touch && row("Contacts on its surface", touch.length ? `${touch.length}, together ${withUnit(num(Math.hypot(...touch.reduce((s, c) => add(s, c.f), [0, 0, 0])), 4), "N")}` : "none"));
      } };
  };
  const select = i => { selected = i; bodyPick.value = String(i); refresh(); };
  const refresh = () => { card = posing ? poser() : selected >= 0 ? inspect(m.bodies[selected]) : null; fill(side, card?.el); side.hidden = !card; root.dataset.side = card ? "on" : "off"; dirty(); };

  // ---------- move it by hand ----------
  const poser = () => {
    const fields = [];
    const number = (name, aria, get, set, u, st, digits) => { const i = h("input.ui-input", { type: "number", step: st, "aria-label": name ? `${aria}, ${name}` : aria, onchange: () => { const v = parseFloat(i.value); if (isFinite(v)) { set(v); touched(); } else i.value = tidy(get(), digits); } }); fields.push(() => { if (document.activeElement !== i || !i.matches(":focus")) i.value = tidy(get(), digits); }); return h("label.scene-num", h("span", name), i, h("span.muted", unit(u))); };
    const sliders = movable.map(j => {
      const s = j.type === "slide" ? 1 : DEG, [lo, hi] = j.range?.length === 2 ? j.range : j.type === "slide" ? [-rig, rig] : [-Math.PI, Math.PI], get = () => pose.joints[j.name] ?? m.q(j, 0), set = v => { pose.joints[j.name] = j.range?.length === 2 ? Math.max(lo, Math.min(hi, v)) : v; };
      const r = h("input", { type: "range", min: lo, max: hi, step: (hi - lo) / 1000, "aria-label": `Joint ${j.name}`, oninput: () => { set(+r.value); touched(); } });
      fields.push(() => { r.value = get(); r.setAttribute("aria-valuetext", angle(j, get())); });
      return h("div.scene-joint", h("span.field-label", j.name), r, number("", `Joint ${j.name}, value`, () => get() * s, v => set(v / s), j.type === "slide" ? "m" : "deg", j.type === "slide" ? 0.01 : 1, j.type === "slide" ? 4 : 2));
    });
    const free = loose.map(b => {
      const get = () => pose.bodies[b.name] || m.pose(b, 0), put = (p, q) => { pose.bodies[b.name] = { p, q }; };
      return h("fieldset.scene-free", h("legend", b.name), ["x", "y", "z"].map((a, i) => number(a, b.name, () => get().p[i], v => { const w = get(), p = [...w.p]; p[i] = v; put(p, w.q); }, "m", 0.01, 4)), ["roll", "pitch", "yaw"].map((a, i) => number(a, b.name, () => toRPY(get().q)[i] * DEG, v => { const w = get(), e = toRPY(w.q); e[i] = v / DEG; put(w.p, fromRPY(e)); }, "deg", 1, 2)));
    });
    const moved = () => Object.keys(pose.joints).length + Object.keys(pose.bodies).length > 0, foot = h("div.row");
    const buttons = () => fill(foot, experiment && (saved ? button("Simulate from here", () => go(simulate(project, experiment, rec.operation?.startsWith("robot.") ? rec.params : {})), { icon: "run", primary: true }) : button("Save as start pose", save, { icon: "save", primary: true, disabled: !moved() })), button("Put it back", () => { pose = { joints: {}, bodies: {} }; touched(); }, { icon: "undo", quiet: true, disabled: !moved() }), !m.still && button("Done", () => setPosing(false), { quiet: true }));
    const touched = () => { saved = false; fields.forEach(f => f()); buttons(); dirty(); };
    const save = async () => {
      const joints = {}, bodies = {};
      for (const [n, v] of Object.entries(pose.joints)) joints[n] = m.joints.find(j => j.name === n).type === "slide" ? tidy(v, 6) : `${tidy(v * DEG, 4)} deg`;
      for (const [n, w] of Object.entries(pose.bodies)) bodies[n] = { pos: w.p.map(x => tidy(x, 6)), rpy: toRPY(w.q).map(x => tidy(x, 8)) };
      try { await saveStart(project, experiment, { joints, bodies }); saved = true; buttons(); toast(`Start pose saved in ${experiment}`, { action: { label: "Open", onAction: () => { location.hash = `#/p/${project}/file/${experiment}`; } } }); } catch (e) { toast(e.message, { tone: "danger" }); }
    };
    touched.call(); fields.forEach(f => f());
    return { moved: touched, el: h("section.scene-card", { "aria-label": "Start pose" }, h("header", h("h2", "Start pose"), h("span.grow"), iconButton("close", "Close", () => setPosing(false))), h("p.muted.small", "Move a slider, or drag a part in the picture. Shift and drag lifts a free body. Only the joints are followed here: contacts and gravity act once it is simulated."), sliders, free, !experiment && rec && h("p.muted.small", "To keep a pose, inspect an experiment that uses this model."), foot) };
  };
  const go = async p => { try { const r = await p; state.runs.set(r.id, state.runs.get(r.id) || r); emit("runs"); location.hash = `#/p/${project}/run/${r.id}`; } catch (e) { toast(e.message, { tone: "danger" }); } };
  const setPosing = v => { stop(); posing = v && canPose; if (posing) seek(T[0]); playbar.hidden = posing || T.length < 2; poseBtn?.setAttribute("aria-pressed", String(posing)); refresh(); };
  const poseBtn = canPose ? h("button.chip", { type: "button", "aria-pressed": "false", onclick: () => setPosing(!posing) }, "Move by hand") : null;

  // ---------- input ----------
  const touches = new Map(), at = e => { const b = over.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
  const turnBy = (dx, dy) => { cam.az -= dx * 0.008; cam.el = Math.max(-1.55, Math.min(1.55, cam.el + dy * 0.008)); dirty(); };
  const pan = (dx, dy) => { const s = 2 * cam.dist / cam.f / (viewport.clientHeight || 1); cam.target = add(add(cam.target, cam.b.r, -dx * s), cam.b.u, dy * s); dirty(); };
  const zoom = f => { cam.dist = Math.max(all.r * 0.01, Math.min(all.r * 60, cam.dist * f)); dirty(); };
  const meet = (x, y, o, n) => { const r = cam.ray(x, y), d = dot(r.dir, n); if (Math.abs(d) < 1e-6) return null; const s = dot(add(o, r.from, -1), n) / d; return s > 0 ? add(r.from, r.dir, s) : null; };
  let drag = null, press = null;
  /** Start dragging the joint or free body that carries body i. */
  const grab = (i, x, y) => {
    for (; i >= 0; i = m.bodies[i].pi) {
      const b = m.bodies[i], W = world();
      if (loose.includes(b)) return { move(px, py, up) { const w = pose.bodies[b.name] || world()[b.i], n = up ? unitVec([cam.b.d[0], cam.b.d[1], 0]) : [0, 0, 1], a = meet(this.x, this.y, w.p, n), c = meet(px, py, w.p, n); if (a && c) { const d = add(c, a, -1); pose.bodies[b.name] = { p: up ? [w.p[0], w.p[1], w.p[2] + d[2]] : add(w.p, d), q: w.q }; } this.x = px; this.y = py; }, x, y };
      const j = b.joints.find(q => movable.includes(q));
      if (!j) continue;
      const clamp = v => j.range?.length === 2 ? Math.max(j.range[0], Math.min(j.range[1], v)) : v, v0 = pose.joints[j.name] ?? m.q(j, 0), o = add(W[i].p, qrot(W[i].q, j.anchor)), a = unitVec(qrot(W[i].q, j.axis));
      let v = v0;
      const facing = dot(a, cam.b.d);
      return { x, y, move(px, py) {
        if (j.type === "slide") { const s = cam.project(o), e = cam.project(add(o, a, rig * 0.1)); if (s && e) { const dx = e[0] - s[0], dy = e[1] - s[1], l = dx * dx + dy * dy; if (l > 4) v += rig * 0.1 * ((px - this.x) * dx + (py - this.y) * dy) / l; } }
        else if (Math.abs(facing) > 0.2) { const p = meet(this.x, this.y, o, a), q = meet(px, py, o, a); if (p && q) { const u = add(p, o, -1), w = add(q, o, -1); v += Math.atan2(dot(cross(u, w), a), dot(u, w)); } }
        else { const s = cross(a, cam.b.d); v += ((px - this.x) * dot(s, cam.b.r) - (py - this.y) * dot(s, cam.b.u)) * 0.01; } // the axis lies across the view
        pose.joints[j.name] = clamp(v); this.x = px; this.y = py;
      } };
    }
    return null;
  };
  over.addEventListener("wheel", e => { if (ctx.wheel === false && !e.ctrlKey && document.activeElement !== over) return; e.preventDefault(); zoom(Math.exp(Math.max(-60, Math.min(60, e.deltaY)) * 0.004)); }, { passive: false });
  over.addEventListener("pointerdown", e => {
    const p = at(e);
    touches.set(e.pointerId, p); over.setPointerCapture(e.pointerId);
    press = touches.size === 1 && e.button === 0 ? { p, id: e.pointerId } : null;
    drag = null;
    if (posing && press && gl.ok) { const i = gl.pick(cam, last, ...p); if (i >= 0) drag = grab(i, ...p); dirty(); }
  });
  over.addEventListener("pointermove", e => {
    const w = touches.get(e.pointerId);
    if (!w) return;
    const p = at(e);
    if (press && Math.hypot(p[0] - press.p[0], p[1] - press.p[1]) < 4) return; // still a tap
    press = null;
    if (touches.size === 2) {
      const o = [...touches].find(([i]) => i !== e.pointerId)[1], len = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1]) || 1;
      pan((p[0] - w[0]) / 2, (p[1] - w[1]) / 2); zoom(len(w, o) / len(p, o));
    } else if (drag) { drag.move(...p, e.shiftKey); card?.moved?.(); } else if (e.shiftKey || e.buttons & 6) pan(p[0] - w[0], p[1] - w[1]); else turnBy(p[0] - w[0], p[1] - w[1]);
    touches.set(e.pointerId, p);
  });
  over.addEventListener("pointerup", e => { touches.delete(e.pointerId); if (press && gl.ok && !posing) { const i = gl.pick(cam, last, ...press.p); select(i); } press = drag = null; });
  over.addEventListener("pointercancel", e => { touches.delete(e.pointerId); press = drag = null; });
  over.addEventListener("contextmenu", e => e.preventDefault());
  over.addEventListener("dblclick", e => { if (gl.ok && gl.pick(cam, last, ...at(e)) < 0) home(); });
  over.addEventListener("keydown", e => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const d = { ArrowLeft: [-12, 0], ArrowRight: [12, 0], ArrowUp: [0, -12], ArrowDown: [0, 12] }[e.key], c = e.key;
    if (d) e.shiftKey ? pan(-d[0] * 2, -d[1] * 2) : turnBy(...d);
    else if (c === "+" || c === "=") zoom(1 / 1.2); else if (c === "-") zoom(1.2); else if (c === "0") home();
    else if (c === " " && !playbar.hidden) playing ? stop() : play(); else if (c === "," && !playbar.hidden) step(-1); else if (c === "." && !playbar.hidden) step(1);
    else if (c === "Home" && !playbar.hidden) { stop(); seek(T[0]); } else if (c === "End" && !playbar.hidden) { stop(); seek(T.at(-1)); }
    else return;
    e.preventDefault();
  });

  // ---------- put together ----------
  const bodyPick = h("select.ui-select.mini", { "aria-label": "Inspect a body", onchange: () => { if (posing) setPosing(false); select(+bodyPick.value); } }, h("option", { value: -1 }, "Inspect…"), m.bodies.map(b => h("option", { value: b.i }, b.name)));
  const followPick = h("select.ui-select.mini", { "aria-label": "Follow a body", onchange: () => { follow = +followPick.value; followAt = null; if (follow >= 0) { cam.target = [...world()[follow].p]; cam.dist = Math.min(cam.dist, rig * 6); } dirty(); } }, h("option", { value: -1 }, "Camera stays"), m.bodies.filter(moves).map(b => h("option", { value: b.i }, `Follow ${b.name}`)));
  const shapePick = h("select.ui-select.mini", { "aria-label": "Which shapes", onchange: () => { shapes = shapePick.value; dirty(); } }, h("option", { value: "visual" }, "Visual shapes"), h("option", { value: "collision" }, "Collision shapes"), h("option", { value: "both" }, "Both shapes"));
  const versus = others.length ? h("select.ui-select.mini", { "aria-label": "Compare with another run", onchange: () => { const id = versus.value; versus.value = ""; if (ghosts.length >= 5) return toast("At most five other runs at once."); overlay([id]); } }, h("option", { value: "" }, "Compare with…"), others.map(r => h("option", { value: r.id }, runName(r)))) : null;
  const chip = (name, text) => h("button.chip", { type: "button", "aria-pressed": String(show[name]), onclick: e => { show[name] = !show[name]; e.currentTarget.setAttribute("aria-pressed", String(show[name])); dirty(); } }, text);
  const tools = h("div.scene-tools", { role: "group", "aria-label": "What to show" }, bodyPick, !m.still && m.bodies.some(moves) && followPick, m.bodies.some(b => b.geoms?.some(g => g.role === "collision")) && shapePick, versus,
    poseBtn, sizes.length > 0 && chip("forces", "forces"), m.joints.some(j => j.type !== "free") && chip("joints", "joints"), S.rays?.length > 0 && chip("rays", "rays"), !m.still && chip("trails", "trails"), S.paths?.length > 0 && chip("paths", "paths"), S.markers?.length > 0 && chip("markers", "markers"), pics.length > 0 && chip("cameras", "camera"), chip("names", "names"));
  if (!gl.ok) viewport.replaceChildren(h("div.empty", { role: "status" }, icon("mesh"), h("h2", "No 3-D picture here"), h("p", "This window has no WebGL2, which draws the scene. The numbers, plots and poses below still work. To see it in 3-D, open Crimson in a current browser, on this computer or through Sol on a phone.")));
  const root = h("div.view-plot.scene", h("div.scene-stage", viewport, side), playbar, strip);
  surface.addEventListener("webglcontextlost", e => { e.preventDefault(); gl.lost(); });
  surface.addEventListener("webglcontextrestored", () => { gl.start(); dirty(); });
  const ro = new ResizeObserver(dirty);
  ro.observe(viewport);
  on("theme", () => { drawKey(); dirty(); }, signal);
  signal?.addEventListener("abort", () => { ro.disconnect(); playing = false; cancelAnimationFrame(raf); gl.close(); });
  timeline(); refresh(); more();
  if (own.length && !ctx.bare) addPlot();
  if (ctx.ghosts?.length) overlay(ctx.ghosts);

  return {
    el: root, tools, chart: gl.ok ? { reset: home, zoom, draw: dirty } : null,
    exports: {
      ...(gl.ok ? { png: () => {
        const w = Math.max(700, viewport.clientWidth), H = Math.max(450, viewport.clientHeight), c = h("canvas", { width: w * 2, height: (H + 30) * 2 }), g = c.getContext("2d");
        g.scale(2, 2); g.fillStyle = THEMES.light.bg; g.fillRect(0, 0, w, H + 30);
        g.fillStyle = THEMES.light.text; g.font = "600 14px system-ui, sans-serif"; g.textBaseline = "top"; g.fillText(`${view.title}${m.still ? "" : `, t = ${withUnit(num(T[index()], 4), "s")}`}`, 16, 9);
        paint(w, H, "light", 2);
        g.drawImage(surface, 0, 30, w, H); g.drawImage(over, 0, 30, w, H);
        dirty();
        return new Promise(r => c.toBlob(r, "image/png"));
      } } : {}),
      csv: () => csv([["time [s]", ...m.bodies.flatMap(b => ["x [m]", "y [m]", "z [m]", "qw", "qx", "qy", "qz"].map(a => `${b.name} ${a}`)), ...movable.flatMap(j => [`${j.name} [${j.type === "slide" ? "m" : "rad"}]`, j.force?.length ? `${j.name} force [${j.type === "slide" ? "N" : "N m"}]` : []].flat())],
        ...m.time.map((x, i) => [x, ...m.poses(i).flatMap(w => [...w.p, ...w.q]), ...movable.flatMap(j => [m.q(j, i), j.force?.length ? m.force(j, i) ?? "" : []].flat())])]),
    },
  };
}
