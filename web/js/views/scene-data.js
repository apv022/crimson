// The numbers behind the 3-D scene: rotations, poses at a time, forward
// kinematics, signals to plot, and writing a start pose into an experiment.
// No drawing here. Quaternions are w, x, y, z; lengths in metres, z up.

export const DEG = 180 / Math.PI;
// ---------- rotations ----------
export const qmul = (a, b) => [a[0] * b[0] - a[1] * b[1] - a[2] * b[2] - a[3] * b[3], a[0] * b[1] + a[1] * b[0] + a[2] * b[3] - a[3] * b[2], a[0] * b[2] - a[1] * b[3] + a[2] * b[0] + a[3] * b[1], a[0] * b[3] + a[1] * b[2] - a[2] * b[1] + a[3] * b[0]];
export const conj = q => [q[0], -q[1], -q[2], -q[3]];
export const add = (a, b, k = 1) => [a[0] + k * b[0], a[1] + k * b[1], a[2] + k * b[2]];
export const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
export const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
export const unitVec = v => { const l = Math.hypot(...v) || 1; return v.map(x => x / l); };
export const qrot = (q, v) => { const u = [q[1], q[2], q[3]], t = cross(u, v).map(x => 2 * x), c = cross(u, t); return [v[0] + q[0] * t[0] + c[0], v[1] + q[0] * t[1] + c[1], v[2] + q[0] * t[2] + c[2]]; };
export const qaxis = (axis, a) => { const u = unitVec(axis), s = Math.sin(a / 2); return [Math.cos(a / 2), u[0] * s, u[1] * s, u[2] * s]; };
/** Roll, pitch, yaw as in URDF: about the fixed x, then y, then z axis. */
export const fromRPY = ([r, p, y]) => qmul(qaxis([0, 0, 1], y), qmul(qaxis([0, 1, 0], p), qaxis([1, 0, 0], r)));
export const toRPY = ([w, x, y, z]) => [Math.atan2(2 * (w * x + y * z), 1 - 2 * (x * x + y * y)), Math.asin(Math.max(-1, Math.min(1, 2 * (w * y - z * x)))), Math.atan2(2 * (w * z + x * y), 1 - 2 * (y * y + z * z))];
/** The rotation that takes z to the unit vector v. */
export const zTo = v => v[2] < -0.999999 ? [0, 1, 0, 0] : (q => { const l = Math.hypot(...q); return q.map(x => x / l); })([1 + v[2], -v[1], v[0], 0]);

const I = [1, 0, 0, 0], O = [0, 0, 0];
const compose = (a, b) => ({ p: add(a.p, qrot(a.q, b.p)), q: qmul(a.q, b.q) });
const inverse = a => { const q = conj(a.q); return { p: qrot(q, a.p).map(x => -x), q }; };
/** The motion of a joint at position v, in the child body's frame. */
const turn = (j, v) => j.type === "slide" ? { p: unitVec(j.axis).map(x => x * v), q: I } : (q => ({ p: add(j.anchor, qrot(q, j.anchor), -1), q }))(qaxis(j.axis, v));

// ---------- a scene as it comes from a run ----------
// A run's files are not trusted: an imported model or a broken solver may give
// anything. What cannot be drawn is left out and said so, never invented.
const MOST = { frames: 200000, bodies: 4000, geoms: 20000, joints: 4000, triangles: 2e6, label: 200, pixels: 4e6, items: 2000 };
const far = 1e7, TYPES = ["box", "sphere", "capsule", "cylinder", "ellipsoid", "plane", "mesh"], JOINTS = ["hinge", "slide", "ball", "free"];
const array = v => Array.isArray(v) ? v : [], real = x => typeof x === "number" && isFinite(x) && Math.abs(x) <= far, text = v => typeof v === "string" ? v.slice(0, MOST.label) : typeof v === "number" ? String(v) : "";

