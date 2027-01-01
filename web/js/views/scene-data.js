// The numbers behind the 3-D scene: rotations, poses at a time, forward
// kinematics, signals to plot, and writing a start pose into an experiment.
// No drawing here. Quaternions are w, x, y, z; lengths in metres, z up.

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

// ---------- motion ----------
const list = (v, or) => v?.length ? Array.from(v, x => x ?? 0) : or;
/** A recorded scene with quick access to its poses. */
export class Motion {
  constructor(scene) {
    this.scene = scene;
    this.time = list(scene.time, [0]);
    this.end = this.time.at(-1);
    this.bodies = (scene.bodies || []).map((b, i) => ({ ...b, i, pos: list(b.pos, O), quat: list(b.quat, I) }));
    this.index = new Map(this.bodies.map(b => [b.name, b.i]));
    this.joints = (scene.joints || []).map(j => ({ ...j, anchor: list(j.anchor, O), axis: list(j.axis, [0, 0, 1]), bi: this.index.get(j.body) ?? -1 }));
    for (const b of this.bodies) { b.pi = this.index.get(b.parent) ?? -1; b.joints = this.joints.filter(j => j.bi === b.i); }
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
  q(j, k) { return j.q?.length ? j.q[Math.min(k, j.q.length - 1)] ?? 0 : 0; }
  force(j, k) { return j.force?.length ? j.force[Math.min(k, j.force.length - 1)] : null; }

  /**
   * Poses with joints and free bodies moved by hand, from sample k on.
   * joints: {name: position}, bodies: {name: {p, q}}. Several joints of one
   * body act in their listed order, as in MuJoCo.
   */
  moved(k, joints = {}, bodies = {}) {
    const was = this.poses(k), out = [], chain = (b, pos) => b.joints.filter(j => j.type === "hinge" || j.type === "slide").reduce((t, j) => compose(t, turn(j, pos(j))), { p: O, q: I });
    const place = b => {
      if (out[b.i]) return out[b.i];
      if (bodies[b.name]) return out[b.i] = bodies[b.name];
      if (b.pi < 0 && !b.joints.some(j => j.name in joints)) return out[b.i] = was[b.i];
      const parent = b.pi < 0 ? { p: O, q: I } : place(this.bodies[b.pi]), before = b.pi < 0 ? { p: O, q: I } : was[b.pi];
      const base = compose(compose(inverse(before), was[b.i]), inverse(chain(b, j => this.q(j, k))));
      return out[b.i] = compose(compose(parent, base), chain(b, j => joints[j.name] ?? this.q(j, k)));
    };
    this.bodies.forEach(place);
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
/** What a recorded scene can plot over time: {key, title, label, unit, series: [[name, values]]}. */
export function signals(m) {
  if (m.still) return [];
  const out = [], J = m.joints.filter(j => j.type === "hinge" || j.type === "slide"), has = (j, f) => j[f]?.length === m.time.length;
  const group = (key, title, label, field, unitOf) => { for (const u of new Set(J.map(unitOf))) { const s = J.filter(j => unitOf(j) === u && has(j, field)); if (s.length) out.push({ key: key + u, title: `${title}${u === "m" || u === "N" ? ", sliding" : ""}`, label, unit: u, series: s.map(j => [j.name, j[field]]) }); } };
  group("q", "Joint positions", "position", "q", jointUnit);
  group("f", "Actuator forces", "force", "force", forceUnit);
  if (m.scene.contacts?.index) out.push({ key: "contact", title: "Sum of contact forces", label: "force", unit: "N", series: [["sum of magnitudes", m.time.map((_, k) => m.contacts(k).reduce((s, c) => s + c.n, 0))]] });
  const xyz = b => ["x", "y", "z"].map((a, i) => [a, m.time.map((_, k) => b.pos[k * 3 + i])]);
  for (const b of m.bodies) if (b.pos.length === m.time.length * 3) out.push({ key: "b" + b.name, title: `${b.name}: position`, label: "position", unit: "m", series: xyz(b) });
  if (J.length > 1) for (const j of J) for (const [f, title, u] of [["q", "position", jointUnit(j)], ["force", "actuator force", forceUnit(j)]]) if (has(j, f)) out.push({ key: f + "." + j.name, title: `${j.name}: ${title}`, label: title, unit: u, series: [[j.name, j[f]]] });
  return out;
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
  return contacts.filter(c => { const local = qrot(conj(pose.q), add(c.p, pose.p, -1)); return shapes.some(g => Math.abs(gap(g, qrot(conj(list(g.quat, I)), add(local, list(g.pos, O), -1)))) < reach); });
}
export const radius = g => {
  const [a = 0, b = 0, c = 0] = g.size || [];
  if (g.type === "mesh") { let r = 0; const P = g.mesh?.positions || []; for (let i = 0; i < P.length; i += 3) r = Math.max(r, Math.hypot(P[i], P[i + 1], P[i + 2])); return r; }
  return { sphere: a, box: Math.hypot(a, b, c), capsule: a + b, cylinder: Math.hypot(a, b), ellipsoid: Math.max(a, b, c), plane: 0 }[g.type] ?? 0;
};

// ---------- experiment files ----------
/** Put value under a top-level key of a JSON object's text, leaving every other character as it is. */
export function setMember(text, key, value) {
  JSON.parse(text);
  const body = JSON.stringify(value, null, 2).replace(/\[[\s\d.,eE+-]*\]/g, a => JSON.stringify(JSON.parse(a)).replace(/,/g, ", ")).replace(/\n/g, "\n  ");
  let i = text.indexOf("{") + 1, last = i - 1, any = false;
  const space = () => { while (/[\s,]/.test(text[i])) i++; };
  const string = () => { i++; while (text[i] !== '"') i += text[i] === "\\" ? 2 : 1; i++; };
  const skip = () => { // one value
    if (text[i] === '"') return string();
    if (!/[[{]/.test(text[i])) { while (!/[\s,\]}]/.test(text[i])) i++; return; }
    let depth = 0;
    do { if (text[i] === '"') { string(); continue; } if (/[[{]/.test(text[i])) depth++; else if (/[\]}]/.test(text[i])) depth--; i++; } while (depth);
  };
  for (space(); text[i] !== "}"; space()) {
    const k = i;
    string();
    const name = JSON.parse(text.slice(k, i));
    while (/[\s:]/.test(text[i])) i++;
    const v = i;
    skip();
    any = true; last = i;
    if (name === key) return text.slice(0, v) + body + text.slice(i);
  }
  return any ? `${text.slice(0, last)},\n  ${JSON.stringify(key)}: ${body}${text.slice(last)}` : `{\n  ${JSON.stringify(key)}: ${body}\n}\n`;
}
