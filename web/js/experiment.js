// Experiment files (docs/LAB.md) from the page: read and write them, turn a
// pose into changes of the file, start operations on them, and find the runs
// and the 3-D scene that belong to one.

import { action } from "./api.js";
import { getAt } from "./jsonedit.js";
import { sortedRuns } from "./store.js";
import { DEG, fromRPY, toRPY } from "./views/scene-data.js";

export const LAB_OPS = ["model.inspect", "experiment.check", "robot.simulate", "robot.simulate-code"];
export const isExperiment = path => /^experiments\/.*\.json$/i.test(path);
export const isModel = path => /\.(urdf|sdf|mjcf)$/i.test(path) || /^models\/.*\.xml$/i.test(path);

/** {path, text, sha256, data} of an experiment, or an error that says what is wrong with the file. */
export async function readExperiment(project, path, options) {
  const f = await action("read_file", { project, path }, options);
  let data;
  try { data = JSON.parse(f.text); } catch (e) { throw new Error(`${path} is not valid JSON: ${e.message}`); }
  if (data?.format !== "crimson-experiment/1") throw new Error(`${path} is not a crimson-experiment/1 file.`);
  return { path, text: f.text, sha256: f.sha256, data };
}
/** An experiment with its own Python controller runs user code, which is a separate operation. */
export const simulator = data => data.control?.type === "python" ? "robot.simulate-code" : "robot.simulate";

export const start = (project, operation, params, title) => action("run", { project, operation, params, title });
export async function simulate(project, path, params = {}) {
  const { data } = await readExperiment(project, path);
  return start(project, simulator(data), { ...params, experiment: path }, data.title || path);
}

// ---------- quantities ----------
const SCALE = { angle: { rad: 1, mrad: 1e-3, deg: 1 / DEG, "°": 1 / DEG, rev: 2 * Math.PI }, length: { m: 1, cm: 1e-2, mm: 1e-3, km: 1e3, um: 1e-6, in: 0.0254, ft: 0.3048 } };
/** "30 deg" in rad, "4 cm" in m; null for an equation or a unit this page does not know. */
export function plain(v, kind) {
  if (typeof v === "number") return isFinite(v) ? v : null;
  const p = /^\s*([-+]?(?:\d+\.?\d*|\.\d+)(?:e[-+]?\d+)?)\s*(\S*)\s*$/i.exec(typeof v === "string" ? v : "");
  return !p ? null : !p[2] ? +p[1] : Object.hasOwn(SCALE[kind], p[2]) ? +p[1] * SCALE[kind][p[2]] : null;
}
const tidy = (v, d) => +v.toFixed(d);

/** The start pose that the file states, as far as it is given in plain numbers: {joints, bodies}. m: the scene's Motion. */
export function statedPose(data, m) {
  const joints = {}, bodies = {}, initial = data.initial || {};
  for (const j of m.joints) { if (j.type !== "hinge" && j.type !== "slide") continue; const v = getAt(initial, ["joints", j.name]), q = v === undefined ? null : plain(v, j.type === "slide" ? "length" : "angle"); if (q != null) joints[j.name] = q; }
  const pose = (name, at) => {
    const i = m.index.get(name);
    if (i == null || !at || typeof at !== "object") return;
    const list = (v, kind) => Array.isArray(v) && v.length === 3 ? v.map(x => plain(x, kind)) : null, p = list(at.pos, "length"), r = list(at.rpy, "angle"), was = bodies[name] || m.pose(m.bodies[i], 0);
    bodies[name] = { p: p && !p.includes(null) ? p : [...was.p], q: r && !r.includes(null) ? fromRPY(r) : [...was.q] };
  };
  for (const o of Array.isArray(data.world?.objects) ? data.world.objects : []) if (typeof o?.name === "string") pose(o.name, o);
  for (const [name, at] of Object.entries(initial.bodies || {})) pose(name, at);
  return { joints, bodies };
}
/** Where a pose goes in the file: [[path, value]] for everything that differs from the pose `was`. */
export function poseEdits(data, m, pose, was) {
  const out = [], objects = new Set((data.world?.objects || []).map?.(o => o?.name) || []);
  for (const [name, v] of Object.entries(pose.joints)) { const old = was.joints[name]; if (old == null || Math.abs(old - v) > 1e-9) out.push([["initial", "joints", name], m.joints.find(j => j.name === name)?.type === "slide" ? `${tidy(v, 6)} m` : `${tidy(v * DEG, 4)} deg`]); }
  for (const [name, w] of Object.entries(pose.bodies)) {
    const old = was.bodies[name] || m.pose(m.bodies[m.index.get(name)], 0), far = (a, b) => a.some((x, i) => Math.abs(x - b[i]) > 1e-9), turn = toRPY(w.q).map(x => tidy(x, 8) + 0);
    // The start given under "initial" wins over the object's own place.
    const at = objects.has(name) && !getAt(data, ["initial", "bodies", name]) ? ["world", "objects", { name }] : ["initial", "bodies", name];
    if (far(w.p, old.p) || at[0] === "initial" && !getAt(data, at)) out.push([[...at, "pos"], Array.from(w.p, x => tidy(x, 6) + 0)]);
    if (far(w.q, old.q)) out.push([[...at, "rpy"], turn]);
  }
  return out;
}

// ---------- runs ----------
const records = new Map(); // finished runs do not change
export async function record(project, id, options) {
  if (records.has(id)) return records.get(id);
  const r = await action("get_run", { project, run: id }, options);
  if (r.finished) { records.set(id, r); if (records.size > 60) records.delete(records.keys().next().value); }
  return r;
}
/** The newest runs of an experiment, newest first, with their records. */
export async function runsOf(project, path, options, most = 30) {
  const out = [];
  for (const s of sortedRuns().filter(s => LAB_OPS.includes(s.operation) && !s.kind && !s.parent).slice(0, most)) {
    const r = await record(project, s.id, options).catch(e => { if (e.name === "AbortError") throw e; return null; });
    if (r && (r.params?.experiment || r.resolved?.experiment) === path) out.push(r);
  }
  return out;
}
/** Whether a run took the experiment as the file states it, without values changed for that run alone. */
export const asWritten = r => !(r.params?.overrides?.length) && ["duration", "timestep", "seed"].every(k => r.params?.[k] == null);

/** The record and the first 3-D scene of a run; view is null when it has none. */
export async function loadScene(project, run, options) {
  const rec = await action("get_run", { project, run }, options), ref = (rec.views || []).find(v => v.type === "scene");
  return { rec, view: ref ? await action("view", { project, run, index: ref.index, max_points: 0 }, options) : null };
}