function clean(scene) {
  const notes = [], say = s => { if (!notes.includes(s)) notes.push(s); };
  let holes = 0;
  /** Numbers for drawing: a hole is drawn as 0 and counted. */
  const nums = (v, size) => { v = array(v); if (v.every(real) && (!size || v.length % size === 0)) return v; holes += v.filter(x => !real(x)).length; v = v.map(x => real(x) ? x : 0); if (size) v.length -= v.length % size; return v; };
  const exactly = (v, n, or) => { const a = nums(v); return a.length >= n ? a.slice(0, n) : or; };
  const rgba = v => { const a = array(v); return a.length >= 3 && a.slice(0, 4).every(real) ? [...a, 1].slice(0, 4).map(x => Math.max(0, Math.min(1, x))) : null; };
  const some = (v, n, what) => { v = array(v); if (v.length > n) { say(`Only the first ${n} of ${v.length} ${what} are shown.`); v = v.slice(0, n); } return v.filter(x => x && typeof x === "object"); };
  let time = [];
  for (const t of array(scene?.time)) { if (!real(t) || time.length && t <= time.at(-1)) { say("The times are not in order; the recording is shown up to there."); break; } if (time.push(t) === MOST.frames) { say(`Only the first ${MOST.frames} moments are shown.`); break; } }
  if (!time.length) time = [0];
  const N = time.length;
  let geoms = 0, triangles = 0;
  const shape = g => {
    if (!TYPES.includes(g.type)) { say("Some shapes are of a kind this page cannot draw."); return null; }
    if (++geoms > MOST.geoms) { say(`Only the first ${MOST.geoms} shapes are drawn.`); return null; }
    const out = { type: g.type, size: nums(g.size).map(Math.abs), pos: exactly(g.pos, 3, [0, 0, 0]), quat: turnOf(exactly(g.quat, 4, [1, 0, 0, 0])), rgba: rgba(g.rgba), role: ["visual", "collision", "both"].includes(g.role) ? g.role : "both" };
    if (g.type !== "mesh") { if (!out.size.length && g.type !== "plane") { say("Some shapes have no size and are not drawn."); return null; } return out; }
    const positions = nums(g.mesh?.positions, 3), t = array(g.mesh?.triangles), n = positions.length / 3;
    if (!t.length || t.length % 3 || !t.every(i => Number.isInteger(i) && i >= 0 && i < n)) { say("A mesh is damaged and is not drawn."); return null; }
    if ((triangles += t.length / 3) > MOST.triangles) { say(`Meshes beyond ${MOST.triangles} triangles are not drawn.`); return null; }
    return { ...out, mesh: { positions, triangles: t } };
  };
  const seen = new Map(), once = name => { const n = seen.get(name) || 0; seen.set(name, n + 1); return n ? `${name} (${n + 1})` : name; };
  const bodies = some(scene?.bodies, MOST.bodies, "bodies").map((b, i) => {
    let pos = nums(b.pos, 3), quat = nums(b.quat, 4);
    if (!pos.length) pos = O; if (!quat.length) quat = I;
    if (!areTurns(quat)) quat = unitTurns(quat);
    return { name: once(text(b.name) || `body ${i}`), parent: text(b.parent), mass: real(b.mass) ? b.mass : null, inertia: array(b.inertia).every(real) ? array(b.inertia).slice(0, 6) : [], com: exactly(b.com, 3, null),
      info: b.info && typeof b.info === "object" ? Object.fromEntries(Object.entries(b.info).slice(0, 20).map(([k, v]) => [text(k), text(v)])) : {}, pos, quat, geoms: array(b.geoms).filter(x => x && typeof x === "object").map(shape).filter(Boolean) };
  });
  const names = new Map(), joints = some(scene?.joints, MOST.joints, "joints").filter(j => JOINTS.includes(j.type)).map((j, i) => {
    const axis = exactly(j.axis, 3, [0, 0, 1]), r = array(j.range), name = text(j.name) || `joint ${i}`, n = names.get(name) || 0;
    names.set(name, n + 1);
    // A missing reading stays missing here; only the picture needs a number.
    const reading = v => array(v).slice(0, N).map(x => typeof x === "number" && isFinite(x) ? x : null);
    return { name: n ? `${name} (${n + 1})` : name, type: j.type, body: text(j.body), anchor: exactly(j.anchor, 3, [0, 0, 0]), axis: Math.hypot(...axis) > 1e-9 ? axis : [0, 0, 1], range: r.length === 2 && r.every(real) && r[0] < r[1] ? r : null, q: reading(j.q), force: reading(j.force), limit: real(j.limit) && j.limit > 0 ? j.limit : null };
  });
  /** index of flat rows per frame: increasing whole numbers that stay inside. */
  const rows = (index, count, what) => { const a = array(index); if (a.length >= 2 && a.every((x, i) => Number.isInteger(x) && x >= (i ? a[i - 1] : 0) && x <= count)) return a; if (a.length) say(`The ${what} are damaged and are not shown.`); return null; };
  const c = scene?.contacts, points = nums(c?.points, 6), ci = c && rows(c.index, points.length / 6, "contact forces");
  const rays = some(scene?.rays, 200, "sensors with rays").map(r => { const segments = nums(r.segments, 6), index = rows(r.index, segments.length / 6, "sensor rays"); return index && { name: text(r.name), index, segments, hit: array(r.hit) }; }).filter(Boolean);
  const markers = some(scene?.markers, MOST.items, "markers").map(x => ({ name: text(x.name), pos: exactly(x.pos, 3, null), radius: real(x.radius) && x.radius > 0 ? x.radius : 0, rgba: rgba(x.rgba) })).filter(x => x.pos);
  const paths = some(scene?.paths, MOST.items, "paths").map(x => ({ name: text(x.name), points: nums(x.points, 3), rgba: rgba(x.rgba) }));
  const images = some(scene?.images, 16, "cameras").filter(x => { const ok = Number.isInteger(x.width) && Number.isInteger(x.height) && x.width > 0 && x.height > 0 && x.width * x.height <= MOST.pixels && array(x.data).length > 0 && array(x.times).length === x.data.length && x.times.every(real) && x.data.every(d => Array.isArray(d) && d.length === x.width * x.height); if (!ok) say("A camera's pictures are damaged and are not shown."); return ok; })
    .map(x => ({ name: text(x.name), width: x.width, height: x.height, times: x.times, data: x.data, min: real(x.min) ? x.min : null, max: real(x.max) ? x.max : null, unit: text(x.unit) }));
  if (bodies.some(b => b.pos.length > 3 && b.pos.length !== N * 3 || b.quat.length > 4 && b.quat.length !== N * 4)) say("Some bodies have fewer positions than there are times; they stay where the recording ends.");
  if (holes) say(`${holes} ${holes === 1 ? "value is not a usable number and is" : "values are not usable numbers and are"} drawn as 0.`);
  return { time, bodies, joints, contacts: ci && points.length ? { index: ci, points } : null, rays, markers, paths, images, notes };
}
const turnOf = q => { const l = Math.hypot(...q); return l > 1e-9 ? q.map(x => x / l) : I; };
const areTurns = q => { for (let i = 0; i < q.length; i += 4) if (Math.abs(q[i] * q[i] + q[i + 1] * q[i + 1] + q[i + 2] * q[i + 2] + q[i + 3] * q[i + 3] - 1) > 1e-3) return false; return true; };
const unitTurns = q => { const out = []; for (let i = 0; i < q.length; i += 4) out.push(...turnOf(q.slice(i, i + 4))); return out; };

