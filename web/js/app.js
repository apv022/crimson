// Crimson workbench shell: Project → Edit → Run → Compare → Export.

import { h, $, si, ago, duration, toast, ask, debounce } from "./util.js";
import { api, ApiError } from "./api.js";
import { Plot, PALETTE } from "./plot.js";
import { CodeEditor } from "./editor.js";
import { SceneEditor } from "./scene.js";
import { CircuitEditor } from "./circuit.js";

const RUNNABLE = new Set(["python", "scene", "circuit", "netlist"]);
const SWEEPABLE = new Set(["scene", "circuit"]);
const ICON = { python: "py", scene: "ms", circuit: "rc", netlist: "sp", csv: "csv", markdown: "md", json: "{}", image: "img", text: "txt" };

const S = {
  info: null,          // /api/state
  project: null,
  tree: [],
  open: new Set(),     // expanded folders
  tabs: [],            // {path, kind, saved, editor, dirty}
  active: null,        // tab path
  runs: [],            // summaries, newest first
  cache: new Map(),    // run id -> {run, output}
  picked: [],          // run ids in the comparison, in pick order
  current: null,       // run id shown in Output/Variables/Details
  labels: new Set(),   // selected signal labels
  extra: null,         // plotted variable series {label, x, y, xlabel}
  job: null,           // {id, offset, path}
  solvers: null,
};

const plot = new Plot($("#plot"), $("#plot-tip"), {
  onEmpty: empty => { $("#plot-empty").hidden = !empty; },
});

// ---------------------------------------------------------------- boot

async function boot() {
  wireStatic();
  try {
    S.info = await api.state();
  } catch (e) {
    document.body.replaceChildren(h("div", { class: "welcome" }, h("h2", {}, "Crimson can't reach its server"), h("p", {}, e.message)));
    return;
  }
  setSolvers(S.info.solvers);
  if (S.info.project) await enterProject(S.info.project);
  else showHome();
  if (S.info.job) followJob(S.info.job, null);
}

function wireStatic() {
  $("#project-name").onclick = () => leaveProject();
  $("#btn-save").onclick = () => save();
  $("#btn-run").onclick = () => run(false);
  $("#btn-sweep").onclick = () => run(true);
  $("#btn-cancel").onclick = () => cancel();
  $("#btn-new").onclick = () => newFile();
  $("#btn-refresh").onclick = () => { refreshTree(); refreshRuns(); };
  $("#btn-clear-compare").onclick = () => { S.picked = []; renderRuns(); updatePlot(); };
  $("#btn-reset-zoom").onclick = () => plot.reset();
  $("#btn-export").onclick = () => exportCSV();
  $("#solver-dots").onclick = () => solverDialog();
  for (const b of document.querySelectorAll("#result-tabs button")) b.onclick = () => resultTab(b.dataset.tab);
  window.addEventListener("keydown", e => {
    if (e.defaultPrevented) return;
    const mod = e.ctrlKey || e.metaKey;
    if (mod && e.key === "s") { e.preventDefault(); save(); }
    else if (mod && e.key === "Enter") { e.preventDefault(); run(e.shiftKey); }
    else if (mod && e.key === ".") { e.preventDefault(); cancel(); }
  });
  window.addEventListener("beforeunload", e => { if (S.tabs.some(t => t.dirty)) { e.preventDefault(); e.returnValue = ""; } });
  splitters();
}

function splitters() {
  const root = document.documentElement;
  for (const [key, def] of [["side-w", 250], ["results-w", 520]]) {
    const v = Number(localStorage.getItem("crimson." + key));
    root.style.setProperty("--" + key, (v > 120 ? v : def) + "px");
  }
  for (const sp of document.querySelectorAll(".splitter")) {
    sp.addEventListener("pointerdown", e => {
      e.preventDefault();
      sp.setPointerCapture(e.pointerId);
      sp.classList.add("drag");
      const isSide = sp.dataset.split === "sidebar";
      const key = isSide ? "side-w" : "results-w";
      const start = e.clientX;
      const w0 = (isSide ? $("#sidebar") : $("#results")).getBoundingClientRect().width;
      const move = ev => {
        const w = Math.max(isSide ? 170 : 300, Math.min(window.innerWidth * (isSide ? 0.4 : 0.65), w0 + (isSide ? ev.clientX - start : start - ev.clientX)));
        root.style.setProperty("--" + key, w + "px");
      };
      const up = ev => {
        sp.classList.remove("drag");
        sp.removeEventListener("pointermove", move);
        sp.removeEventListener("pointerup", up);
        localStorage.setItem("crimson." + key, String(parseInt(getComputedStyle(root).getPropertyValue("--" + key))));
        void ev;
      };
      sp.addEventListener("pointermove", move);
      sp.addEventListener("pointerup", up);
    });
  }
}

// ---------------------------------------------------------------- solvers

