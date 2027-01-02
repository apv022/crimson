// A study: the form on the left, its newest run on the right. Edit, run and
// see the result without leaving the page.

import { action } from "../api.js";
import { actor, button, debounce, empty, fill, h, icon, iconButton, loading, menuButton, plural, problem, running, slug, time, toolNames, domainName } from "../dom.js";
import { askText } from "../dialogs.js";
import { schemaForm, sweepable } from "../form.js";
import { rules } from "../rules.js";
import { act, runHref, runPanel } from "../run.js";
import { describe, known, on, sortedRuns, state } from "../store.js";
import { toast } from "../notify.js";
import { confirm } from "../../vendor/uikit/js/dialog.js";

const clone = v => JSON.parse(JSON.stringify(v));
const PARTS = ["title", "description", "operation", "params", "sweep", "optimize", "convergence", "checks", "assumptions"];
const canon = s => JSON.stringify(PARTS.map(k => s[k] ?? null));

export default async function studyPage(ctx) {
  const { project, args, query } = ctx.route, isNew = ctx.route.name === "new";
  if (isNew && !query.get("op")) return catalogue(ctx);
  ctx.el.append(loading());
  let study, cap;
  try {
    study = isNew ? { format: "crimson-study/1", title: "", operation: query.get("op"), params: {} } : await action("study", { project, study: args[0] });
    cap = await describe(study.operation).catch(e => { if (e.code === "not_found") return null; throw e; });
  } catch (e) { return fill(ctx.el, problem(e), h("p.center", !isNew && h("a", { href: `#/p/${project}/file/studies/${args[0]}.json` }, "Open the study file"))); }
  if (ctx.signal.aborted) return;
  if (!cap) return fill(ctx.el, empty("study", `“${study.operation}” is not part of this Crimson`, "The study was made with an operation this version does not have.", h("a.ui-button", { href: `#/p/${project}/file/studies/${args[0]}.json` }, "Open the study file")));
  ctx.title(isNew ? cap.title : study.title || study.id);

  let saved = canon(study), lastRun = "", shown = "", showCtl = null;
  const dirty = () => canon(study) !== saved;
  const status = h("div.plan", { role: "status" }), saveBtn = button("Save", () => save(), { icon: "save" }), runBtn = button("Run", () => run(), { icon: "run", primary: true });
  const results = h("section.study-results", { "aria-label": "Newest run" });

  // ---------- parameters ----------
  const form = schemaForm({ schema: cap.form, value: study.params, signal: ctx.signal, project, onchange: v => { study.params = v; changed(); } });
  study.params = form.value();

  // ---------- sweep, search and convergence ----------
  const vary = h("div.vary");
  const metrics = () => {
    const seen = new Map((cap.metrics || []).map(m => [m.name, m]));
    for (const [name, m] of Object.entries(lastMetrics)) if (!seen.has(name)) seen.set(name, { name, unit: m.unit, description: m.description });
    return [...seen.values()];
  };
  let lastMetrics = {};
  const metricInput = (obj, key, label) => { const id = "mm" + key; return h("label.field", h("span.field-label", label), h("input.ui-input", { value: obj[key] || "", list: id, autocomplete: "off", oninput: e => { obj[key] = e.target.value; changed(); } }), h("datalist", { id }, metrics().map(m => h("option", { value: m.name }, m.description || "")))); };
  const parse = t => { const s = t.trim(), n = Number(s); return s === "" ? undefined : isNaN(n) ? s : n; };
  const small = (obj, key, label, ph) => h("label.field", h("span.field-label", label), h("input.ui-input", { value: obj[key] ?? "", placeholder: ph, autocomplete: "off", oninput: e => { const v = parse(e.target.value); if (v === undefined) delete obj[key]; else obj[key] = v; changed(); } }));
  const drawVary = () => {
    const mode = study.sweep ? "sweep" : study.optimize ? "optimize" : "one", params = sweepable(cap.form, study.params), numeric = params.filter(p => !p.schema.enum);
    const pick = (obj, list) => h("label.field", h("span.field-label", "Parameter"), h("select.ui-select", { onchange: e => { obj.param = e.target.value; const c = list.find(p => p.path === obj.param)?.schema.enum; if (obj === study.sweep && c) { study.sweep = { param: obj.param, values: [...c] }; drawVary(); } changed(); } }, !list.some(p => p.path === obj.param) && h("option", { value: obj.param }, obj.param || "Choose…"), list.map(p => h("option", { value: p.path, selected: p.path === obj.param }, p.title))));
    const set = m => {
      delete study.sweep; delete study.optimize; delete study.convergence;
      const p = numeric.find(x => x.own && parseFloat(x.value)) || numeric[0], [, n, own] = /^([-+\d.eE]+)\s*(.*)$/.exec(p?.value ?? "") || [], base = parseFloat(n) || 1;
      const at = k => { const v = p?.schema.type === "integer" ? Math.max(1, Math.round(base * k)) : +(base * k).toPrecision(4), u = own || p?.schema.unit; return u ? `${v} ${u}` : v; };
      if (m === "sweep") study.sweep = { param: p?.path || params[0]?.path || "", from: at(0.5), to: at(2), steps: 5 };
      if (m === "optimize") study.optimize = { param: p?.path || "", from: at(0.5), to: at(2), metric: metrics()[0]?.name || "", goal: "min", runs: 20 };
      drawVary(); changed();
    };
    const seg = h("div.seg", { role: "radiogroup", "aria-label": "How to run" }, [["one", "One run"], ["sweep", "Sweep"], ["optimize", "Optimise"]].map(([k, t]) => h("button", { type: "button", role: "radio", "aria-checked": String(mode === k), tabindex: mode === k ? 0 : -1, disabled: k !== "one" && !params.length, onclick: () => mode !== k && set(k) }, t)));
    seg.addEventListener("keydown", e => { const d = { ArrowRight: 1, ArrowLeft: -1 }[e.key]; if (!d) return; const b = [...seg.children], n = b[(b.indexOf(document.activeElement) + d + 3) % 3]; n.click(); vary.querySelector('[role=radio][aria-checked=true]')?.focus(); e.preventDefault(); });
    const w = study.sweep, o = study.optimize;
    let body = null;
    if (w) {
      const listed = Array.isArray(w.values);
      body = [h("div.fields", pick(w, params),
        h("label.field", h("span.field-label", "Values"), h("select.ui-select", { onchange: e => { if (e.target.value === "list") { w.values = [w.from, w.to].filter(x => x != null); delete w.from; delete w.to; delete w.steps; delete w.log; } else { const v = w.values || []; delete w.values; Object.assign(w, { from: v[0] ?? 1, to: v.at(-1) ?? 2, steps: Math.max(2, v.length), log: e.target.value === "log" || undefined }); if (!w.log) delete w.log; } drawVary(); changed(); } }, [["even", "Evenly spaced"], ["log", "Logarithmic"], ["list", "A list"]].map(([k, t]) => h("option", { value: k, selected: k === (listed ? "list" : w.log ? "log" : "even") }, t)))),
        listed ? h("label.field", { data: { wide: true } }, h("span.field-label", "List"), h("input.ui-input", { value: w.values.join(", "), placeholder: "1 mm, 2 mm, 5 mm", oninput: e => { w.values = e.target.value.split(/[,;]+/).map(parse).filter(x => x !== undefined); changed(); } }))
          : [small(w, "from", "From", "10 mm"), small(w, "to", "To", "50 mm"), small(w, "steps", "Points", "5")]),
        h("label.check", h("input", { type: "checkbox", checked: !!study.convergence, onchange: e => { if (e.target.checked) study.convergence = { metric: metrics()[0]?.name || "", size: "h" }; else delete study.convergence; drawVary(); changed(); } }), h("span", "Check convergence", h("span.field-hint", "The parameter is a resolution. Estimates the order of accuracy and the remaining error."))),
        study.convergence && h("div.fields", metricInput(study.convergence, "metric", "Metric that should settle"), h("label.field", h("span.field-label", "Finer means"), h("select.ui-select", { onchange: e => { study.convergence.size = e.target.value; changed(); } }, h("option", { value: "h", selected: study.convergence.size !== "n" }, "smaller values (element size)"), h("option", { value: "n", selected: study.convergence.size === "n" }, "larger values (element count)"))))];
    } else if (o) body = [h("div.fields", pick(o, numeric), metricInput(o, "metric", "Metric"), h("label.field", h("span.field-label", "Goal"), h("select.ui-select", { onchange: e => { o.goal = e.target.value; if (o.goal !== "target") delete o.target; drawVary(); changed(); } }, [["min", "As small as possible"], ["max", "As large as possible"], ["target", "Hit a target"]].map(([k, t]) => h("option", { value: k, selected: k === o.goal }, t)))), o.goal === "target" && small(o, "target", "Target", "5 mm"), small(o, "from", "From", ""), small(o, "to", "To", ""), small(o, "runs", "At most this many runs", "20")), h("p.field-hint", "Golden-section search. It expects one best point between the limits.")];
    fill(vary, seg, body);
  };

  // ---------- checks and notes ----------
  const checks = study.checks || [];
  const checkRules = rules({ list: checks, metrics, onchange: () => changed() });
  const notes = h("textarea.ui-textarea", { rows: 2, "aria-label": "Description", placeholder: "What this study is for", value: study.description || "", oninput: () => { study.description = notes.value || undefined; changed(); } });
  const assume = h("textarea.ui-textarea", { rows: 3, "aria-label": "Assumptions, one per line", placeholder: "One assumption per line", value: (study.assumptions || []).join("\n"), oninput: () => { const l = assume.value.split("\n").map(x => x.trim()).filter(Boolean); study.assumptions = l.length ? l : undefined; changed(); } });

  // ---------- validation ----------
  const request = () => {
    const r = { project, operation: study.operation, params: study.params, sweep: study.sweep, optimize: study.optimize, convergence: study.convergence, checks: usable() };
    for (const k of Object.keys(r)) if (r[k] === undefined) delete r[k];
    return r;
  };
  const usable = () => { const l = checks.filter(c => c.metric); return l.length ? l : undefined; };
  let checking = null, okay = true;
  const validate = debounce(async () => {
    checking?.abort();
    const lack = form.missing();
    if (lack.length) {
      okay = false;
      form.error(null);
      status.dataset.tone = "muted";
      fill(status, icon("info"), h("span.muted", `Still needed: ${lack.join(", ")}`));
      return buttons();
    }
    checking = new AbortController();
    try {
      const plan = await action("validate", isNew || dirty() ? request() : { project, study: study.id }, { signal: checking.signal });
      okay = true;
      form.error(null); form.resolved(plan.resolved);
      const inputs = Object.keys(plan.inputs || {}).length;
      fill(status, plan.missing?.length ? [icon("warning"), h("span", `Needs ${toolNames(plan.missing)}. `, h("a", { href: "#/tools" }, "How to install it"))] : [icon("check"), h("span.muted", `Ready: ${plural(plan.runs, "run")}${inputs ? `, ${plural(inputs, "input file")}` : ""}`)]);
      status.dataset.tone = plan.missing?.length ? "warn" : "ok";
      if (plan.agentWrote?.length) { status.dataset.tone = "warn"; status.lastElementChild.append(h("br"), h("span", "This runs code. An agent was the last to write ", plan.agentWrote.slice(0, 4).map((f, i) => [i > 0 && ", ", h("a", { href: `#/p/${project}/file/${f}` }, f)]), plan.agentWrote.length > 4 && ` and ${plan.agentWrote.length - 4} more`, ". Read it before you run it.")); }
      if (plan.missing?.length) okay = false;
    } catch (e) {
      if (e.name === "AbortError") return;
      okay = false;
      const m = /^(?:sweep value [^:]*: |optimize bound [^:]*: )?([\w.[\]]+): (.*)$/s.exec(e.message), hit = m && form.error(m[1], m[2]);
      if (!hit) form.error(null);
      status.dataset.tone = "bad";
      fill(status, icon("error"), h("span", hit ? `Fix “${m[1]}”: ${m[2]}` : e.message));
    }
    buttons();
  }, 300);
  const changed = () => {
    if (checks.length) study.checks = checks; else delete study.checks;
    buttons(); validate();
  };
  const buttons = () => {
    const d = dirty();
    ctx.dirty = d;
    saveBtn.disabled = !d && !isNew;
    fill(saveBtn, icon("save"), h("span", isNew ? "Save as study" : d ? "Save" : "Saved"));
    const verb = study.sweep ? "sweep" : study.optimize ? "optimise" : "run";
    fill(runBtn, icon("run"), h("span", d && !isNew ? `Save and ${verb}` : verb.replace(/^./, c => c.toUpperCase())));
    runBtn.disabled = !okay;
  };

  const save = async () => {
    try {
      let name = study.id;
      if (isNew) { const t = await askText({ title: "Save as a study", label: "Title", value: study.title || cap.title, ok: "Save study", hint: "Saved as a JSON file in studies/." }); if (!t) return false; study.title = t; name = unique(slug(t)); }
      const def = clone({ ...study, id: undefined, checks: usable() });
      await action("save_study", { project, study: name, definition: def });
      saved = canon(study); ctx.dirty = false;
      if (isNew) location.replace(`#/p/${project}/study/${name}`); else buttons();
      return true;
    } catch (e) { toast(e.message, { tone: "danger" }); return false; }
  };
  const unique = n => { const has = x => state.project?.studies?.some(s => s.id === x); let k = n, i = 2; while (has(k)) k = `${n}-${i++}`; return k; };
  const run = async () => {
    if (runBtn.disabled) return;
    if (!isNew && dirty() && !await save()) return;
    runBtn.setAttribute("aria-busy", "true");
    try {
      const r = await action("run", isNew ? { ...request(), title: cap.title } : { project, study: study.id });
      state.runs.set(r.id, state.runs.get(r.id) || r);
      lastRun = r.id; showRun(r.id);
      if (matchMedia("(max-width: 900px)").matches) results.scrollIntoView({ block: "start", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
    } catch (e) { toast(e.message, { tone: "danger" }); }
    runBtn.removeAttribute("aria-busy");
  };

  // ---------- results ----------
  const mine = () => sortedRuns().filter(s => s.study === study.id && !isNew && !s.parent);
  const showRun = id => {
    if (id === shown) return;
    showCtl?.abort();
    shown = id;
    if (!id) return fill(results, empty("plot", "No result yet", "Press Run (Ctrl+Enter). The result appears here."));
    showCtl = new AbortController();
    ctx.signal.addEventListener("abort", () => showCtl.abort());
    const list = mine(), s = state.runs.get(id);
    const picker = list.length > 1 ? h("select.ui-select.mini", { "aria-label": "Which run to show", onchange: e => showRun(e.target.value) }, list.slice(0, 40).map(r => h("option", { value: r.id, selected: r.id === id }, `${new Date(r.created).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })}, ${r.actor?.kind === "person" ? "you" : r.actor?.id || r.actor?.kind}`))) : null;
    fill(results, h("header.results-head", h("h2", id === list[0]?.id || isNew ? "Newest run" : "Earlier run"), s && [actor(s.actor), !picker && time(s.created)], picker, h("span.grow"), h("a.ui-button", { href: runHref(project, id), data: { size: "sm", variant: "quiet" } }, icon("panel"), "Full record")),
      runPanel(project, id, { signal: showCtl.signal, compact: true, onrecord: r => { if (r.metrics) lastMetrics = r.metrics; } }).el);
  };
  on("runs", () => { const n = mine()[0]; if (n && n.id !== lastRun) { lastRun = n.id; showRun(n.id); } }, ctx.signal);
  on("project", () => { if (!shown && mine()[0]) showRun(mine()[0].id); }, ctx.signal);
  on("operations", () => validate(), ctx.signal);
  if (!isNew) on("activity", async a => { // an agent may edit the same study
    if (a.error || a.action !== "save_study" || a.project !== project || !a.summary?.includes(study.id)) return;
    const s = await action("study", { project, study: study.id }).catch(() => null);
    if (!s || canon(s) === canon(study)) return;
    if (dirty()) toast("This study was changed elsewhere. Saving replaces that version.", { action: { label: "Load it", onAction: () => ctx.reload(true) } }); else ctx.reload(true);
  }, ctx.signal);

  const title = h("input.title-input", { value: study.title || (isNew ? cap.title : study.id), "aria-label": "Study title", readonly: isNew || null, oninput: () => { study.title = title.value; changed(); } });
  const sec = (t, open, ...kids) => h("details.sec", { open }, h("summary", t), kids);
  fill(ctx.el, h("div.page.study",
    h("div.study-form", { onkeydown: e => { if (e.key === "Enter" && e.target.matches("input") && !e.ctrlKey && !e.metaKey) validate(); } },
      h("header.page-head.slim", h("div.grow", title, h("div.meta", h("span", cap.title), h("code", cap.id), cap.risk && h("span.tag", { data: { tone: "warn" }, title: cap.risk === "hardware" ? "Touches a physical device" : "Agents need your approval to run it" }, cap.risk === "hardware" ? "hardware" : "runs code"))),
        !isNew && menuButton(iconButton("more", "More", null, { data: { uiAlign: "end" } }), "Study", () => [
          { label: "Duplicate", icon: "copy", run: async () => { const t = await askText({ title: "Duplicate study", label: "Title of the copy", value: `${study.title || study.id} copy`, ok: "Duplicate" }); if (!t) return; const n = unique(slug(t)); try { await action("save_study", { project, study: n, definition: clone({ ...study, id: undefined, title: t }) }); location.hash = `#/p/${project}/study/${n}`; } catch (e) { toast(e.message, { tone: "danger" }); } } },
          { label: "Edit as JSON", icon: "code", run: () => { location.hash = `#/p/${project}/file/studies/${study.id}.json`; } },
          { label: "Delete study", icon: "trash", danger: true, run: async () => { if (!await confirm({ title: "Delete this study?", body: "Its runs are kept.", confirmLabel: "Delete study", tone: "danger" })) return; try { await action("delete_file", { project, path: `studies/${study.id}.json` }); ctx.dirty = false; location.hash = `#/p/${project}`; } catch (e) { toast(e.message, { tone: "danger" }); } } },
        ])),
      cap.summary && h("p.muted.small", cap.summary),
      sec("Parameters", true, form.el),
      sec("Runs", true, vary),
      sec(`Checks`, true, h("p.field-hint", "Rules every run of this study is judged by."), checkRules.el),
      sec("Notes", !!(study.description || study.assumptions?.length), h("label.field", h("span.field-label", "Description"), notes), h("label.field", h("span.field-label", "Assumptions"), assume), cap.assumptions?.length > 0 && h("div", h("p.field-label", "Built into this operation"), h("ul.plain", cap.assumptions.map(a => h("li", icon("info"), h("span", a)))))),
      h("footer.study-foot", status, h("div.row", saveBtn, runBtn))),
    results));
  drawVary(); buttons(); validate();
  showRun(isNew ? "" : (lastRun = mine()[0]?.id || ""));
  if (!shown) fill(results, empty("plot", "No result yet", "Press Run (Ctrl+Enter). The result appears here."));
  ctx.keys = { save, run, cancel: () => { const s = state.runs.get(shown); if (s && running(s.status)) act.cancel(project, shown); } };
}

function catalogue(ctx) {
  const { project } = ctx.route, list = h("div.stack");
  ctx.title("New study");
  let settled = false;
  known().then(() => { settled = true; if (!ctx.signal.aborted) draw(q.value.toLowerCase().trim()); });
  const draw = (q = "") => {
    if (!settled && !state.operations.length) return fill(list, loading("Looking for solvers"));
    const ops = state.operations.filter(o => `${o.id} ${o.title} ${o.summary} ${o.domain}`.toLowerCase().includes(q)), by = new Map();
    for (const o of ops) (by.get(o.domain) || by.set(o.domain, []).get(o.domain)).push(o);
    fill(list, [...by].map(([d, l]) => h("section", h("h2", domainName(d)), h("ul.rows", l.map(o => h("li", h("a.row-link", { href: `#/p/${project}/new?op=${encodeURIComponent(o.id)}` }, icon(o.missing?.length ? "warning" : "study"), h("span.row-text", h("b", o.title), h("span.muted.small", o.summary)), o.missing?.length ? h("span.muted.small", `needs ${toolNames(o.missing)}`) : o.risk && h("span.tag", { data: { tone: "warn" } }, o.risk === "hardware" ? "hardware" : "runs code"))))))),
      !ops.length && empty("search", state.operations.length ? "Nothing matches" : "No operations available", state.operations.length ? "Try another word, such as beam, filter or flow." : "This build of Crimson has no solver adapters."));
  };
  const q = h("input.ui-input", { type: "search", placeholder: "Search operations", "aria-label": "Search operations", oninput: () => draw(q.value.toLowerCase().trim()) });
  ctx.el.append(h("div.page.narrow", h("header.page-head", h("h1", "New study"), h("div.row", h("a", { href: "#/tools" }, "Tools on this computer"))), q, list));
  on("operations", () => draw(q.value.toLowerCase().trim()), ctx.signal);
  draw();
  if (matchMedia("(pointer: fine)").matches) q.focus();
}