// ---------- motion ----------
/** A recorded scene with quick access to its poses. */
export class Motion {
  constructor(raw) {
    const scene = this.scene = clean(raw);
    this.notes = scene.notes;
    this.time = scene.time;
    this.end = this.time.at(-1);
    this.bodies = scene.bodies.map((b, i) => ({ ...b, i }));
    this.index = new Map(this.bodies.map(b => [b.name, b.i]));
    this.joints = scene.joints.map(j => ({ ...j, bi: this.index.get(j.body) ?? -1 }));
    for (const b of this.bodies) { b.pi = this.index.get(b.parent) ?? -1; b.joints = []; }
    for (const j of this.joints) if (j.bi >= 0) this.bodies[j.bi].joints.push(j);
    // Parents first. A body that is its own ancestor gets no parent.
    this.order = [];
    const done = new Uint8Array(this.bodies.length);
    for (const b of this.bodies) {
      const way = [];
      for (let i = b.i; i >= 0 && !done[i]; i = this.bodies[i].pi) { done[i] = 1; way.push(i); }
      const top = this.bodies[way.at(-1)];
      if (top && top.pi >= 0 && way.includes(top.pi)) top.pi = -1;
      this.order.push(...way.reverse());
    }
  }
  get still() { return this.time.length < 2; }
  /** Index of the last sample at or before t, and how far to the next. */
  at(t) {
    const T = this.time;
    let lo = 0, hi = T.length - 1;
    if (t >= T[hi]) return { k: hi, f: 0 };
    while (hi - lo > 1) { const m = (lo + hi) >> 1; T[m] <= t ? lo = m : hi = m; }
    return { k: lo, f: Math.max(0, (t - T[lo]) / (T[hi] - T[lo] || 1)) };
  }
  pose(b, k, f = 0) {
    const a = Math.min(k, b.pos.length / 3 - 1), c = Math.min(k, b.quat.length / 4 - 1), p = b.pos.slice(a * 3, a * 3 + 3), q = b.quat.slice(c * 4, c * 4 + 4);
    if (!f) return { p, q };
    const a1 = Math.min(a + 1, b.pos.length / 3 - 1), c1 = Math.min(c + 1, b.quat.length / 4 - 1);
    const n = b.quat.slice(c1 * 4, c1 * 4 + 4), s = q.reduce((t, x, i) => t + x * n[i], 0) < 0 ? -f : f, m = q.map((x, i) => x * (1 - f) + n[i] * s), l = Math.hypot(...m) || 1;
    return { p: p.map((x, i) => x + (b.pos[a1 * 3 + i] - x) * f), q: m.map(x => x / l) };
  }
  poses(k, f) { return this.bodies.map(b => this.pose(b, k, f)); }
  /** Where a joint stands in sample k: null when it was not recorded. */
  value(j, k) { return j.q.length ? j.q[Math.min(k, j.q.length - 1)] : null; }
  q(j, k) { return this.value(j, k) ?? 0; }
  force(j, k) { return j.force.length ? j.force[Math.min(k, j.force.length - 1)] : null; }