function setSolvers(st) {
  S.solvers = st;
  const dots = $("#solver-dots");
  if (!st) { dots.replaceChildren(); return; }
  const d = (ok, label) => h("span", { class: "dot " + ok, title: label });
  dots.replaceChildren(
    d(st.python_ok ? "ok" : "bad", `Python: ${st.python_ok ? st.python : "not found"}`),
    d(st.scipy === "yes" ? "ok" : st.scipy === "no" ? "warn" : "", `SciPy: ${st.scipy}`),
    d(st.ngspice_ok ? "ok" : "bad", `ngspice: ${st.ngspice_ok ? st.ngspice : "not found"}`));
  dots.title = "Solvers: Python, SciPy, ngspice";
}

async function solverDialog() {
  let st = S.solvers;
  try { st = await api.solvers(); setSolvers(st); } catch { /* keep last */ }
  const row = (ok, name, text) => h("div", {}, h("span", { class: "dot " + ok }), h("b", {}, name), h("code", {}, text));
  await ask({
    title: "Solvers",
    body: h("div", { class: "solver-list" },
      row(st.python_ok ? "ok" : "bad", "Python", st.python_ok ? `${st.python} (${st.python_source})${st.python_note ? " · " + st.python_note : ""}` : "Not found. Install python3, or set CRIMSON_PYTHON. Needed for scripts and the SciPy spring solver."),
      row(st.scipy === "yes" ? "ok" : st.scipy === "no" ? "warn" : "", "SciPy", st.scipy === "yes" ? "available" : st.scipy === "no" ? "Not installed. Optional: the built-in spring solver works without it (pip install scipy)." : "checked when you run"),
      row(st.ngspice_ok ? "ok" : "bad", "ngspice", st.ngspice_ok ? st.ngspice : "Not found. Install ngspice (apt install ngspice, dnf install ngspice, brew install ngspice) or set NGSPICE_PATH. Needed for circuits."),
      h("p", { style: { color: "var(--faint)", fontSize: "12px", margin: "6px 0 0" } }, "Solvers are separate programs. Crimson never installs or runs anything until you press Run.")),
    ok: "Close", cancel: null,
  });
}

// ---------------------------------------------------------------- home

function markClone(style) {
  const svg = $(".brand-mark").cloneNode(true);
  svg.removeAttribute("class");
  if (style) Object.assign(svg.style, style);
  return svg;
}

function showHome() {
  S.project = null;
  $("#workbench").hidden = true;
  $("#run-actions").hidden = true;
  $("#project-name").hidden = true;
  $("#crumb-sep").hidden = true;
  $("#crumb-file").textContent = "";
  document.title = "Crimson";
  const home = $("#home");
  home.hidden = false;
  const info = S.info || {};
  const errBox = h("div", { class: "err-line" });
  const fail = e => { errBox.textContent = e.message; };
  const openPath = async p => { try { await enterProject(await api.open(p)); } catch (e) { fail(e); } };

  const pathIn = h("input", { class: "txt", placeholder: "~/projects/my-model", spellcheck: false });
  const newPath = h("input", { class: "txt", placeholder: "~/crimson/new-project", spellcheck: false });
  const newName = h("input", { class: "txt", placeholder: "Project name (optional)" });
  const exPath = h("input", { class: "txt", value: "~/crimson-tour", spellcheck: false });
  const recent = (info.recent || []);
  home.replaceChildren(h("div", { class: "home-card" },
    h("div", { class: "home-hero" },
      markClone(),
      h("div", {}, h("h1", {}, "Crimson"), h("p", {}, "Local engineering workbench. Edit a model, run it, compare runs, export the data."))),
    h("div", { class: "home-grid" },
      h("div", { class: "card" }, h("div", { class: "card-head" }, "Recent projects"),
        h("div", { class: "card-body" }, recent.length
          ? recent.map(p => h("div", { class: "recent-row", onclick: () => openPath(p) }, h("b", {}, p.split("/").filter(Boolean).pop()), h("span", {}, p)))
          : h("div", { class: "empty-note", style: { padding: "4px 0" } }, "Nothing yet."))),
      h("div", { class: "card" }, h("div", { class: "card-head" }, "Open a folder"),
        h("form", { class: "card-body form-stack", onsubmit: e => { e.preventDefault(); openPath(pathIn.value); } },
          pathIn, h("div", { style: { color: "var(--faint)", fontSize: "12px" } }, "Any folder works, including projects from the old Crimson prototype. Nothing in it runs until you press Run."),
          h("div", {}, h("button", { class: "btn primary", type: "submit" }, "Open")))),
      h("div", { class: "card" }, h("div", { class: "card-head" }, "New project"),
        h("form", { class: "card-body form-stack", onsubmit: async e => { e.preventDefault(); try { await enterProject(await api.create(newPath.value, newName.value)); } catch (x) { fail(x); } } },
          newPath, newName, h("div", {}, h("button", { class: "btn", type: "submit" }, "Create")))),
      h("div", { class: "card" }, h("div", { class: "card-head" }, "Example: RC and spring tour"),
        h("form", { class: "card-body form-stack", onsubmit: async e => { e.preventDefault(); try { await enterProject(await api.create(exPath.value, "", (info.examples || ["rc-and-spring"])[0])); } catch (x) { fail(x); } } },
          h("div", { style: { color: "var(--muted)", fontSize: "12.5px" } }, "A Python script, a quarter-car spring scene with a damping sweep, and an RC circuit for ngspice."),
          exPath, h("div", {}, h("button", { class: "btn", type: "submit" }, "Create example")))),
      h("div", { class: "wide" }, errBox))));
  pathIn.focus();
}

