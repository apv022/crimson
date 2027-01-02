// What the page knows about the server, kept fresh by the event stream.
// Parts of the page subscribe with on(type, fn, signal).
//
// Types: conn, projects, project (overview), files, run (one summary),
// runs (whole list), log, telemetry, approvals, activity, reset.

import { action, follow, session } from "./api.js";
import { debounce, running } from "./dom.js";

export const state = {
  session: null, conn: "connecting", projects: [], examples: [], home: "",
  operations: [], kernels: [], approvals: [],
  id: "", project: null, projectError: null, tree: null, truncated: false,
  runs: new Map(), active: new Map(),
};

const bus = new EventTarget();
export function on(types, fn, signal) {
  for (const t of types.split(" ")) bus.addEventListener(t, e => fn(e.detail, t), { signal });
}
export const emit = (type, detail) => bus.dispatchEvent(new CustomEvent(type, { detail }));

let following = false, ready = null;
/** Settles once the operations and kernels are known. */
export const known = () => ready;
export async function start() {
  state.session = await session();
  if (!following) follow({
    onEvent: receive,
    onState: s => { if (state.conn !== s) { const was = state.conn; state.conn = s; emit("conn", s); if (s === "live" && was !== "connecting") refreshAll(); } },
    onPoll: () => refreshAll(true),
  });
  following = true;
  // The first look for solver tools can take seconds; the page need not wait.
  ready = loadOperations().catch(() => {});
  await Promise.all([loadProjects(), loadApprovals(), loadJobs()]);
}

export async function loadProjects() {
  const r = await action("projects");
  Object.assign(state, { projects: r.projects, examples: r.examples, home: r.home });
  emit("projects");
}
export async function loadOperations() {
  const r = await action("capabilities");
  state.operations = r.operations;
  state.kernels = r.kernels;
  emit("operations");
}
export async function loadApprovals() {
  state.approvals = await action("approvals", { status: "pending" });
  emit("approvals");
}
export async function loadJobs() {
  const list = await action("jobs");
  state.active = new Map((list || []).map(j => { const s = j.summary || j.run || j; return [s.id, { ...s, project: j.project || s.project }]; }));
  emit("jobs");
}

/** Make id the open project; loads its overview, runs and files. */
export async function openProject(id) {
  if (state.id === id && (state.project || state.projectError)) return state.project;
  Object.assign(state, { id, project: null, projectError: null, tree: null, runs: new Map() });
  emit("project");
  await loadProject();
  return state.project;
}
export async function loadProject() {
  const id = state.id;
  if (!id) return;
  try {
    const [p, runs, files] = await Promise.all([action("project", { project: id }), action("runs", { project: id, limit: 300 }), action("files", { project: id })]);
    if (state.id !== id) return;
    const names = new Set(state.projects.map(x => x.id));
    Object.assign(state, { project: p, projectError: null, tree: files.tree, truncated: files.truncated, runs: new Map(runs.map(r => [r.id, r])) });
    if (!names.has(p.id)) loadProjects().catch(() => {});
  } catch (e) {
    if (state.id !== id) return;
    if (state.project && e.code === "offline") return;
    state.projectError = e;
  }
  emit("project"); emit("runs"); emit("files");
}
const overviewSoon = debounce(async () => {
  const id = state.id;
  if (!id) return;
  try {
    const p = await action("project", { project: id });
    if (state.id === id) { state.project = p; emit("project"); }
  } catch { /* the next event tries again */ }
}, 400);
export const loadFiles = debounce(async () => {
  const id = state.id;
  if (!id) return;
  try {
    const f = await action("files", { project: id });
    if (state.id === id) { state.tree = f.tree; state.truncated = f.truncated; emit("files"); }
  } catch { /* the next event tries again */ }
}, 250);

function refreshAll(quiet) {
  const tasks = [loadApprovals(), loadJobs(), loadProject()];
  if (!quiet) tasks.push(loadProjects(), loadOperations());
  Promise.all(tasks).then(() => emit("reset"), () => {});
}

const WRITES = /^(write_file|delete_file|save_study|save_requirements|report|export|migrate|project_create|project_open|file_restore|git_)/;

function receive(e) {
  switch (e.type) {
    case "reset": return refreshAll();
    case "run": {
      const s = { ...e.data, project: e.project };
      if (running(s.status)) state.active.set(s.id, s); else state.active.delete(s.id);
      if (e.project === state.id) {
        const fresh = !state.runs.has(s.id);
        state.runs.set(s.id, s);
        if (fresh) emit("runs");
        if (!running(s.status)) { overviewSoon(); loadFiles(); }
      }
      emit("run", s);
      return emit("jobs");
    }
    case "log": return emit("log", { project: e.project, run: e.run, ...e.data });
    case "telemetry": return emit("telemetry", { project: e.project, run: e.run, ...e.data });
    case "approval": {
      const a = e.data;
      const known = state.approvals.some(x => x.id === a.id);
      state.approvals = state.approvals.filter(x => x.id !== a.id);
      if (a.status === "pending") state.approvals.unshift(a);
      emit("approvals", { approval: a, fresh: !known && a.status === "pending" });
      return;
    }
    case "packs": return emit("packs", e.data);
    case "activity":
      emit("activity", e.data);
      if (/^project_/.test(e.data.action || "")) loadProjects().catch(() => {});
      if (e.data.action === "delete_run" && e.project === state.id) loadProject();
      if (e.project === state.id && WRITES.test(e.data.action || "")) { loadFiles(); overviewSoon(); }
  }
}

export const sortedRuns = () => [...state.runs.values()].sort((a, b) => a.created < b.created ? 1 : a.created > b.created ? -1 : a.id < b.id ? 1 : -1);
export const operation = id => state.operations.find(o => o.id === id);
export const isOwner = () => state.session?.actor.kind === "person";

const forms = new Map();
/** The full description of an operation, with its form. */
export async function describe(id) {
  if (!forms.has(id)) forms.set(id, action("capability", { operation: id, form: true }).catch(e => { forms.delete(id); throw e; }));
  return forms.get(id);
}

/** Every file of the open project, flat. */
export function files(filter = () => true) {
  const out = [];
  const walk = n => { for (const c of n?.children || []) c.dir ? walk(c) : filter(c) && out.push(c); };
  walk(state.tree);
  return out;
}

// Small per-browser memory; storage may be blocked.
export const memory = {
  get(k, d) { try { const v = localStorage.getItem("crimson." + k); return v == null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { v == null ? localStorage.removeItem("crimson." + k) : localStorage.setItem("crimson." + k, JSON.stringify(v)); } catch { /* fine */ } },
};