  /**
   * Poses with joints and free bodies moved by hand, from sample k on.
   * joints: {name: position}, bodies: {name: {p, q}}. Several joints of one
   * body act in their listed order, as in MuJoCo.
   */
  moved(k, joints = {}, bodies = {}) {
    const was = this.poses(k), out = [], chain = (b, pos) => b.joints.filter(j => j.type === "hinge" || j.type === "slide").reduce((t, j) => compose(t, turn(j, pos(j))), { p: O, q: I });
    for (const i of this.order) {
      const b = this.bodies[i], own = b.joints.some(j => Object.hasOwn(joints, j.name));
      if (Object.hasOwn(bodies, b.name)) out[i] = bodies[b.name];
      // Carried along only if something before it moved.
      else if (!own && (b.pi < 0 || out[b.pi] === was[b.pi] || b.joints.some(j => j.type === "free"))) out[i] = was[i];
      else {
        const none = { p: O, q: I }, parent = b.pi < 0 ? none : out[b.pi], before = b.pi < 0 ? none : was[b.pi];
        const base = compose(compose(inverse(before), was[i]), inverse(chain(b, j => this.q(j, k))));
        out[i] = compose(compose(parent, base), chain(b, j => Object.hasOwn(joints, j.name) ? joints[j.name] : this.q(j, k)));
      }
    }
    return out;
  }
  /** Contacts of sample k: {p, f, n} with n the size of the force. */
  contacts(k) {
    const c = this.scene.contacts, out = [];
    if (!c?.index) return out;
    for (let i = c.index[k] ?? 0; i < (c.index[k + 1] ?? 0); i++) { const v = c.points.slice(i * 6, i * 6 + 6), f = v.slice(3); out.push({ p: v.slice(0, 3), f, n: Math.hypot(...f) }); }
    return out;
  }
  image(im, t) { let i = 0; while (i + 1 < im.times.length && im.times[i + 1] <= t + 1e-9) i++; return i; }
}

