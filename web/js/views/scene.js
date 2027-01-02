// The 3-D workspace: plays a recorded scene back, shows what acted on it,
// plots its signals in step, compares runs, and moves joints by hand.
// Everything shown comes from the run; nothing is simulated in the page.
// The parts of it: scene-data (numbers), scene-gl (drawing), scene-parts
// (tree and inspector), scene-pose (moving by hand), scene-plots (telemetry).

import { button, fill, h, icon, iconButton, num, popButton, withUnit } from "../dom.js";
import { loadScene } from "../experiment.js";
import { toast } from "../notify.js";
import { memory, on, sortedRuns, state } from "../store.js";
import { THEMES, seriesColor, theme } from "./color.js";
import { csv } from "./plot.js";
import { Camera, Lines, Renderer, arrow, place } from "./scene-gl.js";
import { Motion, add, bounds, conj, cross, dot, qaxis, qmul, qrot, radius, slim, unitVec, zTo } from "./scene-data.js";
import { inspector, partsTree } from "./scene-parts.js";
import { plotStrip } from "./scene-plots.js";
import { posing } from "./scene-pose.js";

const rgb = s => [1, 3, 5].map(i => parseInt(s.slice(i, i + 2), 16) / 255), mix = (a, b, k) => a.map((x, i) => x * (1 - k) + b[i] * k);
const nice = v => { const e = 10 ** Math.floor(Math.log10(v)), k = v / e; return (k >= 5 ? 5 : k >= 2 ? 2 : 1) * e; };
const runName = r => `${r.point ? `${r.point.param} = ${r.point.value}` : r.title} · ${r.id.slice(-6)}`;
const LOOK = { light: { ground: "#eef0f4", line: "#d3d7de", body: "#8d98aa" }, dark: { ground: "#1a1e25", line: "#2f3540", body: "#8b97ab" } };
const AXIS = [7, 5, 0]; // the palette's red, green and blue for x, y and z

