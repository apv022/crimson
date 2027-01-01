// Experiment files (docs/LAB.md) from the page: read, change the start pose,
// start operations on them, and find a run's 3-D scene.

import { action } from "./api.js";
import { setMember } from "./views/scene-data.js";

export const LAB_OPS = ["model.inspect", "experiment.check", "robot.simulate", "robot.simulate-code"];
export const isExperiment = path => /^experiments\/.*\.json$/i.test(path);
export const isModel = path => /\.(urdf|sdf|mjcf)$/i.test(path) || /^models\/.*\.xml$/i.test(path);

/** {path, text, data} of an experiment, or an error that says what is wrong with the file. */
export async function readExperiment(project, path, options) {
  const f = await action("read_file", { project, path }, options);
  let data;
  try { data = JSON.parse(f.text); } catch (e) { throw new Error(`${path} is not valid JSON: ${e.message}`); }
  if (data?.format !== "crimson-experiment/1") throw new Error(`${path} is not a crimson-experiment/1 file.`);
  return { path, text: f.text, data };
}
/** An experiment with its own Python controller runs user code, which is a separate operation. */
export const simulator = data => data.control?.type === "python" ? "robot.simulate-code" : "robot.simulate";

export const start = (project, operation, params, title) => action("run", { project, operation, params, title });
export async function simulate(project, path, params = {}) {
  const { data } = await readExperiment(project, path);
  return start(project, simulator(data), { ...params, experiment: path }, data.title || path);
}

/** Write joint positions and free-body poses into the file's "initial"; what it had for others stays. */
export async function saveStart(project, path, { joints, bodies }) {
  const { text, data } = await readExperiment(project, path), old = data.initial || {}, next = { ...old };
  if (Object.keys(joints).length) next.joints = { ...old.joints, ...joints };
  if (Object.keys(bodies).length) next.bodies = { ...old.bodies, ...bodies };
  await action("write_file", { project, path, text: setMember(text, "initial", next) });
}

/** The record and the first 3-D scene of a run; scene is null when it has none. */
export async function loadScene(project, run, options) {
  const rec = await action("get_run", { project, run }, options), ref = (rec.views || []).find(v => v.type === "scene");
  return { rec, view: ref ? await action("view", { project, run, index: ref.index, max_points: 0 }, options) : null };
}