// ---------- signals ----------
const jointUnit = j => j.type === "slide" ? "m" : "rad", forceUnit = j => j.type === "slide" ? "N" : "N*m";
/** What a recorded scene can plot over time: {key, title, label, unit, n: how many curves, series(): [[name, values]]}. */
export function signals(m) {
  if (m.still) return [];
  const out = [], N = m.time.length, places = b => { if (b.pos.length === N * 3) out.push({ key: "b" + b.name, title: `${b.name}: position`, label: "position", unit: "m", n: 3, series: () => ["x", "y", "z"].map((a, i) => [a, m.time.map((_, k) => b.pos[k * 3 + i])]) }); };
  // Of a vehicle one wants to see first where it goes; of an arm, its joints.
  const loose = b => b.joints.some(j => j.type === "free"), fixed = m.joints.some(j => { if (j.type === "free" || j.bi < 0) return false; for (let i = j.bi; i >= 0; i = m.bodies[i].pi) if (loose(m.bodies[i])) return false; return true; }), first = fixed ? [] : m.bodies.filter(loose);
  first.forEach(places);
  const J = m.joints.filter(j => j.type === "hinge" || j.type === "slide"), has = (j, f) => j[f].length === N;
  const group = (key, field, unitOf, titles) => { for (const u of new Set(J.map(unitOf))) { const s = J.filter(j => unitOf(j) === u && has(j, field)), [title, label] = titles[u]; if (s.length) out.push({ key: key + u, title, label, unit: u, n: s.length, series: () => s.map(j => [j.name, j[field]]) }); } };
  group("q", "q", jointUnit, { rad: ["Joint positions", "position"], m: ["Joint positions, sliding", "position"] });
  group("f", "force", forceUnit, { "N*m": ["Actuator torques", "torque"], N: ["Actuator forces, sliding", "force"] });
  for (const b of m.bodies) if (!first.includes(b)) places(b);
  if (m.scene.contacts) out.push({ key: "contact", title: "Sum of contact forces", label: "force", unit: "N", n: 1, series: () => [["sum of magnitudes", m.time.map((_, k) => m.contacts(k).reduce((s, c) => s + c.n, 0))]] });
  return out;
}

// ---------- curves ----------
/**
 * A flat x, y, z curve without the points that lie nearer than `within` to a
 * straight line between kept ones (Douglas and Peucker). A recorded path has
 * far more points than a picture can show.
 */
export function slim(p, within) {
  const n = p.length / 3, keep = new Uint8Array(n), stack = [[0, n - 1]], at = [];
  if (n) keep[0] = keep[n - 1] = 1;
  while (stack.length) {
    const [a, b] = stack.pop(), d = [0, 1, 2].map(k => p[b * 3 + k] - p[a * 3 + k]), l = dot(d, d);
    let worst = within * within, w = 0;
    for (let i = a + 1; i < b; i++) {
      const e = [p[i * 3] - p[a * 3], p[i * 3 + 1] - p[a * 3 + 1], p[i * 3 + 2] - p[a * 3 + 2]], s = l > 0 ? Math.max(0, Math.min(1, dot(e, d) / l)) : 0, x = e[0] - s * d[0], y = e[1] - s * d[1], z = e[2] - s * d[2], q = x * x + y * y + z * z;
      if (q > worst) { worst = q; w = i; }
    }
    if (w) { keep[w] = 1; stack.push([a, w], [w, b]); }
  }
  for (let i = 0; i < n; i++) if (keep[i]) at.push(i);
  const points = new Float32Array(at.length * 3);
  at.forEach((i, j) => { for (let k = 0; k < 3; k++) points[j * 3 + k] = p[i * 3 + k]; });
  /** How many whole segments lie before sample k. */
  const upto = k => { let lo = 0, hi = at.length - 1; while (lo < hi) { const m = (lo + hi + 1) >> 1; at[m] <= k ? lo = m : hi = m - 1; } return lo; };
  return { points, at, upto };
}