async function leaveProject() {
  if (S.job) { toast("A run is in progress. Cancel it before switching projects.", "warn"); return; }
  if (S.tabs.some(t => t.dirty)) {
    const r = await ask({ title: "Unsaved changes", body: h("p", {}, "Some files have unsaved changes. Leave them unsaved and switch projects?"), ok: "Discard and switch" });
    if (!r) return;
  }
  S.info = await api.state().catch(() => S.info);
  showHome();
}

async function enterProject(p) {
  S.project = p;
  S.tabs = []; S.active = null; S.cache.clear(); S.picked = []; S.current = null; S.labels.clear(); S.extra = null;
  S.open = new Set();
  $("#home").hidden = true;
  $("#workbench").hidden = false;
  $("#run-actions").hidden = false;
  const crumb = $("#project-name");
  crumb.hidden = false; crumb.textContent = p.name;
  $("#crumb-sep").hidden = false;
  document.title = `${p.name} · Crimson`;
  api.solvers().then(setSolvers).catch(() => {});
  await refreshTree();
  for (const e of S.tree) if (e.dir && ["scripts", "scenes", "circuits"].includes(e.name)) S.open.add(e.path);
  renderTree();
  await refreshRuns();
  renderTabs();
  showRun(null);
  if (findEntry("README.md")) openFile("README.md");
}

// ---------------------------------------------------------------- tree

async function refreshTree() {
  try { const root = await api.tree(); S.tree = root?.children || []; } catch (e) { toast(e.message, "err"); S.tree = []; }
  renderTree();
}

function findEntry(path, list = S.tree) {
  for (const e of list) {
    if (e.path === path) return e;
    if (e.children) { const f = findEntry(path, e.children); if (f) return f; }
  }
  return null;
}

function renderTree() {
  const root = $("#tree");
  const rows = [];
  const walk = (list, depth) => {
    for (const e of list) {
      const pad = { paddingLeft: 8 + depth * 13 + "px" };
      if (e.dir) {
        const open = S.open.has(e.path);
        rows.push(h("div", { class: "tree-row", style: pad, title: e.path, onclick: () => { open ? S.open.delete(e.path) : S.open.add(e.path); renderTree(); } },
          h("span", { class: "twist" }, open ? "▾" : "▸"), h("span", { class: "ficon dir" }, "▪"), h("span", { class: "name" }, e.name)));
        if (open && e.children) walk(e.children, depth + 1);
      } else {
        rows.push(h("div", { class: "tree-row" + (S.active === e.path ? " on" : ""), style: pad, title: e.path, onclick: () => openFile(e.path) },
          h("span", { class: "twist" }), h("span", { class: `ficon ${e.kind}` }, ICON[e.kind] || "·"), h("span", { class: "name" }, e.name)));
      }
    }
  };
  walk(S.tree, 0);
  if (S.project?.legacy) {
    rows.unshift(h("div", { class: "banner warn", style: { margin: "0 0 6px", borderRadius: "6px" } },
      h("span", { class: "grow" }, "Folder without crimson.json"),
      h("button", { class: "btn small", onclick: async () => { try { S.project = await api.adopt(); toast("Added crimson.json and the standard folders.", "ok"); refreshTree(); } catch (e) { toast(e.message, "err"); } } }, "Make project")));
  }
  root.replaceChildren(...(rows.length ? rows : [h("div", { class: "empty-note" }, "Empty folder")]));
}

async function newFile() {
  const r = await ask({
    title: "New file",
    fields: [
      { name: "kind", label: "Type", value: "python", options: [
        { value: "python", label: "Python script" }, { value: "scene", label: "Mass-spring scene" },
        { value: "circuit", label: "Circuit" }, { value: "markdown", label: "Notes (Markdown)" }, { value: "folder", label: "Folder" }] },
      { name: "name", label: "Name", placeholder: "my-model" },
    ],
    ok: "Create",
  });
  if (!r || !r.name.trim()) return;
  const dir = { python: "scripts/", scene: "scenes/", circuit: "circuits/", markdown: "", folder: "" }[r.kind];
  const ext = { python: ".py", scene: ".scene.json", circuit: ".crimson-circuit.json", markdown: ".md", folder: "" }[r.kind];
  let name = r.name.trim();
  if (ext && !name.endsWith(ext)) name = name.replace(/\.(py|md|json)$/i, "") + ext;
  const path = name.includes("/") ? name : (findEntry(dir.replace(/\/$/, "")) ? dir : "") + name;
  try {
    await api.newFile(path, r.kind);
    await refreshTree();
    if (r.kind !== "folder") { const parts = path.split("/"); parts.pop(); if (parts.length) S.open.add(parts.join("/")); renderTree(); openFile(path); }
  } catch (e) { toast(e.message, "err"); }
}