/** ctx: {project, run, rec, signal, wheel, ghosts: run ids to overlay, setup: see scene-pose.js} */
export function sceneView(view, ctx = {}) {
  const { signal, project, rec, setup } = ctx, m = new Motion(view.scene), S = m.scene, cam = new Camera();
  const V = { ctx, m, S, cam, signal, project, rec, setup, ghosts: [], T: m.time, t: m.time[0], k: 0, playing: false, posing: !!setup, selected: -1, pose: setup?.pose || { joints: {}, bodies: {} }, W: m.poses(0) };
  const { ghosts } = V; // {m, rec, hue}
  V.experiment = rec?.params?.experiment || rec?.resolved?.experiment || "";
  let speed = 1, follow = -1, followAt = null, shapes = "visual";
  const show = { joints: m.still, frames: false, com: false, forces: !!S.contacts, rays: true, trails: false, paths: true, markers: true, cameras: true, names: false };

  // ---------- extent ----------
  const extent = (bodies, ks, more = []) => {
    const lo = [Infinity, Infinity, Infinity], hi = [-Infinity, -Infinity, -Infinity], points = [], take = (p, e = [0, 0, 0]) => { if (points.length < 60000) for (let i = 0; i < 8; i++) points.push([0, 1, 2].map(a => p[a] + (i >> a & 1 ? e[a] : -e[a]))); for (let i = 0; i < 3; i++) { lo[i] = Math.min(lo[i], p[i] - e[i]); hi[i] = Math.max(hi[i], p[i] + e[i]); } };
    for (const b of bodies) { const g = b.geoms.filter(x => x.type !== "plane"); for (const i of b.pos.length > 3 || b.quat.length > 4 ? ks : [0]) { const w = m.pose(b, i); if (g.length) for (const x of g) { const q = bounds(x, w); take(q.mid, q.half); } else if (b.pi >= 0) take(w.p); } }
    more.forEach(p => take(p));
    if (points.length >= 60000) points.splice(0, Infinity, ...Array.from({ length: 8 }, (_, i) => [0, 1, 2].map(a => (i >> a & 1 ? hi : lo)[a])));
    return lo[0] <= hi[0] ? { points, c: lo.map((x, i) => (x + hi[i]) / 2), r: Math.max(1e-3, Math.hypot(...lo.map((x, i) => hi[i] - x)) / 2) } : { points: [[-1, -1, 0], [1, 1, 1], [1, -1, 0], [-1, 1, 1]], c: [0, 0, 0.5], r: 1.5 };
  };
  const every = Math.max(1, Math.floor(m.time.length / 60)), along = S.paths.flatMap(p => { const n = p.points.length / 3, step = Math.max(1, Math.ceil(n / 200)); return Array.from({ length: Math.ceil(n / step) }, (_, i) => p.points.slice(i * step * 3, i * step * 3 + 3)); });
  const all = extent(m.bodies, m.time.map((_, i) => i).filter(i => i % every === 0), [...along, ...S.markers.map(x => x.pos)]);
  const near = new Set();
  for (const j of m.joints) for (let i = j.bi; i >= 0 && !near.has(i); i = m.bodies[i].pi) near.add(i);
  const rig = V.rig = Math.min(all.r, near.size ? extent(m.bodies.filter(b => near.has(b.i) && !b.geoms.some(g => g.type === "plane")), [0]).r : all.r * 0.4);
  const planes = m.bodies.flatMap(b => b.geoms.filter(g => g.type === "plane").map(g => ({ b, g })));
  const moves = b => b.pos.length > 3 || b.quat.length > 4;
  // The side from which the fewest moving things stand behind something that does not move.
  let open = null;
  const clearest = () => {
    const can = b => { for (; b; b = m.bodies[b.pi]) if (b.joints.length) return true; return false; };
    const walls = m.bodies.filter(b => !can(b)).flatMap(b => b.geoms.filter(g => g.type === "box").map(g => { const w = m.pose(b, 0), q = qmul(w.q, g.quat); return { p: add(w.p, qrot(w.q, g.pos)), back: conj(q), half: g.size }; })).slice(0, 200);
    const spots = m.bodies.filter(can).slice(0, 40).flatMap(b => [0, 0.25, 0.5, 0.75, 1].map(f => m.pose(b, Math.round(f * (m.time.length - 1))).p));
    const behind = (from, to) => walls.some(({ p, back, half }) => { // does the line of sight enter the box?
      const a = qrot(back, add(from, p, -1)), d = add(qrot(back, add(to, p, -1)), a, -1);
      let lo = 0, hi = 0.999;
      for (let i = 0; i < 3; i++) { const u = (-half[i] - a[i]) / (d[i] || 1e-12), v = (half[i] - a[i]) / (d[i] || 1e-12); lo = Math.max(lo, Math.min(u, v)); hi = Math.min(hi, Math.max(u, v)); }
      return lo < hi;
    });
    let best = -0.9, least = Infinity;
    for (const az of [-0.9, -2.24, 0.9, 2.24]) { const e = add(all.c, [Math.cos(0.42) * Math.cos(az), Math.cos(0.42) * Math.sin(az), Math.sin(0.42)], all.r * 4), n = spots.filter(s => behind(e, s)).length; if (n < least) { least = n; best = az; } }
    return best;
  };
  /** Everything in view, as near as it fits. */
  const home = () => {
    const w = viewport.clientWidth || 800, H = viewport.clientHeight || 500;
    const points = [all, ...ghosts.map(g => g.all)].flatMap(x => x.points);
    Object.assign(cam, { az: open ??= clearest(), el: 0.42, target: [...all.c] });
    // Every corner must lie inside the sides of the view. Across, that is
    // |x - ox| <= side (D - z), which gives the nearest D and the middle ox.
    const { d, r, u } = cam.basis(), up = Math.tan(cam.fov / 2), left = 1 - (cams.hidden ? 0 : Math.min(0.35, (cams.offsetWidth + 10) / w)), top = Math.min(0.35, key.offsetHeight / H), foot = w < 620 ? Math.min(0.2, 48 / H) : 0, below = 1 - top - foot, side = [up * w / H * 0.92 * left, up * 0.84 * below], most = [-Infinity, -Infinity], least = [-Infinity, -Infinity];
    for (const q of points) { const p = add(q, all.c, -1), z = dot(p, d); [dot(p, r), dot(p, u)].forEach((x, i) => { most[i] = Math.max(most[i], side[i] * z + x); least[i] = Math.max(least[i], side[i] * z - x); }); }
    cam.target = add(add(all.c, r, (most[0] - least[0]) / 2), u, (most[1] - least[1]) / 2);
    cam.dist = Math.max(all.r * 0.2, ...[0, 1].map(i => (most[i] + least[i]) / 2 / side[i]));
    cam.target = add(add(cam.target, r, (1 - left) * up * w / H * cam.dist), u, (top - foot) * up * cam.dist); // clear of the key, the camera pictures and, where it is narrow, the scales
    touched = false; follow = -1; followAt = null; followPick.value = "-1"; dirty();
  };

  const grid = nice(all.r / 4);
  /** The step of a second grid, which shows how fast things pass when the camera is near them. */
  const finer = () => cam.dist < grid * 5 ? grid / (/^2/.test(grid.toExponential()) ? 4 : 5) : 0;

  // ---------- shapes ----------
  const visualOf = b => b.seen ||= (g => { const v = g.filter(x => x.role !== "collision"); return v.length ? v : g; })(b.geoms.filter(x => x.type !== "plane"));
  const collisionOf = b => b.solid ||= b.geoms.filter(x => x.type !== "plane" && x.role !== "visual");
  const glassy = c => [...c.slice(0, 3), Math.min(c[3] ?? 1, 0.35)]; // a marker must not hide what has reached it
  const free = m.bodies.filter(b => b.joints.some(j => j.type === "free")).slice(0, 12), size = b => b.reach ||= Math.max(1e-6, ...visualOf(b).map(g => radius(g) + Math.hypot(...g.pos)));
  const colour = (b, g, th) => g.rgba || [...mix(rgb(LOOK[th].body), rgb(THEMES[th].series[b.i % 8]), 0.38), 1];

  // ---------- forces: one scale for the whole run, so arrows can be compared ----------
  const sizes = S.contacts ? Array.from({ length: S.contacts.points.length / 6 }, (_, i) => Math.hypot(...S.contacts.points.slice(i * 6 + 3, i * 6 + 6))).filter(x => x > 0).sort((a, b) => a - b) : [];
  const perMetre = sizes.length ? nice(sizes[Math.floor(sizes.length * 0.9)] / (rig * 0.4)) : 1, longest = rig * 1.5;

  // ---------- the picture ----------
  const surface = h("canvas.mesh-gl"), over = h("canvas", { tabindex: 0, role: "application", "aria-roledescription": "3-D view", "aria-label": `${view.title}: 3-D scene of ${m.bodies.length} parts. Arrow keys turn, Shift and arrows move, plus and minus zoom, 0 shows everything${m.still ? "" : ", Space plays, comma and full stop step"}. Choose a part under Parts.` });
  const key = h("div.scene-key"), cams = h("div.scene-cams"), viewport = h("div.chart.mesh.scene-port", surface, over, key, cams);
  const gl = new Renderer(surface);
  let raf = 0, rough = 0, touched = false, shape = ""; // touched: somebody chose this view; rough: how much is left out while playing, see tick
  const dirty = V.dirty = () => { cancelAnimationFrame(raf); raf = requestAnimationFrame(now); };
  const world = (q = m, at = null) => { const { k, f } = at ?? q.at(V.t); return q === m && V.posing ? m.moved(0, V.pose.joints, V.pose.bodies) : q.poses(k, V.playing ? f : 0); };
  const grow = (lines, mo, W, i, c, upto) => { // the path of a body so far
    const b = mo.bodies[i], way = b.way ||= slim(b.pos, all.r * 1e-4), n = way.upto(Math.min(upto, b.pos.length / 3 - 1));
    lines.curve(way.points, c, 2, n);
    lines.add(way.points.slice(n * 3, n * 3 + 3), W[i].p, c, 2);
  };
  const trailed = mo => { if (V.selected >= 0) { const i = mo.index.get(m.bodies[V.selected].name); return i >= 0 ? [i] : []; } const parents = new Set(mo.bodies.map(b => b.pi)); return mo.bodies.filter(b => b.pos.length > 3 && (b.joints.some(j => j.type === "free") || b.joints.length && !parents.has(b.i))).slice(0, 6).map(b => b.i); };
  const scene = (th, W) => {
    const solids = [], lines = new Lines(), c = THEMES[th], look = LOOK[th], labels = [], hue = i => rgb(c.series[i]), { k, selected } = V;
    const f = { bg: rgb(c.bg), solids, lines, ghosts: [], ground: null, shade: null };
    for (const { b, g } of planes) {
      const w = W[b.i], q = qmul(w.q, g.quat), o = add(w.p, qrot(w.q, g.pos)), X = qrot(q, [1, 0, 0]), Y = qrot(q, [0, 1, 0]), Z = qrot(q, [0, 0, 1]);
      const mid = add(all.c, o, -1), span = all.r * 1.7, step = grid, E = [0, 1].map(i => g.size[i] > 0 ? [-g.size[i], g.size[i]] : (x => [Math.floor((x - span) / step) * step, Math.ceil((x + span) / step) * step])(dot(mid, [X, Y][i])));
      if (E.some(([a, b]) => (b - a) / step > 400)) continue;
      const at = (x, y) => add(add(o, X, x), Y, y);
      if (dot(cam.b.eye, Z) > dot(o, Z) && !f.ground) f.ground = { shape: "sheet", S: [(E[0][1] - E[0][0]) / 2, (E[1][1] - E[1][0]) / 2, 1], p: at((E[0][0] + E[0][1]) / 2, (E[1][0] + E[1][1]) / 2), q, C: [...rgb(look.ground), 1], id: -1 };
      if (Z[2] > 0.9999 && cam.b.eye[2] > o[2]) f.shade = o[2];
      for (const [i, j] of [[0, 1], [1, 0]]) for (let n = Math.ceil(E[i][0] / step); n <= E[i][1] / step + 1e-9; n++) { const a = [0, 0], e = [0, 0]; a[i] = e[i] = n * step; a[j] = E[j][0]; e[j] = E[j][1]; lines.add(at(...a), at(...e), [...rgb(look.line), 1], n ? 1 : 2); }
      const fine = finer(), F = [X, Y].map((v, i) => { const x = dot(add(cam.target, o, -1), v); return [Math.max(E[i][0], x - cam.dist * 2), Math.min(E[i][1], x + cam.dist * 2)]; });
      if (fine && F.every(([a, b]) => a < b)) for (const [i, j] of [[0, 1], [1, 0]]) for (let n = Math.ceil(F[i][0] / fine); n <= F[i][1] / fine; n++) { const a = [0, 0], e = [0, 0]; a[i] = e[i] = n * fine; a[j] = F[j][0]; e[j] = F[j][1]; lines.add(at(...a), at(...e), [...rgb(look.line), 0.45], 1); }
    }
    for (const b of m.bodies) {
      const w = W[b.i], on = b.i === selected;
      if (shapes !== "collision") for (const g of visualOf(b)) { const C = colour(b, g, th); place(solids, g, w, on ? [...mix(C.slice(0, 3), hue(0), 0.55), C[3]] : C, b.i); }
      if (shapes !== "visual") for (const g of collisionOf(b)) place(solids, g, w, [...hue(on ? 0 : 1), shapes === "both" ? 0.3 : 0.75], b.i);
    }
    for (const g of ghosts) {
      const at = g.m.at(V.t), GW = world(g.m, at), out = [], C = [...hue(g.hue), 0.34];
      for (const b of g.m.bodies) { const same = m.index.get(b.name); if (same >= 0 && !moves(b) && !moves(m.bodies[same])) continue; for (const x of visualOf(b)) place(out, x, GW[b.i], C, -1); }
      f.ghosts.push(out);
      if (show.trails) for (const i of trailed(g.m)) grow(lines, g.m, GW, i, [...hue(g.hue), 0.9], at.k);
    }
    if (show.paths) for (const p of S.paths) { lines.curve((p.way ||= slim(p.points, all.r * 1e-4)).points, p.rgba || [...rgb(c.muted), 1]); if (show.names && p.points.length) labels.push([p.points.slice(0, 3), p.name]); }
    if (show.markers) for (const x of S.markers) { place(solids, { type: "sphere", size: [x.radius || rig * 0.05], pos: [0, 0, 0], quat: [1, 0, 0, 0] }, { p: x.pos, q: [1, 0, 0, 0] }, glassy(x.rgba || [...hue(2), 1]), -1); if (show.names) labels.push([x.pos, x.name]); }
    if (show.trails && !V.posing && !m.still) for (const i of trailed(m)) grow(lines, m, W, i, [...rgb(c.text), 0.75], k);
    if (show.joints) for (const j of m.joints) joint(j, W[j.bi], lines, solids, hue, labels);
    if (!V.posing) {
      if (show.rays) for (const r of S.rays) for (let i = r.index[k] ?? 0; i < (r.index[k + 1] ?? 0); i++) { const s = r.segments, hit = r.hit.length ? r.hit[i] : 1; lines.add(s.slice(i * 6, i * 6 + 3), s.slice(i * 6 + 3, i * 6 + 6), [...(hit ? hue(7) : rgb(c.muted)), hit ? 0.5 : 0.18], 1); }
      if (show.forces) { const list = m.contacts(k).filter(x => x.n > 0).sort((a, b) => b.n - a.n); list.forEach((x, i) => { const l = Math.min(longest, x.n / perMetre); arrow(solids, lines, x.p, x.f.map(v => v / x.n * l), [...hue(5), 1], rig * 0.09); if (i < 6 && onScreen(x.p, l) > 16) labels.push([add(x.p, x.f, l / x.n), withUnit(num(x.n, 3), "N")]); }); }
    }
    if (show.names) { for (const b of m.bodies) if (b.i !== selected && visualOf(b).length) labels.push([W[b.i].p, b.name]); }
    // What moves freely and is only a few pixels big is easy to lose: name it.
    else if (!V.posing) for (const b of free) { const q = b.i !== selected && cam.project(W[b.i].p); if (q && onScreen(W[b.i].p, size(b)) < 12) labels.push([W[b.i].p, b.name]); }
    if (selected >= 0) labels.unshift([W[selected].p, m.bodies[selected].name]);
    return { f, labels };
  };
  /** A joint: its axis, and where between its limits it stands. */
  const joint = (j, w, lines, solids, hue, labels) => {
    if (!w || j.type === "free") return;
    const o = add(w.p, qrot(w.q, j.anchor)), L = rig * 0.16, v = V.posing ? V.pose.joints[j.name] ?? m.q(j, 0) : m.q(j, V.k), [lo, hi] = j.range || [], edge = lo != null && (v <= lo + 0.01 * (hi - lo) || v >= hi - 0.01 * (hi - lo)), ball = S => solids.push({ shape: "sphere", S: [S, S, S], p: o, q: w.q, C, id: -1 });
    const C = [...hue(edge ? 7 : 3), 1];
    if (show.names) labels.push([o, j.name]);
    if (j.type === "ball") return ball(L * 0.2);
    const a = unitVec(qrot(w.q, j.axis)), e = unitVec(cross(a, Math.abs(a[2]) < 0.9 ? [0, 0, 1] : [1, 0, 0]));
    if (j.type === "slide") {
      const s = lo != null ? [lo - v, hi - v] : [-L, L];
      lines.add(add(o, a, s[0]), add(o, a, s[1]), C, 3);
      if (lo != null) for (const d of s) lines.add(add(add(o, a, d), e, -L * 0.25), add(add(o, a, d), e, L * 0.25), C, 3);
      return ball(L * 0.1);
    }
    lines.add(add(o, a, -L), add(o, a, L), C, 3);
    solids.push({ shape: "cone", S: [L * 0.1, L * 0.1, L * 0.3], p: add(o, a, L * 0.85), q: zTo(a), C, id: -1 });
    // The arc is the allowed range, fixed to the parent; the needle is now.
    const dir = qrot(w.q, qrot(conj(w.q), e)), at = x => add(o, qrot(qaxis(a, x - v), dir), L * 0.9);
    if (lo != null && hi - lo < 2 * Math.PI + 0.01) { lines.strip(Array.from({ length: 41 }, (_, i) => at(lo + (hi - lo) * i / 40)), [...C.slice(0, 3), 0.8], 2); lines.add(o, at(v), C, 2); }
  };
  /** What must be seen through the solids: frames, centres of mass, the arrows of a chosen thing, labels. */
  const onScreen = (p, l) => { const q = cam.project(p); return q ? l * cam.f * cam.h / 2 / q[2] : 0; }; // a length there, in pixels
  const widths = new Map();
  const marks = (g, c, W, labels, w, H) => {
    const lineTo = (a, b, color, width) => { const p = cam.project(a), q = cam.project(b); if (!p || !q) return null; g.strokeStyle = color; g.lineWidth = width; g.beginPath(); g.moveTo(p[0], p[1]); g.lineTo(q[0], q[1]); g.stroke(); return [p, q]; };
    if (show.frames) for (const b of m.bodies) { if (b.pi < 0 && !b.geoms.length) continue; const o = W[b.i].p; for (let i = 0; i < 3; i++) lineTo(o, add(o, qrot(W[b.i].q, [0, 1, 2].map(a => a === i ? 1 : 0)), rig * 0.12), c.series[AXIS[i]], 2); }
    if (show.com) for (const b of m.bodies) {
      const p = b.com && b.mass && cam.project(add(W[b.i].p, qrot(W[b.i].q, b.com)));
      if (!p) continue;
      for (let i = 0; i < 4; i++) { g.beginPath(); g.moveTo(p[0], p[1]); g.arc(p[0], p[1], 6, i * Math.PI / 2, (i + 1) * Math.PI / 2); g.fillStyle = i % 2 ? c.text : c.bg; g.fill(); }
      g.strokeStyle = c.text; g.lineWidth = 1.25; g.beginPath(); g.arc(p[0], p[1], 6, 0, 2 * Math.PI); g.stroke();
    }
    for (const r of hands.arrows()) {
      const e = lineTo(r.from, r.to, c.series[AXIS[r.i]], 4);
      if (!e) continue;
      const [p, q] = e, a = Math.atan2(q[1] - p[1], q[0] - p[0]);
      if (Math.hypot(q[0] - p[0], q[1] - p[1]) < 8) continue;
      g.save(); g.translate(q[0], q[1]); g.rotate(a); g.fillStyle = c.series[AXIS[r.i]]; g.beginPath(); g.moveTo(12, 0); g.lineTo(-3, 7); g.lineTo(-3, -7); g.fill(); g.restore();
    }
    g.font = "600 11px system-ui, sans-serif"; g.textAlign = "left"; g.textBaseline = "middle"; g.lineJoin = "round";
    const used = [], put = (text, x, y) => { g.strokeStyle = c.bg; g.lineWidth = 3.5; g.strokeText(text, x, y); g.fillStyle = c.text; g.fillText(text, x, y); };
    // Beside its point, on the first side where it covers no other label; left out if there is none.
    for (const [p, text] of labels.slice(0, 1500)) {
      const q = cam.project(p);
      if (!q || q[0] < 0 || q[0] > w || q[1] < 0 || q[1] > H) continue;
      const l = widths.get(text) ?? (widths.set(text, g.measureText(text).width), widths.get(text)), right = q[0] + 8, left = q[0] - 8 - l;
      const spot = [[right, q[1] - 8], [right, q[1] + 8], [left, q[1] - 8], [left, q[1] + 8], [right, q[1] - 24], [right, q[1] + 24]].find(([x, y]) => x > 2 && x + l < w - 2 && !used.some(([a, b, n]) => x < a + n + 5 && a < x + l + 5 && Math.abs(b - y) < 15));
      if (spot) { used.push([...spot, l]); put(text, ...spot); }
    }
    // Directions, and the scales
    const o = [34, H - 34];
    g.textAlign = "center"; g.lineWidth = 2;
    [0, 1, 2].sort((a, b) => cam.b.d[a] - cam.b.d[b]).forEach(i => { const x = cam.b.r[i], y = -cam.b.u[i]; g.strokeStyle = g.fillStyle = c.series[AXIS[i]]; g.beginPath(); g.moveTo(...o); g.lineTo(o[0] + x * 20, o[1] + y * 20); g.stroke(); g.fillText("xyz"[i], o[0] + x * 28, o[1] + y * 28); });
    g.textAlign = "left"; g.font = "11px system-ui, sans-serif";
    const notes = [planes.length && `Grid ${withUnit(num(grid, 3), "m")}${finer() ? `, fine ${withUnit(num(finer(), 3), "m")}` : ""}`, show.forces && sizes.length && !V.posing && `Force arrows: 1 cm is ${withUnit(num(perMetre * 0.01, 3), "N")}, cut at ${withUnit(num(longest * 100, 2), "cm")}`].filter(Boolean);
    notes.forEach((s, i) => put(s, 74, H - 14 - (notes.length - 1 - i) * 15));
    if (!show.paths) return;
    // Which curve is which, side by side as far as they fit.
    let x = 74, y = H - 16 - notes.length * 15;
    for (const p of S.paths.slice(0, 6)) {
      const l = 22 + g.measureText(p.name).width;
      if (x > 74 && x + l > w - 10) { x = 74; y -= 15; }
      const k = (p.rgba || rgb(c.muted)).map(v => Math.round(v * 255));
      g.strokeStyle = `rgb(${k[0]}, ${k[1]}, ${k[2]})`; g.lineWidth = 2.5; g.beginPath(); g.moveTo(x, y); g.lineTo(x + 14, y); g.stroke();
      put(p.name, x + 19, y); x += l + 12;
    }
  };
  const paint = (w, H, th, scale, glScale = scale) => { // into both canvases
    for (const [c, s] of [[surface, glScale], [over, scale]]) { const a = Math.round(w * s), b = Math.round(H * s); if (c.width !== a || c.height !== b) { c.width = a; c.height = b; } }
    const W = V.W = world();
    if (follow >= 0) { const p = W[follow].p; cam.target = followAt ? add(cam.target, add(p, followAt, -1)) : [...p]; followAt = [...p]; }
    cam.set(w, H, all.r * 1.5 + Math.hypot(...add(cam.target, all.c, -1)));
    const { f, labels } = scene(th, W);
    last = f.solids;
    if (gl.ok) gl.draw(cam, f, !(V.playing && rough));
    const g = over.getContext("2d");
    g.setTransform(scale, 0, 0, scale, 0, 0); g.clearRect(0, 0, w, H);
    if (gl.ok) marks(g, THEMES[th], W, labels, w, H);
  };
  let last = [];
  const now = () => {
    const w = viewport.clientWidth, H = viewport.clientHeight;
    if (w < 30 || H < 30) return;
    pictures();
    const room = `${w} ${H} ${key.offsetHeight} ${cams.hidden}`;
    if (!touched && room !== shape) { shape = room; home(); cancelAnimationFrame(raf); }
    const scale = Math.min(2, devicePixelRatio || 1);
    paint(w, H, theme() === THEMES.dark ? "dark" : "light", scale, scale * (V.playing ? [1, 1, 0.75, 0.5][rough] : 1));
    // Nobody reads numbers that change sixty times a second, and setting text
    // makes the browser draw that part of the page again.
    // Without a graphics card even a moving line costs as much as the whole
    // 3-D picture: everything between the two places is put together again.
    const read = !V.playing || performance.now() - told > (rough ? 250 : 120);
    if (read) { told = performance.now(); if (V.playing) tell(); cards.forEach(c => c.update()); }
    if (read || !rough) plots.cursor(read);
  };
  let told = 0;

  // ---------- camera pictures ----------
  const pics = S.images.map(im => {
    const c = h("canvas", { width: im.width, height: im.height, role: "img", "aria-label": `${im.name}: picture at this time` }), at = h("span"), range = im.min != null && im.max != null ? `dark ${num(im.min, 3)}, light ${withUnit(num(im.max, 3), im.unit)}` : "";
    let shown = -1;
    cams.append(h("figure", c, h("figcaption", h("b", im.name), at, h("span", range))));
    return () => {
      const i = m.image(im, V.t);
      if (i === shown) return;
      shown = i;
      const g = c.getContext("2d"), d = g.createImageData(im.width, im.height);
      for (let j = 0; j < im.data[i].length; j++) { const v = im.data[i][j]; d.data[j * 4] = d.data[j * 4 + 1] = d.data[j * 4 + 2] = v; d.data[j * 4 + 3] = 255; }
      g.putImageData(d, 0, 0);
      at.textContent = m.still ? "" : `taken at ${withUnit(num(im.times[i], 4), "s")}`;
    };
  });
  const pictures = () => { cams.hidden = !show.cameras || V.posing || !pics.length; if (!cams.hidden) pics.forEach(f => f()); };

  // ---------- time ----------
  const slider = h("input", { type: "range", min: 0, max: Math.max(1, V.T.length - 1), step: 1, value: 0, "aria-label": "Time", oninput: () => { stop(); seek(V.T[+slider.value]); } });
  const clock = h("output.num"), playBtn = iconButton("play", "Play", () => V.playing ? stop() : play(), { "data-ui-tip": "off" }); // a tip would keep the old name when the motion ends
  const index = () => { const T = V.T; let i = 0, j = T.length - 1; while (i < j) { const c = (i + j + 1) >> 1; T[c] <= V.t + 1e-12 ? i = c : j = c - 1; } return i; };
  const tell = () => { const T = V.T, i = index(), d = Math.max(0, Math.min(4, Math.ceil(-Math.log10((T.at(-1) - T[0]) / (T.length - 1) || 1) - 0.01))); slider.value = i; clock.textContent = `${(V.playing ? V.t : T[i]).toFixed(d)} / ${withUnit(num(T.at(-1), 4), "s")}`; slider.setAttribute("aria-valuetext", clock.textContent); };
  /** The moment that the numbers belong to: the last one recorded. */
  V.shown = () => V.T[index()];
  /** snap: to the nearest recorded moment. */
  const seek = V.seek = (x, snap) => { const T = V.T; V.t = Math.max(T[0], Math.min(T.at(-1), x)); if (snap) { const i = index(); V.t = i + 1 < T.length && T[i + 1] - V.t < V.t - T[i] ? T[i + 1] : T[i]; } V.k = m.at(V.t).k; if (!V.playing) tell(); dirty(); };
  const step = n => { stop(); seek(V.T[Math.max(0, Math.min(V.T.length - 1, index() + n))]); };
  const face = () => { fill(playBtn, icon(V.playing ? "pause" : "play")); playBtn.setAttribute("aria-label", V.playing ? "Pause" : "Play"); };
  let was = 0, slow = 0;
  const stop = V.stop = () => { if (!V.playing) return; V.playing = false; face(); seek(V.shown()); };
  const play = () => { if (V.T.length < 2 || V.posing) return; if (V.t >= V.T.at(-1)) V.t = V.T[0]; V.playing = true; was = slow = 0; face(); requestAnimationFrame(tick); };
  const tick = ts => {
    if (!V.playing) return;
    if (signal?.aborted || !viewport.isConnected) return stop();
    if (gl.busy) return requestAnimationFrame(tick);
    if (was) {
      // Without a graphics card every pixel costs. Where it cannot keep up, the
      // solids lose their smooth edges while it plays, then some resolution.
      // What was learnt holds for the next time; a still picture is always whole.
      slow = ts - was > 34 ? slow + 1 : Math.max(0, slow - 0.5);
      if (slow > 6 && rough < 3) { rough++; slow = 0; }
      V.t += Math.min(0.25, (ts - was) / 1000) * speed;
      if (V.t >= V.T.at(-1)) { V.t = V.T.at(-1); return stop(); }
      seek(V.t);
    }
    was = ts;
    requestAnimationFrame(tick);
  };
  const rate = h("select.ui-select", { "aria-label": "Speed", onchange: () => { speed = +rate.value; } }, [0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10].map(v => h("option", { value: v, selected: v === 1 }, v + "×")));
  const playbar = h("div.playbar.scene-play", iconButton("skip-prev", "Back to the start", () => { stop(); seek(V.T[0]); }), iconButton("chevron-start", "One step back", () => step(-1)), playBtn, iconButton("chevron-end", "One step forward", () => step(1)), slider, clock, rate);
  const timeline = () => { V.T = [m, ...ghosts.map(g => g.m)].reduce((a, b) => b.time.at(-1) > a.at(-1) || a.length < 2 ? b.time : a, m.time); slider.max = Math.max(1, V.T.length - 1); playbar.hidden = V.T.length < 2 || V.posing; seek(V.t); };

  // ---------- other runs on the same timeline ----------
  const drawKey = () => fill(key, ghosts.length > 0 && [h("span", h("i", { class: "solid" }), h("span.ui-truncate", rec ? runName(rec) : "This run")), ghosts.map(g => h("span", h("i", { style: { background: seriesColor(theme(), g.hue) } }), h("span.ui-truncate", runName(g.rec)), iconButton("close", `Stop comparing with ${runName(g.rec)}`, () => { ghosts.splice(ghosts.indexOf(g), 1); changed(); })))]);
  const changed = () => { drawKey(); timeline(); plots.redraw(); };
  const overlay = async ids => {
    for (const id of ids) try {
      if (id === ctx.run || ghosts.some(g => g.rec.id === id)) continue;
      const o = await loadScene(project, id, { signal });
      if (!o.view) { toast(`${runName(o.rec)} has no 3-D scene.`, { tone: "danger" }); continue; }
      const hue = [1, 2, 4, 6, 0, 5].find(x => !ghosts.some(g => g.hue === x)) ?? 1;
      const g = new Motion(o.view.scene), n = g.time.length;
      ghosts.push({ m: g, rec: o.rec, hue, all: extent(g.bodies, g.time.map((_, i) => i).filter(i => i % Math.max(1, Math.floor(n / 60)) === 0)) });
      shape = ""; // everything in view again
    } catch (e) { if (e.name !== "AbortError") toast(e.message, { tone: "danger" }); }
    if (!signal?.aborted) changed();
  };
  const others = ctx.run && !setup ? sortedRuns().filter(r => r.id !== ctx.run && r.operation === rec?.operation && r.status === "succeeded").slice(0, 40) : [];

  // ---------- the panel beside the picture ----------
  const side = h("div.scene-side"), hands = posing(V), tree = partsTree(V), treeBox = h("section.scene-parts", { "aria-label": "Parts" }, tree.el);
  let cards = [], poseCard = null, parts = setup ? false : memory.get("scene.parts", false);
  const refresh = () => {
    const part = V.selected >= 0 ? inspector(V, m.bodies[V.selected]) : null;
    if (V.posing) poseCard ||= hands.card(); else poseCard = null;
    cards = [part, poseCard].filter(Boolean);
    treeBox.hidden = !parts; partsBtn.setAttribute("aria-pressed", String(parts));
    fill(side, treeBox, setup || !part ? [poseCard?.el, part?.el] : [part.el, poseCard?.el]);
    side.hidden = !parts && !cards.length;
    root.dataset.side = side.hidden ? "off" : "on";
    if (parts) tree.select();
    if (V.posing) requestAnimationFrame(hands.chose);
    dirty();
  };
  V.select = i => { V.selected = i; refresh(); };
  V.setPosing = v => { stop(); V.posing = v && hands.possible; if (V.posing) seek(V.T[0]); playbar.hidden = V.posing || V.T.length < 2; poseBtn?.setAttribute("aria-pressed", String(V.posing)); refresh(); };
  V.takePose = () => { state.takenPose = { project, path: V.experiment, pose: V.pose }; location.hash = `#/p/${project}/lab/${V.experiment}`; };

  // ---------- input ----------
  const touches = new Map(), at = e => { const b = over.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
  const turnBy = (dx, dy) => { touched = true; cam.az -= dx * 0.008; cam.el = Math.max(-1.55, Math.min(1.55, cam.el + dy * 0.008)); dirty(); };
  const pan = (dx, dy) => { touched = true; const s = 2 * cam.dist / cam.f / (viewport.clientHeight || 1); cam.target = add(add(cam.target, cam.b.r, -dx * s), cam.b.u, dy * s); dirty(); };
  const zoom = f => { touched = true; cam.dist = Math.max(all.r * 0.01, Math.min(all.r * 60, cam.dist * f)); dirty(); };
  const pick = p => gl.ok ? gl.pick(cam, last, ...p) : -1;
  let drag = null, press = null;
  over.addEventListener("wheel", e => { if (ctx.wheel === false && !e.ctrlKey && document.activeElement !== over) return; e.preventDefault(); zoom(Math.exp(Math.max(-60, Math.min(60, e.deltaY)) * 0.004)); }, { passive: false });
  over.addEventListener("pointerdown", e => {
    const p = at(e);
    touches.set(e.pointerId, p); over.setPointerCapture(e.pointerId);
    press = touches.size === 1 && e.button === 0 ? { p, on: -1 } : null;
    drag = null;
    if (V.posing && press) { press.on = pick(p); drag = hands.grab(press.on, ...p, e.pointerType === "touch" ? 24 : 11); dirty(); }
  });
  over.addEventListener("pointermove", e => {
    const w = touches.get(e.pointerId), p = at(e);
    if (!w) { if (V.posing && e.pointerType === "mouse") over.style.cursor = hands.arrowAt(...p, 11) ? "move" : ""; return; }
    if (press && Math.hypot(p[0] - press.p[0], p[1] - press.p[1]) < (e.pointerType === "touch" ? 8 : 4)) return; // still a tap
    press = null;
    if (touches.size === 2) {
      const o = [...touches].find(([i]) => i !== e.pointerId)[1], len = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1]) || 1;
      pan((p[0] - w[0]) / 2, (p[1] - w[1]) / 2); zoom(len(w, o) / len(p, o));
    } else if (drag) drag.move(...p); else if (e.shiftKey || e.buttons & 6) pan(p[0] - w[0], p[1] - w[1]); else turnBy(p[0] - w[0], p[1] - w[1]);
    touches.set(e.pointerId, p);
  });
  over.addEventListener("pointerup", e => { touches.delete(e.pointerId); if (press) V.select(V.posing ? press.on : pick(press.p)); press = drag = null; });
  over.addEventListener("pointercancel", e => { touches.delete(e.pointerId); press = drag = null; });
  over.addEventListener("contextmenu", e => e.preventDefault());
  over.addEventListener("dblclick", e => { if (pick(at(e)) < 0) home(); });
  over.addEventListener("keydown", e => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const d = { ArrowLeft: [-12, 0], ArrowRight: [12, 0], ArrowUp: [0, -12], ArrowDown: [0, 12] }[e.key], c = e.key, plays = !playbar.hidden;
    if (d) e.shiftKey ? pan(-d[0] * 2, -d[1] * 2) : turnBy(...d);
    else if (c === "+" || c === "=") zoom(1 / 1.2); else if (c === "-") zoom(1.2); else if (c === "0") home();
    else if (c === " " && plays) V.playing ? stop() : play(); else if (c === "," && plays) step(-1); else if (c === "." && plays) step(1);
    else if (c === "Home" && plays) { stop(); seek(V.T[0]); } else if (c === "End" && plays) { stop(); seek(V.T.at(-1)); } else if (c === "Escape" && V.selected >= 0) V.select(-1);
    else return;
    e.preventDefault(); e.stopPropagation();
  });

  // ---------- put together ----------
  const partsBtn = h("button.chip", { type: "button", "aria-pressed": "false", onclick: () => { parts = !parts; if (!setup) memory.set("scene.parts", parts); refresh(); } }, "Parts");
  const followPick = h("select.ui-select.mini", { "aria-label": "Camera", onchange: () => { follow = +followPick.value; followAt = null; touched = true; if (follow >= 0) cam.dist = Math.min(cam.dist, rig * 6); dirty(); } }, h("option", { value: -1 }, "Camera stays"), m.bodies.filter(moves).slice(0, 200).map(b => h("option", { value: b.i }, `Follow ${b.name}`)));
  const OPTIONS = [["joints", "Joint axes and limits", m.joints.some(j => j.type !== "free")], ["frames", "Frames of the parts", true], ["com", "Centres of mass", m.bodies.some(b => b.com && b.mass)], ["forces", "Contact forces", sizes.length], ["rays", "Sensor rays", S.rays.length], ["cameras", "Camera pictures", pics.length], ["trails", "Trails", !m.still], ["paths", "Paths", S.paths.length], ["markers", "Markers", S.markers.length], ["names", "Names", true]].filter(o => o[2]);
  const options = () => [
    m.bodies.some(b => b.geoms.some(g => g.role === "collision")) && h("fieldset", h("legend", "Shapes"), [["visual", "As it looks"], ["collision", "What collides"], ["both", "Both"]].map(([k, t]) => h("label.check", h("input", { type: "radio", name: "shapes", checked: shapes === k, onchange: () => { shapes = k; dirty(); } }), h("span", t)))),
    h("fieldset", h("legend", "Show"), OPTIONS.map(([k, t]) => h("label.check", h("input", { type: "checkbox", checked: show[k], onchange: e => { show[k] = e.target.checked; dirty(); } }), h("span", t))))];
  const versus = others.length ? h("select.ui-select.mini", { "aria-label": "Compare with another run", onchange: () => { const id = versus.value; versus.value = ""; if (ghosts.length >= 5) return toast("At most five other runs at once."); overlay([id]); } }, h("option", { value: "" }, "Compare with…"), others.map(r => h("option", { value: r.id }, runName(r)))) : null;
  const poseBtn = hands.possible && !setup && !ctx.ghosts ? h("button.chip", { type: "button", "aria-pressed": "false", onclick: () => V.setPosing(!V.posing) }, "Move by hand") : null;
  const tools = h("div.scene-tools", { role: "group", "aria-label": "3-D view" }, partsBtn, popButton("Show", options, { "aria-label": "What to show" }), poseBtn, !m.still && !setup && m.bodies.some(moves) && followPick, versus);
  if (!gl.ok) viewport.replaceChildren(h("div.empty", { role: "status" }, icon("mesh"), h("h2", "No 3-D picture here"), h("p", "This window has no WebGL2, which draws the scene. The numbers, plots and poses below still work. To see it in 3-D, open Crimson in a current browser, on this computer or through Sol on a phone.")));
  const plots = setup ? { el: null, any: false, cursor() {}, redraw() {} } : plotStrip(V);
  const notes = m.notes.length ? h("p.note.scene-note", { role: "status" }, icon("warning"), m.notes.join(" ")) : null;
  const root = h("div.view-plot.scene", h("div.scene-stage", viewport, side), notes, playbar, plots.el);
  surface.addEventListener("webglcontextlost", e => { e.preventDefault(); gl.lost(); });
  surface.addEventListener("webglcontextrestored", () => { gl.start(); dirty(); });
  const ro = new ResizeObserver(dirty);
  ro.observe(viewport);
  on("theme", () => { drawKey(); dirty(); }, signal);
  signal?.addEventListener("abort", () => { ro.disconnect(); V.playing = false; cancelAnimationFrame(raf); gl.close(); });
  timeline(); refresh();
  if (plots.any && !ctx.bare) plots.start();
  if (ctx.ghosts?.length) overlay(ctx.ghosts);

  const sliding = j => j.type === "slide", jointed = m.joints.filter(j => j.type === "hinge" || j.type === "slide");
  return {
    el: root, tools, chart: gl.ok ? { reset: home, zoom, draw: dirty } : null,
    /** The pose was changed from outside (setup). */
    posed: () => { poseCard?.refresh(); dirty(); },
    exports: {
      ...(gl.ok ? { png: () => {
        const w = Math.max(700, viewport.clientWidth), H = Math.max(450, viewport.clientHeight), c = h("canvas", { width: w * 2, height: (H + 30) * 2 }), g = c.getContext("2d");
        g.scale(2, 2); g.fillStyle = THEMES.light.bg; g.fillRect(0, 0, w, H + 30);
        g.fillStyle = THEMES.light.text; g.font = "600 14px system-ui, sans-serif"; g.textBaseline = "top"; g.fillText(`${view.title}${m.still || V.posing ? "" : `, t = ${withUnit(num(V.shown(), 4), "s")}`}`, 16, 9);
        paint(w, H, "light", 2);
        g.drawImage(surface, 0, 30, w, H); g.drawImage(over, 0, 30, w, H);
        dirty();
        return new Promise(r => c.toBlob(r, "image/png"));
      } } : {}),
      csv: () => csv([["time [s]", ...m.bodies.flatMap(b => ["x [m]", "y [m]", "z [m]", "qw", "qx", "qy", "qz"].map(a => `${b.name} ${a}`)), ...jointed.flatMap(j => [`${j.name} [${sliding(j) ? "m" : "rad"}]`, j.force.length ? `${j.name} ${sliding(j) ? "force [N]" : "torque [N*m]"}` : []].flat())],
        ...m.time.map((x, i) => [x, ...m.poses(i).flatMap(w => [...w.p, ...w.q]), ...jointed.flatMap(j => [m.value(j, i) ?? "", j.force.length ? m.force(j, i) ?? "" : []].flat())])]),
    },
  };
}