// ---------- shapes ----------
/** Distance from a point (in the geom's frame) to the surface of a primitive; null when unknown. */
function gap(g, p) {
  const [a = 0, b = 0, c = 0] = g.size || [], out = d => Math.hypot(...d.map(x => Math.max(0, x))) + Math.min(0, Math.max(...d));
  switch (g.type) {
    case "sphere": return Math.hypot(...p) - a;
    case "box": return out([Math.abs(p[0]) - a, Math.abs(p[1]) - b, Math.abs(p[2]) - c]);
    case "capsule": return Math.hypot(p[0], p[1], p[2] - Math.max(-b, Math.min(b, p[2]))) - a;
    case "cylinder": return out([Math.hypot(p[0], p[1]) - a, Math.abs(p[2]) - b]);
    case "ellipsoid": return (Math.hypot(p[0] / a, p[1] / b, p[2] / c) - 1) * Math.min(a, b, c);
    case "plane": return p[2];
  }
  return null;
}
/** Contacts that lie on a body's shapes. The record does not name the bodies, so this goes by position. */
export function touching(body, pose, contacts, reach) {
  const shapes = (body.geoms || []).filter(g => g.type !== "mesh");
  if (!shapes.length) return null;
  return contacts.filter(c => { const local = qrot(conj(pose.q), add(c.p, pose.p, -1)); return shapes.some(g => Math.abs(gap(g, qrot(conj(g.quat), add(local, g.pos, -1)))) < reach); });
}
export const radius = g => {
  const [a = 0, b = 0, c = 0] = g.size || [];
  if (g.type === "mesh") { let r = 0; const P = g.mesh?.positions || []; for (let i = 0; i < P.length; i += 3) r = Math.max(r, Math.hypot(P[i], P[i + 1], P[i + 2])); return r; }
  return { sphere: a, box: Math.hypot(a, b, c), capsule: a + b, cylinder: Math.hypot(a, b), ellipsoid: Math.max(a, b, c), plane: 0 }[g.type] ?? 0;
};
/** Half the size of a shape along each world axis, and its middle, when its body has the pose w. */
export function bounds(g, w) {
  const q = qmul(w.q, g.quat), [a = 0, b = 0, c = 0] = g.size, ax = [qrot(q, [1, 0, 0]), qrot(q, [0, 1, 0]), qrot(q, [0, 0, 1])];
  let mid = [0, 0, 0], half = { box: [a, b, c], ellipsoid: [a, b, c], sphere: [a, a, a], capsule: [0, 0, b], cylinder: [0, 0, b] }[g.type] || [0, 0, 0], e;
  if (g.type === "mesh") {
    const lo = [Infinity, Infinity, Infinity], hi = [-Infinity, -Infinity, -Infinity], P = g.mesh.positions;
    for (let i = 0; i < P.length; i++) { lo[i % 3] = Math.min(lo[i % 3], P[i]); hi[i % 3] = Math.max(hi[i % 3], P[i]); }
    mid = lo.map((x, i) => (x + hi[i]) / 2); half = lo.map((x, i) => (hi[i] - x) / 2);
  }
  if (g.type === "sphere") e = [a, a, a];
  else if (g.type === "ellipsoid") e = [0, 1, 2].map(i => Math.hypot(ax[0][i] * a, ax[1][i] * b, ax[2][i] * c));
  else e = [0, 1, 2].map(i => Math.abs(ax[0][i]) * half[0] + Math.abs(ax[1][i]) * half[1] + Math.abs(ax[2][i]) * half[2] + (g.type === "capsule" ? a : g.type === "cylinder" ? a * Math.sqrt(Math.max(0, 1 - ax[2][i] ** 2)) : 0));
  return { mid: add(add(w.p, qrot(w.q, g.pos)), qrot(q, mid)), half: e };
}