// ---------------------------------------------------------------- tabs

const tab = () => S.tabs.find(t => t.path === S.active) || null;

async function openFile(path) {
  const existing = S.tabs.find(t => t.path === path);
  if (existing) { activate(path); return; }
  let data;
  try { data = await api.read(path); }
  catch (e) {
    const entry = findEntry(path);
    if (entry?.kind === "image") data = { path, kind: "image", text: "" };
    else { toast(e.message, "err"); return; }
  }
  const t = { path, kind: data.kind, saved: data.text, dirty: false };
  t.editor = makeEditor(t, data.text);
  S.tabs.push(t);
  activate(path);
}

function makeEditor(t, text) {
  const onChange = v => { const d = v !== t.saved; if (d !== t.dirty) { t.dirty = d; renderTabs(); } };
  const onSave = () => save();
  const onRun = () => run(false);
  if (t.kind === "scene") return new SceneEditor({ text, onChange, onSave, onRun });
  if (t.kind === "circuit" || t.kind === "netlist") return new CircuitEditor({ text, path: t.path, onChange, onSave, onRun, onConvert: () => convertNetlist(t) });
  if (t.kind === "image") return { el: h("div", { class: "model" }, h("div", { class: "model-inner" }, h("img", { src: `/api/raw?path=${encodeURIComponent(t.path)}`, style: { maxWidth: "100%" } }))), value: "" };
  return new CodeEditor({ text, kind: t.kind, onChange, onSave, onRun });
}

function activate(path) {
  S.active = path;
  const t = tab();
  $("#editor-body").replaceChildren(t ? t.editor.el : welcome());
  $("#crumb-file").textContent = t ? t.path : "";
  renderTabs();
  renderTree();
  updateActions();
  if (t?.kind === "scene") syncScene(t);
  if (t?.editor.focus && t.kind === "python") setTimeout(() => t.editor.focus(), 0);
}

async function closeTab(path) {
  const t = S.tabs.find(x => x.path === path);
  if (!t) return;
  if (t.dirty) {
    const r = await ask({ title: `Close ${path.split("/").pop()}?`, body: h("p", {}, "It has unsaved changes."), ok: "Discard changes" });
    if (!r) return;
  }
  const i = S.tabs.indexOf(t);
  S.tabs.splice(i, 1);
  t.editor.stop?.();
  if (S.active === path) activate(S.tabs[Math.max(0, i - 1)]?.path || null);
  else renderTabs();
}

function renderTabs() {
  $("#tabs").replaceChildren(...S.tabs.map(t => h("div", {
    class: "tab" + (t.path === S.active ? " on" : "") + (t.dirty ? " dirty" : ""), title: t.path,
    onclick: () => activate(t.path), onauxclick: e => { if (e.button === 1) closeTab(t.path); },
  }, h("span", { class: `ficon ${t.kind}` }, ICON[t.kind] || "·"), h("span", {}, t.path.split("/").pop()),
    h("button", { class: "x", title: "Close", onclick: e => { e.stopPropagation(); closeTab(t.path); } }))));
  updateActions();
}

function welcome() {
  return h("div", { class: "welcome" },
    markClone({ width: "44px", height: "44px", color: "var(--accent)" }),
    h("h2", {}, S.project?.name || "Crimson"),
    h("p", {}, "Open a file from the project tree."),
    h("div", { class: "steps" },
      h("div", {}, h("b", {}, "1"), h("span", {}, "Edit a script, scene or circuit.")),
      h("div", {}, h("b", {}, "2"), h("span", {}, h("kbd", {}, "Ctrl"), " ", h("kbd", {}, "Enter"), " runs it. Sweep runs every value of a parameter.")),
      h("div", {}, h("b", {}, "3"), h("span", {}, "Tick runs in the Runs list to overlay them.")),
      h("div", {}, h("b", {}, "4"), h("span", {}, "Export CSV writes the plotted lines into exports/."))));
}

function updateActions() {
  const t = tab();
  const busy = !!S.job;
  $("#btn-save").disabled = !t || !t.dirty;
  $("#btn-run").disabled = busy || !t || !RUNNABLE.has(t.kind);
  $("#btn-sweep").hidden = !t || !SWEEPABLE.has(t.kind);
  $("#btn-sweep").disabled = busy || !currentSweep(t);
  $("#btn-cancel").hidden = !busy;
  $("#btn-run").hidden = busy;
}

function currentSweep(t) {
  if (!t || !SWEEPABLE.has(t.kind)) return null;
  try { const m = JSON.parse(t.editor.value); return m.sweep && m.sweep.param ? m.sweep : null; } catch { return null; }
}

