// One experiment in the lab: set it up in 3-D and in a form, save it, and run
// it. The page always says which changes are not saved and which saved ones no
// simulation has seen yet. Posing is a preview; only a run is a result.

import { action } from "../api.js";
import { dialog, input } from "../dialogs.js";
import { button, debounce, empty, fill, h, icon, iconButton, loading, menuButton, problem, running, slug, time, toolNames, unit } from "../dom.js";
import { LAB_OPS, asWritten, loadScene, poseEdits, readExperiment, runsOf, simulator, start, statedPose } from "../experiment.js";
import { differences, getAt, label, setAt } from "../jsonedit.js";
import { toast } from "../notify.js";
import { act, runHref, runPanel } from "../run.js";
import { known, on, operation, state } from "../store.js";
import { viewPanel } from "../views/index.js";
import { Motion } from "../views/scene-data.js";

// What a sensor of each type can be told (docs/LAB.md); empty means ideal.
const SENSOR = { encoder: ["counts_per_rev", "resolution"], imu: ["gyro_noise", "accel_noise", "gyro_bias", "accel_bias"], lidar: ["rays", "fov", "min_range", "max_range", "noise", "dropout"], depth: ["width", "height", "fovy", "max_range", "noise"], gps: ["noise", "vertical_noise"], barometer: ["noise", "bias"], "force-torque": ["noise_force", "noise_torque"] };
const SIMULATION = { duration: "", timestep: "1 ms", record_rate: "50 Hz", seed: "1", integrator: "implicitfast" };
const INTEGRATORS = ["Euler", "RK4", "implicit", "implicitfast"];
// Units of values that are written as bare numbers, which are SI.
const SI = { duration: "s", timestep: "s", time: "s", record_rate: "Hz", rate: "Hz", gravity: "m/s^2", size: "m", radius: "m", length: "m", pos: "m", rpy: "rad", mass: "kg", voltage: "V", current_limit: "A", inductance: "H", torque_constant: "N*m/A", friction: "" };
const QUANTITY = /^\s*(=.+|[-+]?(\d+\.?\d*|\.\d+)(e[-+]?\d+)?\s*([a-zA-Zµ°Ω%][\w^*/µ°Ω().-]*)?)\s*$/i;
const words = k => k.replace(/_/g, " ").replace(/^./, c => c.toUpperCase()), said = v => v === undefined ? "nothing" : typeof v === "string" ? v : Array.isArray(v) && v.every(x => typeof x !== "object") ? v.join(", ") : JSON.stringify(v), short = v => { const s = said(v); return s.length > 60 ? s.slice(0, 57) + "…" : s; };
const copyPose = p => ({ joints: { ...p.joints }, bodies: Object.fromEntries(Object.entries(p.bodies).map(([k, w]) => [k, { p: [...w.p], q: [...w.q] }])) });

