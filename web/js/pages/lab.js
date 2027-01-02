// The lab: a project's experiments and robot models, what to do with them,
// and the newest result beside them.

import { action } from "../api.js";
import { askText } from "../dialogs.js";
import { actor, button, empty, fill, h, icon, num, running, slug, time, toolNames, withUnit } from "../dom.js";
import { LAB_OPS, isExperiment, isModel, readExperiment, simulate, start } from "../experiment.js";
import { toast } from "../notify.js";
import { act, runHref, runPanel } from "../run.js";
import { runList } from "../runlist.js";
import { files, on, operation, sortedRuns, state } from "../store.js";

const quantity = v => typeof v === "number" ? withUnit(num(v), "s") : v;
const about = d => [d.model?.file?.split("/").pop(), d.control?.type && d.control.type !== "none" ? d.control.type.replace(/-/g, " ") : "no controller", d.sensors?.length && `${d.sensors.length} ${d.sensors.length === 1 ? "sensor" : "sensors"}`, d.simulation?.duration && quantity(d.simulation.duration)].filter(Boolean).join(", ");

export default function lab(ctx) {
  const path = ctx.route.args.join("/");
  if (path) return import("./experiment.js").then(m => m.default(ctx, path));
  const project = ctx.route.project, known = new Map(); // path -> {size, data | error}
  ctx.title("Lab");
  const warn = h("div"), experiments = h("ul.rows.lab-rows"), models = h("ul.rows.lab-rows"), results = h("section.study-results", { "aria-label": "Newest result" });
  const mine = s => LAB_OPS.includes(s.operation) && !s.parent;
  let shown = "", panel = null, want = "";
  const recent = runList({ signal: ctx.signal, limit: 8, filter: mine, current: () => shown, dense: true });

  const show = (id, tab = "") => {
    if (id === shown && !tab) return;
    panel?.abort(); panel = new AbortController(); ctx.signal.addEventListener("abort", () => panel.abort(), { once: true });
    shown = id;
    const s = state.runs.get(id);
    fill(results, h("header.results-head", h("h2.ui-truncate", s?.title || "Result"), s && [actor(s.actor), time(s.created)], h("span.grow"), h("a.ui-button", { href: runHref(project, id), data: { size: "sm", variant: "quiet" } }, icon("panel"), "Full record")), runPanel(project, id, { signal: panel.signal, compact: true, tab }).el);
    recent.draw();
  };
  const newest = () => sortedRuns().find(mine);
  const launch = async (b, work, tab) => {
    b.setAttribute("aria-busy", "true");
    try {
      const r = await work();
      state.runs.set(r.id, state.runs.get(r.id) || r);
      want = r.id; show(r.id, tab);
      if (matchMedia("(max-width: 900px)").matches) results.scrollIntoView({ block: "start" });
    } catch (e) { toast(e.message, { tone: "danger" }); }
    b.removeAttribute("aria-busy");
  };
  const does = id => !!operation(id);
  const run = (label, name, ic, work, tab, props = {}) => button(label, e => launch(e.currentTarget, work, tab), { icon: ic, "aria-label": `${label}: ${name}`, ...props });

  const draw = () => {
    const ops = state.operations.length > 0, sim = operation("robot.simulate"), lacks = sim?.missing?.length;
    fill(warn, lacks > 0 && h("div.alert", { data: { tone: "warn" } }, icon("warning"), h("div", h("p", `Simulating needs ${toolNames(sim.missing)}. Setting up, checking and inspecting work without it.`), h("a", { href: "#/tools" }, "How to install it"))));
    const ex = files(f => isExperiment(f.path)), mo = files(f => isModel(f.path) && !f.path.startsWith("runs/"));
    fill(experiments, ex.map(f => {
      const k = known.get(f.path), d = k?.data, name = d?.title || f.name;
      return h("li", h("div.row-text", h("b", h("a", { href: k?.error ? `#/p/${project}/file/${f.path}` : `#/p/${project}/lab/${f.path}` }, name)), h("span.muted.small", k?.error || (d ? about(d) : "…")), d?.description && h("span.muted.small.clamp", d.description)), !k?.error && h("div.row",
        h("a.ui-button", { href: `#/p/${project}/lab/${f.path}`, "aria-label": `Set up: ${name}`, data: { size: "sm" } }, icon("settings"), "Set up"),
        does("experiment.check") && run("Check", name, "check", () => start(project, "experiment.check", { experiment: f.path }, `Check: ${name}`), "", { title: "Says what the files determine, what is assumed and what is missing. Simulates nothing." }),
        sim && run("Simulate", name, "run", () => simulate(project, f.path), "", { disabled: lacks > 0 || null })));
    }), !ex.length && h("li.none", "An experiment links a model, a world, motors, sensors and a controller. Make one from a model below, or start a new project from the robot arm, mobile robot or quadcopter example."));
    fill(models, mo.map(f => h("li", h("div.row-text", h("b", h("a", { href: `#/p/${project}/file/${f.path}` }, f.name)), h("span.muted.small", f.path)), h("div.row",
      button("New experiment", () => create(f.path), { icon: "plus", quiet: true, "aria-label": `New experiment with ${f.name}` }),
      ops && does("model.inspect") && run("Inspect in 3-D", f.name, "mesh", () => start(project, "model.inspect", { file: f.path }, `Inspect: ${f.name}`), "scene")))),
      !mo.length && h("li.none", "No robot models yet. Add a URDF, SDF or MJCF file under models/."));
    for (const f of ex) if (known.get(f.path)?.size !== f.size) {
      known.set(f.path, { ...known.get(f.path), size: f.size });
      readExperiment(project, f.path, { signal: ctx.signal }).then(x => known.set(f.path, { size: f.size, data: x.data }), e => e.name !== "AbortError" && known.set(f.path, { size: f.size, error: e.message })).then(soon);
    }
  };
  let timer = 0;
  const soon = () => { clearTimeout(timer); timer = setTimeout(() => !ctx.signal.aborted && draw(), 30); };
  /** The smallest valid experiment; the check then says what is still open. */
  const create = async model => {
    const title = await askText({ title: "New experiment", label: "Title", value: `${model.split("/").pop().replace(/\.\w+$/, "").replace(/[-_]/g, " ")} drop test`, hint: `Uses ${model}, a ground and gravity, and no controller. Add motors, sensors and control in the file itself.`, ok: "Create" });
    if (!title) return;
    const path = `experiments/${slug(title)}.json`;
    try {
      await action("write_file", { project, path, create_only: true, text: JSON.stringify({ format: "crimson-experiment/1", title, model: { file: model }, world: { gravity: [0, 0, -9.80665], ground: { friction: 0.8 } }, control: { type: "none" }, simulation: { duration: "5 s", timestep: "1 ms", record_rate: "50 Hz", seed: 1 } }, null, 2) + "\n" });
      location.hash = `#/p/${project}/lab/${path}`;
    } catch (e) { toast(e.message, { tone: "danger" }); }
  };

  on("files operations", draw, ctx.signal);
  on("runs", () => { const n = newest(); if (n && n.id !== want) { want = n.id; show(n.id); } }, ctx.signal);
  ctx.el.append(h("div.page.study.lab", h("div.study-form", h("header.page-head.slim", h("div.grow", h("h1", "Lab"))), warn,
    h("section", h("h2", "Experiments"), experiments), h("section", h("h2", "Robot models"), models), h("section", h("h2", "Results"), recent.el)), results));
  draw();
  const first = newest();
  if (first) { want = first.id; show(first.id); } else fill(results, empty("mesh", "No result yet", "Set up an experiment and simulate it. The result appears here."));
  ctx.keys = { cancel: () => { const s = state.runs.get(shown); if (s && running(s.status)) act.cancel(project, shown); } };
}