async function save(t = tab()) {
  if (!t || t.kind === "image") return true;
  if (!t.dirty) return true;
  const text = t.editor.value;
  try {
    await api.write(t.path, text);
    t.saved = text; t.dirty = false;
    renderTabs();
    return true;
  } catch (e) { toast(`Couldn't save ${t.path}: ${e.message}`, "err"); return false; }
}

async function convertNetlist(t) {
  try {
    const r = await api.circuitImport(t.path);
    await refreshTree();
    toast(`Wrote ${r.path}`, "ok");
    openFile(r.path);
  } catch (e) { toast(e.message, "err"); }
}

// ---------------------------------------------------------------- runs

async function run(sweep) {
  const t = tab();
  if (S.job || !t || !RUNNABLE.has(t.kind)) return;
  const sw = sweep ? currentSweep(t) : null;
  if (sweep && !sw) { toast("Set up a sweep in the editor first.", "warn"); return; }
  if (!(await save(t))) return;
  try {
    const r = await api.run(t.path, sw || undefined);
    $("#console").replaceChildren();
    followJob(r.job, t.path);
  } catch (e) {
    if (e instanceof ApiError && e.missing) missingSolver(e.message);
    else toast(e.message, "err", 7000);
  }
}

function missingSolver(message) {
  ask({ title: "Solver not available", body: h("div", { class: "missing", style: { margin: 0, whiteSpace: "pre-wrap" } }, message), ok: "OK", cancel: null });
  api.solvers().then(setSolvers).catch(() => {});
}

async function followJob(id, path) {
  S.job = { id, offset: 0, path, seen: new Set() };
  const started = Date.now();
  updateActions();
  resultTab("output");
  const status = $("#job-status");
  const con = $("#console");
  while (S.job && S.job.id === id) {
    let r;
    try { r = await api.job(id, S.job.offset); }
    catch { break; }
    if (r.output) appendConsole(con, r.output);
    S.job.offset = r.offset;
    for (const rid of r.runs || []) {
      if (!S.job.seen.has(rid)) { S.job.seen.add(rid); refreshRuns(); }
    }
    status.replaceChildren(h("span", { class: "spin" }), `Running · ${duration(Date.now() - started)}`);
    if (r.status !== "running") {
      status.replaceChildren();
      await finishJob(r.status, r.runs || []);
      break;
    }
    await new Promise(res => setTimeout(res, 220));
  }
  S.job = null;
  updateActions();
}

function appendConsole(con, text) {
  const atBottom = con.scrollHeight - con.scrollTop - con.clientHeight < 30;
  for (const line of text.split(/(?<=\n)/)) {
    const cls = /^(\$ |▶ )/.test(line) ? "cmd" : /error|Traceback|failed/i.test(line) ? "err" : /^✓/.test(line) ? "okl" : /^\[crimson\]/.test(line) ? "crim" : "";
    con.append(cls ? h("span", { class: cls }, line) : document.createTextNode(line));
  }
  if (atBottom) con.scrollTop = con.scrollHeight;
}

async function finishJob(status, ids) {
  await refreshRuns();
  for (const id of ids) S.cache.delete(id);
  if (!ids.length) { toast(`Run ${status}.`, status === "done" ? "ok" : "err"); return; }
  const last = ids[ids.length - 1];
  S.labels.clear();
  S.picked = ids.length > 1 ? ids.slice() : [];
  const data = await loadRun(last);
  renderRuns();
  await showRun(last);
  const failed = data?.run.status === "failed";
  if (status === "cancelled") toast("Run cancelled.", "warn");
  else if (failed) {
    toast(data.run.error || "Run failed.", "err", 8000);
    if (/not found|not installed|install/i.test(data.run.error || "")) api.solvers().then(setSolvers).catch(() => {});
  } else if (status === "failed") toast("Some runs failed. See Output.", "err");
  if (status === "done" && data?.run.signals?.length) resultTab("plot");
  else if (status === "done" && data?.run.variables?.length) resultTab("vars");
  else resultTab("output");
  const t = tab();
  if (t?.kind === "scene") syncScene(t);
}

async function cancel() {
  if (!S.job) return;
  try { await api.cancel(S.job.id); $("#job-status").textContent = "Cancelling…"; } catch (e) { toast(e.message, "err"); }
}

async function refreshRuns() {
  if (!S.project) return;
  try { S.runs = await api.runs(); } catch (e) { S.runs = []; toast(e.message, "err"); }
  const ids = new Set(S.runs.map(r => r.run_id));
  S.picked = S.picked.filter(id => ids.has(id));
  if (S.current && !ids.has(S.current)) S.current = null;
  renderRuns();
}

async function loadRun(id) {
  if (!id) return null;
  if (S.cache.has(id)) return S.cache.get(id);
  try {
    const d = await api.runGet(id);
    if (d.run.status !== "running") S.cache.set(id, d);
    return d;
  } catch (e) { toast(e.message, "err"); return null; }
}

const runColor = id => { const i = S.picked.indexOf(id); return i < 0 ? null : PALETTE[i % PALETTE.length]; };