export default async function experiment(ctx, path) {
  const project = ctx.route.project, opts = { signal: ctx.signal }, name = path.split("/").pop();
  ctx.title(name);
  ctx.el.append(loading("Reading the experiment"));
  let file;
  try { file = await readExperiment(project, path, opts); } catch (e) { if (e.name !== "AbortError") fill(ctx.el, problem(e, () => ctx.reload()), h("p.center", h("a", { href: `#/p/${project}/file/${path}` }, "Open the file as text"), " · ", h("a", { href: `#/p/${project}/lab` }, "All experiments"))); return; }
  if (ctx.signal.aborted) return;

  // ---------- what was changed here ----------
  const edits = new Map(), bad = new Map(); // place in the file -> {path, value} | what is wrong
  let scene = null, pose = { joints: {}, bodies: {} }, base = copyPose(pose), runs = [], shownRun = "", tab = "setup", stale = "", busy = false;
  const moved = () => scene ? poseEdits(file.data, scene.m, pose, base).map(([p, value]) => ({ path: p, value })) : [];
  const changes = () => [...edits.values(), ...moved()];
  const applied = (text, list = changes()) => list.reduce((t, c) => setAt(t, c.path, c.value), text);

  // ---------- the form ----------
  const form = h("div.exp-form");
  const field = (at, text, { hint = "", ro, options } = {}) => {
    const id = label(at), key = at.findLast(k => typeof k === "string" && !/^[xyz]$/.test(k)), was = getAt(file.data, at), now = edits.has(id) ? edits.get(id).value : was, err = h("p.field-error", { hidden: true });
    const quantity = typeof was === "number" || typeof was === "string" && QUANTITY.test(was) || was === undefined && !options;
    const box = h("div.field"), back = iconButton("undo", `Back to ${short(was)}`, () => { put(was); draw(); }, { class: "reset" });
    const put = v => {
      if (v === was) edits.delete(id); else edits.set(id, { path: at, value: v });
      const wrong = quantity && typeof v === "string" && !QUANTITY.test(v) ? "Write a number, with a unit if it is not SI, such as 5 ms." : typeof v === "number" || v !== undefined || was === undefined || at.length > 2 ? "" : id === "simulation.duration" ? "An experiment needs a duration." : "";
      wrong ? bad.set(id, wrong) : bad.delete(id);
      err.textContent = wrong; err.hidden = !wrong; box.classList.toggle("bad", !!wrong);
      mark(); tell();
    };
    const mark = () => { const on = edits.has(id); box.dataset.changed = String(on); back.hidden = !on; if (suffix) suffix.textContent = typeof (on ? edits.get(id).value : was) === "number" ? unit(at.includes("thermal") ? "" : SI[key]) : ""; };
    const suffix = quantity ? h("span.suffix") : null, aria = { "aria-label": id.replace(/_/g, " ") };
    let ctl;
    if (ro) ctl = h("span.exp-fixed", said(now));
    else if (typeof was === "boolean") ctl = h("input", { type: "checkbox", role: "switch", class: "ui-switch", checked: now, ...aria, onchange: e => put(e.target.checked) });
    else if (options) ctl = h("select.ui-select", { ...aria, onchange: e => put(e.target.value || undefined) }, was === undefined && h("option", { value: "" }, `${hint} (default)`), options.map(o => h("option", { value: o, selected: o === now }, o)));
    else { const i = h("input.ui-input", { type: "text", autocomplete: "off", spellcheck: "false", value: said(now ?? ""), placeholder: hint, ...aria, oninput: () => { const t = i.value.trim(); put(!t ? undefined : quantity && !isNaN(Number(t)) ? Number(t) : typeof was === "string" && t === was.trim() ? was : t); } }); ctl = h("div.with-suffix", i, suffix); }
    mark();
    return fill(box, h("div.field-label", h("span", text), !ro && back), ctl, err);
  };
  /** Every plain value below a place in the file, as fields; deeper parts as groups. */
  const group = (at, value, skip = [], extra = {}) => {
    const own = [], deep = [];
    for (const [k, v] of Object.entries(value || {})) {
      if (skip.includes(k)) continue;
      const p = [...at, k];
      if (v === null || typeof v !== "object") own.push(field(p, words(k), { ro: k === "type" || k === "file", options: k === "integrator" ? INTEGRATORS : null }));
      else if (Array.isArray(v) && v.length <= 6 && v.every(x => typeof x === "number" || typeof x === "string")) own.push(h("fieldset.exp-list", h("legend", words(k)), h("div.fields", v.map((_, i) => field([...p, i], v.length === 3 ? "xyz"[i] : String(i + 1))))));
      else if (Array.isArray(v)) { if (v.length && v.length <= 60 && v.every(x => x && typeof x === "object" && !Array.isArray(x))) deep.push(fold(`${words(k)} (${v.length})`, v.map((x, i) => h("fieldset.exp-item", h("legend", typeof x.name === "string" ? x.name : `${i + 1}`), group([...p, i], x))), p)); }
      else if (Object.keys(v).length) deep.push(h("fieldset.exp-item", h("legend", words(k)), group(p, v)));
    }
    for (const [k, hint] of Object.entries(extra)) if (value?.[k] === undefined) own.push(field([...at, k], words(k), { hint, options: k === "integrator" ? INTEGRATORS : null }));
    return [own.length > 0 && h("div.fields", own), deep];
  };
  const opened = new Set(["Simulation", "Parameters"]);
  const fold = (title, kids, at, sub) => { const id = at ? label(at) : title, d = h("details.sec", { open: opened.has(id) }, h("summary", title, sub && h("span.muted.exp-sub", sub)), kids); d.addEventListener("toggle", () => { d.open ? opened.add(id) : opened.delete(id); }); return d; };
  const list = (title, at, items, body) => items?.length > 0 && fold(`${title} (${items.length})`, items.filter(x => typeof x?.name === "string").map(x => fold(x.name, body(x, [...at, { name: x.name }]), [...at, { name: x.name }], x.type)));
  const draw = () => {
    const d = file.data, world = d.world || {};
    fill(form,
      fold("Simulation", group(["simulation"], d.simulation, [], SIMULATION)),
      d.parameters && Object.keys(d.parameters).length > 0 && fold("Parameters", [h("p.muted.small", "Named values that equations in the file use."), group(["parameters"], d.parameters)]),
      fold("Control", group(["control"], d.control), null, d.control?.type),
      list("Sensors", ["sensors"], d.sensors, (x, at) => group(at, x, ["name", "type"], Object.fromEntries([...(x.type === "encoder" ? [] : SENSOR[x.type] || []), "rate"].map(k => [k, k === "rate" ? "every control step" : /noise|bias|dropout/.test(k) ? "none (ideal)" : "default"])))),
      list("Motors and rotors", ["actuators"], d.actuators, (x, at) => group(at, x, ["name", "type"])),
      fold("World", [group(["world"], { gravity: world.gravity, ground: world.ground }, [world.gravity ? "" : "gravity", world.ground ? "" : "ground"]), list("Objects", ["world", "objects"], world.objects, (x, at) => group(at, x, ["name", "type", ...(scene?.m.index.has(x.name) ? ["pos", "rpy"] : [])]))]),
      h("p.muted.small.exp-more", "Everything else, such as the model, materials and assumptions, is in ", h("a", { href: `#/p/${project}/file/${path}` }, "the file itself"), "."));
  };

  // ---------- where things stand ----------
  const box = h("div.exp-state", { role: "status" }), alert_ = h("div");
  const changeList = l => h("ul.exp-changes", l.slice(0, 12).map(c => h("li", h("b", label(c.path)), ` ${short(c.from)} → ${short(c.to)}`)), l.length > 12 && h("li.muted", `and ${l.length - 12} more`));
  const lastRun = () => runs.find(r => r.status === "succeeded" && r.operation?.startsWith("robot.simulate") && asWritten(r));
  let sinceRun = null; // differences between the file and the newest simulation, or null when unknown
  const tell = () => {
    const mine = changes(), last = lastRun(), tried = runs.find(r => r.operation?.startsWith("robot.simulate") && asWritten(r) && !running(r.status)), count = (n, what) => `${n} ${n === 1 ? "change" : "changes"} ${what}`;
    ctx.dirty = mine.length > 0;
    fill(box,
      mine.length > 0 && h("div", { data: { tone: "warn" } }, icon("edit"), h("div", h("b", count(mine.length, "not saved and not simulated")), changeList(mine.map(c => ({ path: c.path, from: getAt(file.data, c.path), to: c.value }))))),
      tried?.status === "failed" && h("div", { data: { tone: "bad" } }, icon("error"), h("div", h("b", "The newest simulation failed: "), "run ", h("a", { href: runHref(project, tried.id) }, tried.id.slice(-6)), ", ", time(tried.created), ".")),
      !last ? h("div", icon("info"), h("div", h("b", tried ? "There is no simulated result yet." : "This experiment has not been simulated yet."))) :
      sinceRun?.length ? h("div", { data: { tone: "warn" } }, icon("warning"), h("div", h("b", `${count(sinceRun.length, "saved but not simulated yet")}`), changeList(sinceRun), h("p.muted", "The newest simulation ", h("a", { href: runHref(project, last.id) }, last.id.slice(-6)), " used the older values."))) :
      sinceRun && h("div", { data: { tone: mine.length ? "" : "ok" } }, icon(mine.length ? "info" : "check"), h("div", mine.length ? "The saved file was simulated in run " : "The newest simulation used exactly this file: run ", h("a", { href: runHref(project, last.id) }, last.id.slice(-6)), ", ", time(last.created), ".")));
    saveBtn.disabled = !mine.length || bad.size > 0;
    const sim = operation(simulator(file.data)), lacks = sim?.missing?.length;
    runBtn.disabled = studyBtn.disabled = bad.size > 0 || !!lacks || !sim;
    runBtn.lastChild.textContent = mine.length ? "Save and simulate" : "Simulate";
    fill(left, mine.length > 0 && h("button", { type: "button", title: "Show the list", onclick: () => { const f = box.parentNode; f.scrollHeight > f.clientHeight + 1 && getComputedStyle(f).overflowY === "auto" ? f.scrollTo({ top: 0, behavior: "smooth" }) : box.scrollIntoView({ block: "start", behavior: "smooth" }); } }, icon("edit"), count(mine.length, "not saved")));
    fill(need, lacks > 0 && h("div.plan", { data: { tone: "warn" } }, icon("warning"), h("span", `Simulating needs ${toolNames(sim.missing)}. `, h("a", { href: "#/tools" }, "How to install it"))), bad.size > 0 && h("div.plan", { data: { tone: "bad" } }, icon("error"), h("span", `${[...bad.keys()][0]}: ${[...bad.values()][0]}`)));
  };

  // ---------- the 3-D set-up ----------
  const setupBox = h("div.exp-setup"), resultBox = h("div.exp-result");
  // Where things went in an earlier run is a result and does not belong in the set-up, so its paths are left out.
  const still = s => ({ unit: s.unit, time: [0], bodies: (s.bodies || []).map(b => ({ ...b, pos: b.pos?.slice(0, 3), quat: b.quat?.slice(0, 4) })), joints: (s.joints || []).map(j => ({ ...j, q: j.q?.slice(0, 1), force: [] })), markers: s.markers });
  const checks = () => !!operation("experiment.check") && !operation("experiment.check").missing?.length;
  let sceneEnd = null, sceneRun = "";
  const showScene = async () => {
    const has = runs.filter(r => r.status === "succeeded" && r.views?.some(v => v.type === "scene")), same = r => r.inputs?.find(i => i.path === path)?.sha256 === file.sha256;
    const r = has.find(same) || has[0];
    stale = r && !same(r) ? r.id : "";
    drawNote();
    if (!r) { scene = null; sceneRun = ""; fill(setupBox, note, empty("mesh", "No 3-D picture of this experiment yet", checks() ? "Checking the experiment reads its model and draws it. Nothing is simulated." : "It appears after the first simulation. The values on this page can be changed and saved without it.", checks() && button("Check and show in 3-D", check, { icon: "mesh", primary: true }))); draw(); return tell(); }
    if (r.id === sceneRun) return tell();
    let v;
    try { v = (await loadScene(project, r.id, opts)).view; } catch (e) { if (e.name !== "AbortError") fill(setupBox, note, problem(e, showScene)); return; }
    if (ctx.signal.aborted) return;
    sceneEnd?.abort(); sceneEnd = new AbortController(); ctx.signal.addEventListener("abort", () => sceneEnd.abort(), { once: true });
    const keep = moved(), view = { ...v, title: "Start", scene: still(v.scene) }, m = new Motion(view.scene);
    sceneRun = r.id;
    base = statedPose(file.data, m);
    const at = statedPose(JSON.parse(applied(file.text, keep)), m), taken = state.takenPose;
    pose.joints = at.joints; pose.bodies = at.bodies;
    if (taken?.project === project && taken.path === path) { Object.assign(pose.joints, taken.pose.joints); Object.assign(pose.bodies, taken.pose.bodies); state.takenPose = null; }
    scene = { m };
    const objects = new Set((file.data.world?.objects || []).map?.(o => o?.name).filter(n => m.index.has(n)) || []);
    fill(setupBox, note, viewPanel(view, { project, run: r.id, rec: r, signal: sceneEnd.signal, title: false, onview: x => { scene.view = x; }, setup: { pose, objects, changed: () => moved().length > 0, reset: () => { const b = copyPose(base); pose.joints = b.joints; pose.bodies = b.bodies; }, onpose: () => tell() } }));
    drawNote(); draw(); tell();
  };
  const note = h("div.exp-note");
  const drawNote = () => {
    const lost = scene ? (file.data.world?.objects || []).filter?.(o => typeof o?.name === "string" && !scene.m.index.has(o.name)).map(o => o.name) || [] : [];
    fill(note, icon("info"), h("span", h("b", "Set-up, not a result. "), "Nothing here is simulated.", stale && " Shapes and masses are from an older version of the file.", lost.length > 0 && ` Not in the picture yet: ${lost.join(", ")}.`), stale && checks() && button("Check and redraw", check, { icon: "refresh", quiet: true }));
  };
  const check = async e => { const b = e?.currentTarget; b?.setAttribute("aria-busy", "true"); try { if (changes().length && !await save()) return; const r = await start(project, "experiment.check", { experiment: path }, `Check: ${file.data.title || name}`); wait.add(r.id); } catch (x) { toast(x.message, { tone: "danger" }); } finally { b?.removeAttribute("aria-busy"); } };
  const wait = new Set();

  // ---------- saving ----------
  const reread = async keep => { // take the file as it is now; keep: what was changed here
    file = await readExperiment(project, path, opts);
    edits.clear();
    const poses = [];
    for (const c of keep) c.path[0] === "initial" || ["pos", "rpy"].includes(c.path.at(-1)) ? poses.push(c) : JSON.stringify(getAt(file.data, c.path)) !== JSON.stringify(c.value) && edits.set(label(c.path), c);
    if (scene) { base = statedPose(file.data, scene.m); let t = file.text; for (const c of poses) try { t = setAt(t, c.path, c.value); } catch { /* the thing is gone from the file */ } const at = statedPose(JSON.parse(t), scene.m); pose.joints = at.joints; pose.bodies = at.bodies; scene.view?.posed(); }
    title.textContent = file.data.title || name;
    fill(alert_); draw(); drawNote();
    await compare();
  };
  const conflict = () => fill(alert_, h("div.alert", { role: "alert", data: { tone: "bad" } }, icon("warning"), h("div", h("b", "Someone else changed this file since you opened it."), h("p", "Nothing of yours was written."), h("div.row", button("Load it and keep my changes", () => reread(changes()).catch(fail)), button("Load it and drop mine", () => reread([]).catch(fail), { quiet: true })))));
  const fail = e => e.name !== "AbortError" && toast(e.message, { tone: "danger" });
  async function save() {
    if (!changes().length) return true;
    if (bad.size) { toast([...bad.values()][0], { tone: "danger" }); return false; }
    saveBtn.setAttribute("aria-busy", "true"); busy = true;
    try {
      const text = applied(file.text), r = await action("write_file", { project, path, text, if_sha256: file.sha256 });
      file = { ...file, text, sha256: r.sha256, data: JSON.parse(text) };
      edits.clear();
      if (scene) base = copyPose(pose);
      title.textContent = file.data.title || name;
      draw(); await compare(); drawNote(); scene?.view?.posed();
      toast(`Saved ${path}`);
      return true;
    } catch (e) { e.code === "conflict" ? conflict() : fail(e); return false; } finally { saveBtn.removeAttribute("aria-busy"); busy = false; }
  }

  // ---------- running ----------
  const launch = async (b, work) => {
    b.setAttribute("aria-busy", "true");
    try { if (await save()) { const r = await work(); if (r) { state.runs.set(r.id, state.runs.get(r.id) || r); showRun(r.id); show("result"); } } } catch (e) { fail(e); }
    b.removeAttribute("aria-busy");
  };
  const simulateNow = () => !runBtn.disabled && launch(runBtn, () => start(project, simulator(file.data), { experiment: path }, file.data.title || name));
  /** A study is saved in the project and can have checks; a plain run is only in the history. */
  const asStudy = async () => {
    const op = simulator(file.data), all = (state.project?.studies || []).filter(s => s.operation === op), using = [];
    for (const s of all.slice(0, 40)) { const d = await action("study", { project, study: s.id }, opts).catch(() => null); if (d?.params?.experiment === path) using.push([s.id, d]); }
    const t = input("Title of the new study", { value: file.data.title || name }), which = h("div.exp-studies", [...using.map(([id, d], i) => [id, d.title, d.sweep ? "a sweep" : d.checks?.length ? `${d.checks.length} ${d.checks.length === 1 ? "check" : "checks"}` : "no checks", !i]), ["", "A new study", "Saved under studies/. Add checks to it on its page.", !using.length]].map(([id, text, sub, on]) => h("label.check", h("input", { type: "radio", name: "study", value: id, checked: on, onchange: sync }), h("span", h("b", text), h("span.muted.small", sub)))));
    function sync() { t.el.hidden = !!which.querySelector("input:checked")?.value; }
    sync();
    dialog({ title: "Run as a study", ok: "Run", body: [which, t.el], onsubmit: async () => {
      let id = which.querySelector("input:checked").value;
      if (!await save()) throw new Error("The experiment could not be saved.");
      if (!id) {
        const text = t.input.value.trim();
        if (!text) throw new Error("Give the study a title.");
        id = slug(text);
        if (state.project?.studies?.some(s => s.id === id)) throw new Error(`There is already a study “${id}”. Choose another title.`);
        await action("save_study", { project, study: id, definition: { format: "crimson-study/1", title: text, operation: op, params: { experiment: path }, checks: [] } });
      }
      const r = await action("run", { project, study: id });
      showRun(r.id); show("result");
    } });
  };
  let end = null;
  const showRun = id => {
    if (id === shownRun) return;
    shownRun = id;
    end?.abort(); end = new AbortController(); ctx.signal.addEventListener("abort", () => end.abort(), { once: true });
    fill(resultBox, h("p.exp-run", h("span", `Run ${id.slice(-6)}`), h("a", { href: runHref(project, id) }, "Full record")), runPanel(project, id, { signal: end.signal, compact: true }).el);
    resTab.disabled = false;
  };
  const setTab = h("button", { type: "button", onclick: () => show("setup") }, "Set-up in 3-D"), resTab = h("button", { type: "button", disabled: true, onclick: () => show("result") }, "Newest result");
  const show = t => { tab = t; setTab.setAttribute("aria-pressed", String(t === "setup")); resTab.setAttribute("aria-pressed", String(t === "result")); setupBox.hidden = t !== "setup"; resultBox.hidden = t !== "result"; };

  // ---------- its runs ----------
  const compare = async () => {
    const last = lastRun();
    sinceRun = null;
    if (last) try {
      const old = JSON.parse((await action("artifact", { project, run: last.id, path }, opts)).text);
      sinceRun = differences(old, file.data);
      for (const i of (last.inputs || []).filter(i => i.path !== path).slice(0, 30)) { const now = await action("read_file", { project, path: i.path }, opts).catch(() => null); if (now?.sha256 !== i.sha256) sinceRun.push({ path: [i.path], from: "as it was", to: now ? "changed" : "missing or too large to compare" }); }
    } catch (e) { if (e.name === "AbortError") return; }
    tell();
  };
  const look = async first => {
    try { runs = await runsOf(project, path, opts); } catch { return; }
    if (ctx.signal.aborted) return;
    await compare();
    await showScene();
    const live = runs.find(r => running(r.status) && r.operation.startsWith("robot.")), newest = runs.find(r => r.operation.startsWith("robot."));
    if (first || !shownRun) { if (live || newest) showRun((live || newest).id); if (live) show("result"); }
  };
  const again = debounce(() => !ctx.signal.aborted && look(), 250);
  on("run", s => { if (s.project === project && LAB_OPS.includes(s.operation) && !running(s.status)) { if (wait.delete(s.id) && s.status !== "succeeded") toast("The check found problems.", { tone: "danger", action: { label: "Show", onAction: () => { showRun(s.id); show("result"); } } }); again(); } }, ctx.signal);
  on("activity", async a => {
    if (busy || a.project !== project || a.action !== "write_file" || !a.summary?.includes(path)) return;
    const now = await action("read_file", { project, path }, opts).catch(() => null);
    if (!now || busy || now.sha256 === file.sha256) return;
    changes().length ? conflict() : reread([]).then(look, fail);
  }, ctx.signal);

  // ---------- the page ----------
  const title = h("h1", file.data.title || name), need = h("div.exp-need"), left = h("div.exp-left");
  const saveBtn = button("Save", save), runBtn = h("button.ui-button", { type: "button", onclick: simulateNow, data: { variant: "primary", size: "sm" } }, icon("run"), h("span", "Simulate")), studyBtn = button("As a study", () => asStudy().catch(fail));
  const more = menuButton(iconButton("more", "More", null, { data: { uiAlign: "end" } }), "Experiment", () => [{ label: "Edit the file as text", icon: "edit", run: () => { location.hash = `#/p/${project}/file/${path}`; } }, checks() && { label: "Check it", icon: "check", run: () => check() }, changes().length > 0 && { label: "Drop my changes", icon: "undo", run: () => { bad.clear(); reread([]).catch(fail); } }].filter(Boolean));
  fill(ctx.el, h("div.page.study.exp", h("div.study-form", h("header.page-head.slim", h("a.ui-button.ui-icon-button", { href: `#/p/${project}/lab`, "aria-label": "All experiments", data: { variant: "quiet", size: "sm" } }, icon("arrow-start")), h("div.grow", title, h("div.meta", h("span.mono", path))), more), alert_, box, file.data.description && h("p.muted.small", file.data.description), form, h("div.study-foot", left, need, h("div.row", saveBtn, studyBtn, runBtn))),
    h("section.study-results", { "aria-label": "Experiment" }, h("header.results-head", h("div.seg", { role: "group", "aria-label": "Show" }, setTab, resTab)), setupBox, resultBox)));
  ctx.title(file.data.title || name);
  fill(setupBox, loading("Looking for a picture"));
  show("setup"); draw(); tell();
  ctx.keys = { save, run: simulateNow, cancel: () => { const s = state.runs.get(shownRun); if (s && running(s.status)) act.cancel(project, shownRun); } };
  on("operations", () => { tell(); drawNote(); if (!scene && runs.length + 1) showScene(); }, ctx.signal);
  await Promise.race([known(), new Promise(r => setTimeout(r, 1500))]);
  await look(true);
}