function renderRuns() {
  const root = $("#runs");
  $("#btn-clear-compare").hidden = S.picked.length === 0;
  if (!S.runs.length) { root.replaceChildren(h("div", { class: "empty-note" }, "No runs yet. Open a file and press Run.")); return; }
  const out = [];
  const groups = new Map();
  for (const r of S.runs) {
    if (r.group) { if (!groups.has(r.group)) { groups.set(r.group, []); out.push({ group: r.group }); } groups.get(r.group).push(r); }
    else out.push({ run: r });
  }
  const row = (r, inGroup) => {
    const picked = S.picked.includes(r.run_id);
    const color = runColor(r.run_id);
    const cb = h("input", { type: "checkbox", checked: picked, title: "Overlay in the plot", onclick: e => { e.stopPropagation(); togglePick(r.run_id); } });
    return h("div", { class: "run-row" + (S.current === r.run_id ? " active" : "") + (picked ? " picked" : ""), style: inGroup ? { paddingLeft: "22px" } : null, onclick: () => showRun(r.run_id), title: r.source || r.title },
      cb,
      h("div", { style: { minWidth: 0 } },
        h("div", { class: "run-title" }, inGroup && r.sweep ? `${shortParam(r.sweep.param)} = ${fmtVal(r.sweep.value)}` : r.title),
        h("div", { class: "run-meta" }, color ? h("i", { class: "run-swatch", style: { background: color } }) : null,
          h("span", { class: "status-" + r.status }, r.legacy ? "imported" : r.status), r.duration_ms ? h("span", {}, duration(r.duration_ms)) : null, h("span", {}, ago(r.started)))));
  };
  const els = out.map(item => {
    if (item.run) return row(item.run, false);
    const rs = groups.get(item.group).slice().sort((a, b) => (a.sweep?.index ?? 0) - (b.sweep?.index ?? 0));
    const all = rs.every(r => S.picked.includes(r.run_id));
    const first = rs[0];
    const label = `${(first.title || "").split(" · ")[0]} · sweep ${shortParam(first.sweep?.param || "")}`;
    const failed = rs.filter(r => r.status === "failed").length;
    return h("div", { class: "run-group" },
      h("div", { class: "run-group-head", onclick: () => pickGroup(rs, !all) },
        h("input", { type: "checkbox", checked: all, title: "Overlay every run of the sweep", onclick: e => { e.stopPropagation(); pickGroup(rs, !all); } }),
        h("span", { style: { flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", color: "#c8ccd5" } }, label),
        h("span", {}, `${rs.length} runs${failed ? `, ${failed} failed` : ""}`)),
      rs.map(r => row(r, true)));
  });
  root.replaceChildren(...els);
}

const fmtVal = v => String(+Number(v).toPrecision(4));

function shortParam(p) {
  const m = /^([A-Za-z_]+)\[([^\]]+)\]\.([A-Za-z0-9_]+)$/.exec(p || "");
  if (!m) return p || "";
  if (/^\d+$/.test(m[2])) return p;
  if (m[1] === "components" && m[3] === "value") return m[2];
  return `${m[2]}.${m[3]}`;
}

function togglePick(id) {
  const i = S.picked.indexOf(id);
  if (i >= 0) S.picked.splice(i, 1); else S.picked.push(id);
  renderRuns();
  updatePlot();
}

function pickGroup(rs, on) {
  const ids = rs.map(r => r.run_id);
  S.picked = S.picked.filter(id => !ids.includes(id));
  if (on) S.picked.push(...ids);
  renderRuns();
  updatePlot();
}

async function showRun(id) {
  S.current = id;
  S.extra = null;
  renderRuns();
  const d = await loadRun(id);
  renderOutput(d);
  renderVars(d);
  renderDetails(d);
  await updatePlot();
  const t = tab();
  if (t?.kind === "scene" && d?.run.source === t.path) t.editor.setRun(d.run);
}

async function syncScene(t) {
  const latest = S.runs.find(r => r.source === t.path && r.status === "done");
  const cur = S.current && S.runs.find(r => r.run_id === S.current && r.source === t.path && r.status === "done");
  const d = await loadRun((cur || latest)?.run_id);
  t.editor.setRun(d?.run || null);
}

// ---------------------------------------------------------------- results

function resultTab(name) {
  for (const b of document.querySelectorAll("#result-tabs button")) b.classList.toggle("on", b.dataset.tab === name);
  for (const p of document.querySelectorAll(".rtab")) p.hidden = p.dataset.tab !== name;
}

function renderOutput(d) {
  if (S.job) return; // live output owns the console
  const con = $("#console");
  con.replaceChildren();
  if (!d) { con.append(h("span", { class: "cmd" }, "Output from the selected run shows here.")); return; }
  if (d.output) appendConsole(con, d.output);
  else con.append(h("span", { class: "cmd" }, d.run.legacy ? "Imported run from the earlier Crimson prototype (no log)." : "This run printed nothing."));
  if (d.run.error && !(d.output || "").includes(d.run.error)) appendConsole(con, `\nerror: ${d.run.error}\n`);
}

function renderVars(d) {
  const root = $("#vars");
  const vars = d?.run.variables || [];
  if (!vars.length) {
    root.replaceChildren(h("div", { class: "empty-note" }, d ? "No variables. Python runs list the names left in the script's namespace." : "Run a Python script to see its variables."));
    return;
  }
  const numeric = vars.filter(v => v.data?.length > 1);
  const xs = h("select", { class: "sel", style: { width: "auto" } }, h("option", { value: "" }, "index"), numeric.map(v => h("option", { value: v.name }, v.name)));
  const ys = h("select", { class: "sel", style: { width: "auto" } }, numeric.map(v => h("option", { value: v.name }, v.name)));
  const plotVars = (yName, xName) => {
    const y = numeric.find(v => v.name === yName); if (!y) return;
    const x = numeric.find(v => v.name === xName);
    if (x && x.data.length !== y.data.length) { toast(`${x.name} has ${x.data.length} values and ${y.name} has ${y.data.length}.`, "warn"); return; }
    S.extra = { label: y.name, x: x ? x.data : y.data.map((_, i) => i), y: y.data, xlabel: x ? x.name : "index" };
    updatePlot();
    resultTab("plot");
  };
  root.replaceChildren(
    numeric.length ? h("div", { style: { display: "flex", gap: "8px", alignItems: "center", margin: "2px 4px 10px", fontSize: "12px", color: "var(--muted)" } },
      "Plot", ys, "against", xs, h("button", { class: "btn small", onclick: () => plotVars(ys.value, xs.value) }, "Plot")) : null,
    h("table", { class: "data" },
      h("thead", {}, h("tr", {}, ["Name", "Type", "Shape", "Value"].map(t => h("th", {}, t)))),
      h("tbody", {}, vars.map(v => h("tr", { style: v.data?.length > 1 ? { cursor: "pointer" } : null, title: v.data?.length > 1 ? "Click to plot" : v.summary, onclick: () => { if (v.data?.length > 1) plotVars(v.name, ""); } },
        h("td", { class: "mono" }, v.name), h("td", { class: "mono", style: { color: "var(--muted)" } }, v.type), h("td", { class: "mono", style: { color: "var(--faint)" } }, v.shape || ""), h("td", { class: "sum mono" }, v.summary))))));
}

function renderDetails(d) {
  const root = $("#details");
  if (!d) { root.replaceChildren(h("div", { class: "empty-note" }, "Select a run to see its details.")); return; }
  const r = d.run;
  const kv = [["Title", r.title], ["Source", r.source || "—"], ["Status", r.legacy ? `${r.status} (imported from the prototype)` : r.status], ["Started", r.started ? new Date(r.started).toLocaleString() : "—"],
    ["Duration", duration(r.duration_ms) || "—"], ["Solver", r.tool_id], ["Run id", r.run_id]];
  if (r.sweep) kv.push(["Sweep", `${r.sweep.param} = ${r.sweep.value} (${r.sweep.index + 1} of ${r.sweep.count})`]);
  if (r.error) kv.push(["Error", r.error]);
  const meta = { ...(r.metadata || {}) };
  const netlist = meta.netlist; delete meta.netlist;
  root.replaceChildren(
    h("dl", { class: "kv" }, kv.flatMap(([k, v]) => [h("dt", {}, k), h("dd", { style: k === "Error" ? { color: "var(--bad)" } : null }, String(v ?? ""))])),
    r.params && Object.keys(r.params).length ? [h("div", { class: "section-label" }, "Parameters"), h("dl", { class: "kv" }, Object.entries(r.params).flatMap(([k, v]) => [h("dt", {}, k), h("dd", {}, typeof v === "object" ? JSON.stringify(v) : String(v))]))] : null,
    Object.keys(meta).length ? [h("div", { class: "section-label" }, "Metadata"), h("dl", { class: "kv" }, Object.entries(meta).flatMap(([k, v]) => [h("dt", {}, k), h("dd", {}, typeof v === "object" ? JSON.stringify(v) : String(v))]))] : null,
    h("div", { class: "section-label" }, "Signals"),
    h("div", { style: { margin: "0 4px 10px", fontSize: "12px", color: "var(--muted)" } }, (r.signals || []).map(s => `${s.label}${s.unit ? ` [${s.unit}]` : ""} · ${s.values.length} points`).join("\n") || "none"),
    netlist ? h("details", { class: "netlist", style: { margin: "0 4px" } }, h("summary", {}, "Netlist"), h("pre", {}, netlist)) : null,
    h("div", { style: { display: "flex", gap: "6px", margin: "16px 4px" } },
      r.source && findEntry(r.source) ? h("button", { class: "btn small", onclick: () => openFile(r.source) }, "Open source") : null,
      h("button", { class: "btn small danger", onclick: () => deleteRun(r) }, "Delete run")));
}

async function deleteRun(r) {
  const ok = await ask({ title: "Delete this run?", body: h("p", {}, `${r.title} will be removed from runs/.`), ok: "Delete" });
  if (!ok) return;
  try {
    await api.runDelete(r.run_id);
    S.cache.delete(r.run_id);
    S.picked = S.picked.filter(id => id !== r.run_id);
    if (S.current === r.run_id) S.current = null;
    await refreshRuns();
    showRun(S.current);
  } catch (e) { toast(e.message, "err"); }
}

/** The runs being plotted: the comparison set, else the selected run. */
function plottedIds() {
  if (S.picked.length) return S.picked.slice();
  return S.current ? [S.current] : [];
}

let plotToken = 0;
async function updatePlot() {
  const token = ++plotToken;
  const ids = plottedIds();
  const datas = (await Promise.all(ids.map(loadRun))).filter(Boolean);
  if (token !== plotToken) return;
  const runsWith = datas.filter(d => d.run.signals?.length);
  // Chips: union of signal labels, in first-seen order.
  const labels = [];
  const units = {};
  for (const d of runsWith) for (const s of d.run.signals) if (!labels.includes(s.label)) { labels.push(s.label); units[s.label] = s.unit; }
  for (const l of [...S.labels]) if (!labels.includes(l)) S.labels.delete(l);
  if (!S.labels.size && labels.length) {
    if (runsWith.length > 1) S.labels.add(labels.find(l => /out|body/i.test(l)) || labels[0]);
    else {
      const unit = units[labels[0]];
      labels.filter(l => units[l] === unit).slice(0, 4).forEach(l => S.labels.add(l));
    }
  }
  $("#signal-chips").replaceChildren(...labels.map(l => h("button", {
    class: "chip" + (S.labels.has(l) ? " on" : ""), title: units[l] ? `${l} [${units[l]}]` : l,
    onclick: () => { S.labels.has(l) ? S.labels.delete(l) : S.labels.add(l); S.extra = null; updatePlot(); },
  }, l)));

  const series = [];
  const multi = runsWith.length > 1;
  const chosen = labels.filter(l => S.labels.has(l));
  runsWith.forEach((d, ri) => {
    chosen.forEach((l, li) => {
      const s = d.run.signals.find(x => x.label === l);
      if (!s) return;
      const color = multi ? (runColor(d.run.run_id) || PALETTE[ri % PALETTE.length]) : PALETTE[labels.indexOf(l) % PALETTE.length];
      const name = multi ? (d.run.sweep ? `${shortParam(d.run.sweep.param)}=${fmtVal(d.run.sweep.value)}` : d.run.title) : "";
      series.push({ label: multi ? (chosen.length > 1 ? `${name} · ${l}` : name) : l, unit: s.unit, x: s.time, y: s.values, color, dash: multi && li > 0 ? (li % 2 ? [6, 4] : [2, 3]) : null,
        xlabel: s.xlabel || "time", xunit: s.xunit ?? "s", run_id: d.run.run_id, signal: l });
    });
  });
  if (S.extra) series.length = 0, series.push({ label: S.extra.label, unit: "", x: S.extra.x, y: S.extra.y, color: PALETTE[0], xlabel: S.extra.xlabel, xunit: "" });
  plot.set(series);
  $("#legend").replaceChildren(...series.map(s => h("span", {}, h("i", { style: { background: s.color } }), s.label + (s.unit ? ` [${s.unit}]` : ""))));
  $("#btn-export").disabled = !series.length || !!S.extra;
  const empty = $("#plot-empty");
  if (!series.length) {
    empty.textContent = !ids.length ? "Run a file, or tick runs in the list, to plot them here."
      : datas.some(d => d.run.status === "failed") && !runsWith.length ? "This run failed. See Output for the error."
      : runsWith.length ? "Pick a signal above." : "This run has no signals to plot. Python scripts can call crimson.plot(x, y, label=…).";
  }
}

async function exportCSV() {
  const series = plot.series.filter(s => s.run_id);
  if (!series.length) return;
  const first = S.cache.get(series[0].run_id)?.run;
  const base = (first?.title || "export").split(" · ")[0].replace(/[^A-Za-z0-9_.-]+/g, "-");
  const r = await ask({ title: "Export CSV", fields: [{ name: "name", label: "File name in exports/", value: base + (S.picked.length > 1 ? "-compare" : "") }], body: h("p", { style: { margin: 0, color: "var(--muted)", fontSize: "12.5px" } }, `${series.length} line${series.length === 1 ? "" : "s"}, as plotted.`), ok: "Export" });
  if (!r) return;
  try {
    const out = await api.exportCSV(series.map(s => ({ run_id: s.run_id, label: s.signal })), r.name);
    await refreshTree();
    S.open.add("exports"); renderTree();
    toast(`Wrote ${out.path} (${out.rows} rows)`, "ok");
  } catch (e) { toast(e.message, "err"); }
}

// Keep relative times fresh.
setInterval(debounce(() => { if (S.project && !document.hidden) renderRuns(); }, 0), 60000);

boot();
