// Approvals, activity, tools and requirements.

import { action } from "../api.js";
import { actor, button, copy, empty, plural, fill, h, icon, loading, problem, time, toolNames, domainName } from "../dom.js";
import { hash, runHref } from "../run.js";
import { dialog, input } from "../dialogs.js";
import { rules } from "../rules.js";
import { describe, isOwner, loadApprovals, loadOperations, on, operation, state } from "../store.js";
import { toast } from "../notify.js";
import { confirm } from "../../vendor/uikit/js/dialog.js";
import { requirement } from "./overview.js";

const RISK = { code: ["Runs code", "This can run a program on your computer, inside Crimson's sandbox."], owner: ["Your decision", "Agents cannot do this themselves, so they ask you."], hardware: ["Touches hardware", "This sends commands to a physical device."], destructive: ["Deletes", "This removes something from the project."], write: ["Changes files", ""] };
const projectName = id => state.projects.find(p => p.id === id)?.name || id;

export function approvals(ctx) {
  ctx.title("Approvals");
  const list = h("div.stack"), old = h("ul.rows.small-rows"), cards = new Map();
  ctx.el.append(h("div.page.narrow", h("header.page-head", h("div", h("h1", "Approvals"), h("p.muted", "Agents ask here before they run code, touch hardware, delete something or change what is yours to decide. ", h("a", { href: "#/agents" }, "What each agent may do")))), list, h("details.sec", { ontoggle: e => e.target.open && past() }, h("summary", "Decided earlier"), old)));
  const decide = async (a, yes, el) => {
    el.dataset.busy = "true";
    for (const b of el.querySelectorAll("button")) b.disabled = true;
    try {
      const r = await action(yes ? "approve" : "deny", { id: a.id });
      if (r.error) toast(`Approved, but it did not run: ${r.error}`, { tone: "danger" });
      else if (r.secret) showToken(r.result?.agent, r.secret);
      else toast(yes ? "Approved" : "Denied", r.run ? { action: { label: "Watch the run", onAction: () => { location.hash = runHref(a.project, r.run); } } } : {});
    } catch (e) { toast(e.message, { tone: "danger" }); }
    loadApprovals().catch(() => {});
  };
  const card = a => {
    const [label, why] = RISK[a.risk] || [a.risk, ""], args = { ...a.args };
    delete args.project; delete args.code; delete args.full; // how much of the result the caller wants
    const change = a.change, op = operation(args.operation), el = h("article.approval", { "aria-label": a.summary, tabindex: -1 },
      h("header", actor({ kind: a.actorKind, id: a.actorId, via: a.via }), h("span", "wants to"), h("b", { run: "run", retry: "run again", rerun: "reproduce", kernel_run: "run code in the notebook", delete_file: "delete a file", delete_run: "delete a run", cancel: "stop a run", project_open: "open a folder", project_forget: "remove a project from the list", project_trust: "change who may run code", save_settings: "change settings", agent_set: "change what an agent may do", agent_token: "make a token", agent_revoke: "revoke a token" }[a.action] || a.action.replace(/_/g, " ")), h("span.grow"), h("span.tag", { data: { tone: "warn" } }, label), time(a.created)),
      change ? h("p", change[0]) : h("p", op ? op.title : a.summary.replace(a.action + " ", "").replace(/^\S+$/, x => x === a.action ? "In the notebook" : x), a.project && h("span.muted", ` in ${projectName(a.project)}`)), change?.length > 1 && h("ul.change", change.slice(1).map(x => h("li", x))), why && h("p.muted.small", why),
      !change && Object.keys(args).length > 0 && h("details", { open: true }, h("summary", "What it asked for"), h("pre.output", JSON.stringify(args, null, 2))),
      a.preview?.map(p => h("details", { open: a.preview.length < 3 }, h("summary", h("span.mono", !a.inputs?.[p.path] && { code: "Code", request: "What the study or earlier run holds" }[p.path] || p.path)), a.inputs?.[p.path] && h("p.muted.small", "SHA-256 ", hash(a.inputs[p.path])), h("pre.output", p.text), p.truncated && h("p.muted.small", "Only the beginning is shown. ", a.project && a.inputs?.[p.path] && h("a", { href: `#/p/${a.project}/file/${p.path}` }, "Open the whole file")))),
      a.inputs && h("p.muted.small", "Approval holds for exactly these file contents. If a file changes first, nothing runs."),
      isOwner() ? h("footer.row", button("Approve", () => decide(a, true, el), { icon: "check", primary: true, small: false }), button("Deny", () => decide(a, false, el), { small: false })) : h("p.muted", "Only the owner can decide."));
    return el;
  };
  const draw = () => {
    for (const [id, c] of cards) if (!state.approvals.some(a => a.id === id)) { c.el.remove(); cards.delete(id); }
    for (const a of state.approvals) {
      // A card drawn before the operations arrived lacks the title: draw it again.
      const named = !!operation(a.args?.operation), was = cards.get(a.id);
      if (!was || was.named !== named) cards.set(a.id, { el: card(a), named });
    }
    fill(list, state.approvals.length ? state.approvals.map(a => cards.get(a.id).el) : empty("shield", "Nothing is waiting", "New requests appear here and at the top of every page."));
  };
  const past = async () => { try { const all = (await action("approvals", { status: "all" })).filter(a => a.status !== "pending"); fill(old, all.length ? all.slice(0, 100).map(a => h("li", h("span.status", { data: { tone: a.status === "approved" ? "ok" : "muted" } }, icon(a.status === "approved" ? "check" : a.status === "denied" ? "close" : "timer"), a.status.replace(/^./, c => c.toUpperCase())), h("span.row-text", h("span", a.summary, a.project && h("span.muted", ` in ${projectName(a.project)}`)), a.error && h("span.bad.small", a.error)), actor({ kind: a.actorKind, id: a.actorId }), a.run && a.project ? h("a", { href: runHref(a.project, a.run) }, "Run") : null, time(a.decided || a.created))) : h("li.muted", "Nothing yet.")); } catch (e) { fill(old, h("li", e.message)); } };
  on("approvals operations projects", draw, ctx.signal);
  draw();
}

const VERB = { run: "started a run", retry: "ran again", rerun: "reproduced a run", cancel: "cancelled a run", pause: "paused a run", resume: "resumed a run", delete_run: "deleted a run", write_file: "wrote", delete_file: "deleted", save_study: "saved the study", save_requirements: "changed the requirements", project_create: "created a project", project_open: "opened a folder", project_forget: "removed a project from the list", project_trust: "changed who may run code", report: "wrote a report", export: "exported a run", git_commit: "committed", git_init: "started tracking changes", kernel_run: "ran a cell", kernel_reset: "cleared variables", kernel_interrupt: "stopped a cell", migrate: "added project files", decide_approval: "decided", file_restore: "put an earlier version back", agent_set: "changed what an agent may do:", agent_token: "made a token for", agent_revoke: "revoked the token of", save_settings: "changed settings", approval_withdraw: "took a request back", validate: "checked a setup", project: "looked at the project", projects: "listed projects" };
export async function activity(ctx) {
  ctx.title("Activity");
  const list = h("ul.rows.small-rows.feed", loading()), f = { project: ctx.route.query.get("project") || "", who: "" };
  let all = [];
  const select = (label, key, opts, reload) => h("select.ui-select.mini", { "aria-label": label, onchange: e => { f[key] = e.target.value; reload ? load() : draw(); } }, opts.map(([v, t]) => h("option", { value: v, selected: v === f[key] }, t)));
  const draw = () => {
    const show = all.filter(a => (!f.who || a.actor?.startsWith(f.who)) && (!f.project || a.project === f.project));
    fill(list, show.length ? show.slice(0, 400).map(a => {
      const rest = (a.summary || "").replace(new RegExp("^" + a.action + " ?"), ""), path = /^(write_file|save_study)$/.test(a.action) && rest;
      return h("li", { data: { error: a.error ? "1" : null } }, actor(a.actor), h("span.row-text", h("span", rest.startsWith("waiting for approval") ? "asked for approval: " + rest.replace("waiting for approval: ", "") : [VERB[a.action] || (rest ? "" : a.action.replace(/_/g, " ")), " ", path && a.project ? h("a", { href: a.action === "write_file" ? `#/p/${a.project}/file/${rest}` : `#/p/${a.project}/study/${rest}` }, rest) : h("span.muted", rest)], a.project && !f.project && h("span.muted", ` in ${projectName(a.project)}`)), a.error && h("span.bad.small", a.error)), a.run && a.project && h("a", { href: runHref(a.project, a.run) }, "Run"), time(a.time));
    }) : empty("pulse", "Nothing here yet", "Everything you and your agents change is listed here."));
  };
  const load = async () => { try { all = await action("activity", { limit: 400, ...(f.project ? { project: f.project } : {}) }); draw(); } catch (e) { fill(list, problem(e, load)); } };
  ctx.el.append(h("div.page.narrow", h("header.page-head", h("h1", "Activity"), h("div.row", select("Project", "project", [["", "All projects"], ...state.projects.map(p => [p.id, p.name])], true), select("Who", "who", [["", "Anyone"], ["person", "You"], ["agent", "Agents"]]))), list));
  on("activity", a => { if (a?.action) { all.unshift(a); draw(); } }, ctx.signal);
  on("reset", load, ctx.signal);
  await load();
}

const PACK = { installed: ["Ready", "ok", "check"], available: ["Not unpacked", "warn", "dash"], outdated: ["Older version", "warn", "timer"], installing: ["Unpacking", "live", "timer"], missing: ["Not here", "muted", "dash"] };
const mb = n => n >= 1e9 ? `${(n / 1e9).toFixed(1)} GB` : `${Math.round(n / 1e6)} MB`;

// The solver packs that came with Crimson.
function packs(ctx, changed) {
  const list = h("ul.rows.tools.packs"), all = button("Unpack all", () => install(), { icon: "download" }), head = h("div.pack-head", h("h2", "Solver packs"), all);
  const box = h("section", { hidden: true }, head, h("p.muted", "Programs that came with Crimson, kept in your own data folder. Nothing is downloaded."), list);
  let now = [];
  const install = async (name, repair) => {
    try { await action("pack_install", { ...(name ? { names: [name] } : {}), ...(repair ? { repair } : {}), wait: 0 }); await load(); } catch (e) { toast(e.message, { tone: "danger" }); }
  };
  const verify = async (name, b) => {
    b.setAttribute("aria-busy", "true"); b.disabled = true;
    try { const r = await action("pack_verify", { name }); toast(r.ok ? `All ${r.files} files of ${name} are intact` : r.problem, r.ok ? {} : { tone: "danger", action: { label: "Repair", onAction: () => install(name, true) } }); } catch (e) { toast(e.message, { tone: "danger" }); }
    b.removeAttribute("aria-busy"); b.disabled = false;
  };
  const remove = async (name, version) => {
    if (!await confirm({ title: version ? "Delete the old version?" : `Delete the ${name} pack?`, body: version ? "The version in use stays." : "Studies that need its programs stop working until you unpack it again. Your projects are not touched.", confirmLabel: "Delete", tone: "danger" })) return;
    try { await action("pack_remove", { name, ...(version ? { version } : {}) }); toast("Deleted"); await load(); changed(); } catch (e) { toast(e.message, { tone: "danger" }); }
  };
  const draw = () => {
    box.hidden = !now.some(p => p.state !== "missing");
    all.hidden = !now.some(p => p.state === "available" || p.state === "outdated") || now.some(p => p.state === "installing");
    fill(list, now.map(p => {
      const [word, tone, sign] = PACK[p.state] || PACK.missing, step = p.progress;
      return h("li", { data: { pack: p.name } }, h("span.status", { data: { tone } }, icon(sign), word),
        h("span.row-text", h("span", h("b", p.title), h("span.muted", ` ${p.installed || p.version}`), h("span.muted.small", `  ${mb(p.installed_bytes)}`)), h("span.muted.small", p.summary),
          p.licenses?.length && h("details.small", h("summary", `${p.components} components, ${p.licenses.length} licences`), h("p.muted", p.licenses.join(", ")), h("p.muted", h("code", p.path), ". The licence texts are in share/licenses there.")),
          p.problem && h("span.bad.small", p.problem), p.state === "missing" && h("span.muted.small", "Its file did not come with this copy of Crimson."),
          step && [h("div.progress", { role: "progressbar", "aria-label": `Unpacking ${p.title}`, "aria-valuenow": Math.round(step.done * 100), "aria-valuemin": 0, "aria-valuemax": 100 }, h("div", { style: { width: `${step.done * 100}%` } })), h("span.muted.small", `${step.phase} ${Math.round(step.done * 100)}%`)]),
        h("span.row", p.state === "available" && button("Unpack", () => install(p.name)), p.state === "outdated" && p.file && button("Update", () => install(p.name)),
          p.path && !step && (() => { const b = button("Verify", () => verify(p.name, b), { quiet: true }); return b; })(),
          p.old_versions?.length > 0 && button("Delete old", () => remove(p.name, p.old_versions[0]), { quiet: true }),
          p.path && !step && button("Delete", () => remove(p.name), { quiet: true })));
    }));
  };
  const load = async () => { try { const r = await action("packs"); if (!ctx.signal.aborted) { now = r.packs || []; draw(); } } catch { box.hidden = true; } };
  on("packs", d => {
    if (d?.finished) { load(); changed(); return; }
    const p = now.find(x => x.name === d?.pack);
    if (!p) return;
    p.state = "installing"; p.progress = d; draw();
  }, ctx.signal);
  load();
  return box;
}

// ---------- agents ----------
const LEVELS = [["read", "Read only", "Looks at projects, runs and files."], ["edit", "Edit files", "Also changes files, studies and reports. What it replaces can be put back."], ["run", "Run safe work", "Also runs simulations and analyses, and asks before it runs code."], ["code", "Run code unasked", "Also runs scripts without asking, in the chosen projects only."]];

function showToken(agent, token) {
  dialog({ title: `Token for ${agent || "the agent"}`, ok: "", body: [h("p", "This is shown once. Give it to the agent as ", h("code", "CRIMSON_TOKEN"), ". Whoever has it can act as this agent."), h("code.token", token), h("div.row", button("Copy", () => copy(token, ok => toast(ok ? "Token copied" : "The browser refused to copy.")), { icon: "copy", primary: true }))] });
}

export async function agents(ctx) {
  ctx.title("Agents");
  const list = h("div.stack", loading()), sol = state.session?.mode === "sol", open = new Set();
  const label = a => a.name || (a.agent.length > 24 ? `${a.kind === "app" ? "App" : "Agent"} ${a.agent.slice(0, 8)}` : a.agent);
  const load = async () => {
    try {
      const r = await action("agents");
      if (ctx.signal.aborted) return;
      fill(list, r.agents.length ? r.agents.map(card) : empty("agent", "No agent has been here yet", sol ? "Agents and apps that use Crimson through Sol appear here after their first call." : "Give an agent a token, or start “crimson mcp” for it."));
    } catch (e) { fill(list, problem(e, load)); }
  };
  const newToken = async agent => { const r = await action("agent_token", { agent }); showToken(r.agent, r.token); await load(); };
  const addAgent = () => {
    const f = input("Name", { placeholder: "helper", maxlength: 32 }, "Lower-case letters, digits, - and _");
    dialog({ title: "Add an agent", ok: "Make its token", body: [f.el, h("p.muted.small", "It starts with safe runs in all projects. You can change that in the list.")], onsubmit: () => newToken(f.input.value.trim()) });
    f.input.focus();
  };
  const revoke = a => dialog({ title: `Revoke the token of ${label(a)}?`, ok: "Revoke", body: h("p", "It is signed out at once and its waiting requests are dropped. Runs that it started go on."), onsubmit: async () => { await action("agent_revoke", { agent: a.agent }); toast("Token revoked"); await load(); } });
  const card = a => {
    const id = `${a.kind} ${a.agent}`, mine = new Set((a.projects || []).map(p => p.id));
    const radio = (group, value, checked) => h("input", { type: "radio", name: `${group} ${id}`, value, checked, onchange: sync });
    const levels = LEVELS.map(([v]) => radio("level", v, a.level === v)), all = radio("projects", "all", a.allProjects), some = radio("projects", "some", !a.allProjects);
    const known = [...state.projects, ...(a.projects || []).filter(p => !state.projects.some(x => x.id === p.id))];
    const boxes = known.map(p => h("input", { type: "checkbox", value: p.id, checked: mine.has(p.id), onchange: sync }));
    const choice = (box, title, hint, mono) => h("label.choice", box, h("span", title, hint && h(mono ? "span.field-hint.mono" : "span.field-hint", hint)));
    const picked = h("div.choices.picked", known.length ? known.map((p, i) => choice(boxes[i], p.name, p.path, true)) : h("p.muted", "There are no projects yet."));
    const limit = (title, value, max) => input(title, { type: "number", min: 0, max, step: "any", value: value || "", placeholder: "No limit", oninput: sync });
    const jobs = limit("Jobs at once", a.maxJobs, 1000), mins = limit("Minutes for one run", a.maxTimeSeconds / 60, 10080), name = input("Your name for it", { maxlength: 60, value: a.name || "", oninput: sync });
    const note = h("p.field-error", { role: "alert", hidden: true }), save = button("Save", () => send(), { icon: "save", primary: true });
    const level = () => levels.find(x => x.checked).value, chosen = () => boxes.filter(x => x.checked).map(x => x.value);
    function sync() {
      all.disabled = level() === "code";
      if (all.disabled) some.checked = true;
      picked.hidden = !some.checked;
      const none = all.disabled && !chosen().length;
      note.textContent = none ? "Choose the projects in which it may run code." : ""; note.hidden = !none;
      save.disabled = none;
    }
    async function send() {
      save.disabled = true;
      try {
        await action("agent_set", { agent: a.agent, kind: a.kind, level: level(), projects: all.checked ? ["*"] : chosen(), max_jobs: Math.round(+jobs.input.value) || 0, max_time: (+mins.input.value || 0) * 60, name: name.input.value.trim() });
        toast("Saved");
        await load();
      } catch (e) { note.textContent = e.message; note.hidden = false; save.disabled = false; }
    }
    const tokens = (a.tokens || []).filter(t => !t.session), sessions = (a.tokens || []).length - tokens.length;
    const form = h("form.agent-form", { onsubmit: e => { e.preventDefault(); if (!save.disabled) send(); } },
      h("fieldset.choices", h("legend", "It may"), LEVELS.map(([, t, hint], i) => choice(levels[i], t, hint))),
      h("fieldset.choices", h("legend", "Projects"), choice(all, "All projects"), choice(some, "Only these", "It is not told that others exist."), picked),
      h("div.fields", jobs.el, mins.el, name.el), note, h("div.row", save),
      a.kind === "agent" && !sol ? h("div.setting", h("span", h("b", "Token"), h("span.field-hint", tokens.length ? ["Made ", time(tokens[0].created)] : "It has none.", sessions > 0 && ` ${plural(sessions, "session")} of crimson mcp.`)), h("div.row", button(tokens.length ? "Replace" : "Make one", () => newToken(a.agent).catch(e => toast(e.message, { tone: "danger" }))), a.tokens?.length > 0 && button("Revoke", () => revoke(a), { danger: true })))
        : h("p.muted.small", a.kind === "app" ? "Another app of yours. Sol signs it in, and you remove it there." : "Sol signs it in, and you revoke it there."));
    const el = h("details.agent", { open: open.has(id), ontoggle: () => { el.open ? open.add(id) : open.delete(id); } },
      h("summary", icon(a.kind === "app" ? "folder" : "agent"), h("span.row-text", h("b", label(a)), h("span.muted.small", [LEVELS.find(l => l[0] === a.level)[1], a.allProjects ? "all projects" : a.projects?.map(p => p.name).join(", ") || "no projects", a.maxJobs && `${plural(a.maxJobs, "job")} at once`, a.maxTimeSeconds && `runs up to ${+(a.maxTimeSeconds / 60).toFixed(1)} min`].filter(Boolean).join(" · "))),
        a.waiting > 0 && h("a.tag", { href: "#/approvals", data: { tone: "warn" } }, `${a.waiting} waiting`), a.seen && h("span.muted.small.hide-narrow", "Seen ", time(a.seen)), icon("chevron-down")), form);
    sync(); save.disabled = true;
    return el;
  };
  ctx.el.append(h("div.page.narrow", h("header.page-head", h("div", h("h1", "Agents"), h("p.muted", "What agents and other apps may do here. Hardware, deleting and what is yours to decide always ask you.")), isOwner() && !sol && button("Add an agent", addAgent, { icon: "plus" })), list));
  // Another window may change this; an open form keeps what is typed in it.
  on("activity", a => { if (/^(agent_|project_forget)/.test(a?.action || "") && !list.querySelector("details[open]")) load(); }, ctx.signal);
  await load();
}

const SYSTEMS = { apt: "Ubuntu and Debian", pacman: "Arch", other: "Other" };
export async function tools(ctx) {
  ctx.title("Tools");
  const body = h("div.stack", loading("Looking for solvers"));
  const load = async refresh => {
    again.setAttribute("aria-busy", "true");
    try {
      const [t] = await Promise.all([action("tools", { refresh: !!refresh }), refresh && loadOperations()]);
      if (ctx.signal.aborted) return;
      const by = new Map();
      for (const x of t.tools || []) (by.get(x.domain || "other") || by.set(x.domain || "other", []).get(x.domain || "other")).push(x);
      const blocked = state.operations.filter(o => o.missing?.length);
      fill(body, h("dl.kv.wide", h("div", h("dt", "Isolation"), h("dd", t.sandbox)), h("div", h("dt", "Computer"), h("dd", `${t.os} ${t.arch}, ${t.cpus} processors`)), h("div", h("dt", "Crimson"), h("dd", t.version))),
        !t.tools?.length && empty("wrench", "This build knows no solvers", "Operations and their tools appear here when adapters are built in."),
        [...by].map(([d, l]) => h("section", h("h2", domainName(d)), h("ul.rows.tools", l.sort((a, b) => b.found - a.found || a.name.localeCompare(b.name)).map(x => h("li", h("span.status", { data: { tone: x.found ? "ok" : "muted" } }, icon(x.found ? "check" : "dash"), x.found ? "Found" : "Not found"),
          h("span.row-text", h("span", h("b", x.name), x.version && h("span.muted", ` ${x.version}`), x.license && h("span.muted.small", `  ${x.license}`)), x.found ? h("span.muted.small.mono", x.path) : [x.pack && h("span.muted.small", `In the ${x.pack} pack.`), x.problem && h("span.muted.small", x.problem), Object.entries(x.install || {}).map(([m, c]) => { return h("span.cmd", h("span.muted.small", `${SYSTEMS[m] || m}: `), h("code", c), h("button.ui-button.ui-icon-button", { type: "button", "aria-label": `Copy: ${c}`, data: { variant: "quiet", size: "sm" }, onclick: () => copy(c, ok => toast(ok ? "Command copied" : "The browser refused to copy.")) }, icon("copy"))); })]),
          x.homepage && h("a.small", { href: x.homepage, target: "_blank", rel: "noreferrer noopener" }, "Website")))))),
        blocked.length > 0 && h("section", h("h2", "Waiting for a tool"), h("p.muted", "Everything else works without these."), h("ul.rows", blocked.map(o => h("li", h("span.row-text", h("b", o.title), h("span.muted.small", o.summary)), h("span.muted.small", `needs ${toolNames(o.missing)}`))))),
        state.kernels.length > 0 && h("section", h("h2", "Notebook languages"), h("ul.rows", state.kernels.map(k => h("li", h("span.status", { data: { tone: k.missing ? "muted" : "ok" } }, icon(k.missing ? "dash" : "check"), k.missing ? "Not ready" : "Ready"), h("span.row-text", h("b", k.title), k.missing && h("span.muted.small", k.missing)))))));
    } catch (e) { fill(body, problem(e, () => load())); }
    again.removeAttribute("aria-busy");
  };
  const again = button("Look again", () => load(true), { icon: "refresh" });
  const prefs = h("section");
  ctx.el.append(h("div.page.narrow", h("header.page-head", h("div", h("h1", "Tools"), h("p.muted", "Solvers on the computer running Crimson. Crimson downloads nothing and changes nothing outside its own folders.")), again), packs(ctx, () => load(true)), body, prefs));
  if (isOwner()) settings(prefs).catch(e => fill(prefs, problem(e, () => settings(prefs))));
  await load();
}

async function settings(box) {
  const s = await action("settings");
  const save = async (change, undo) => { try { await action("save_settings", change); toast("Saved"); } catch (e) { undo?.(); toast(e.message, { tone: "danger" }); } };
  const row = (title, hint, control) => h("div.setting", h("label", { for: control.id }, h("b", title), h("span.field-hint", hint)), control);
  const remote = h("input", { id: "set-terminal", type: "checkbox", role: "switch", class: "ui-switch", checked: !!s.remoteTerminal, onchange: () => save({ remote_terminal: remote.checked }, () => { remote.checked = !remote.checked; }) });
  const mode = h("select.ui-select.mini", { id: "set-sandbox", onchange: () => save({ sandbox: mode.value }) }, [["auto", "Use it when it works"], ["required", "Require it"], ["off", "Off"]].map(([v, t]) => h("option", { value: v, selected: v === (s.sandbox || "auto") }, t)));
  const jobs = h("input.ui-input.mini", { id: "set-jobs", type: "number", min: 1, max: 64, value: s.concurrency || "", placeholder: "Automatic", onchange: () => jobs.value && save({ concurrency: Number(jobs.value) }) });
  fill(box, h("h2", "Settings"), h("div.stack",
    row("Terminal on other devices", "Let devices paired through Sol, or browsers on your network, open a shell on this computer.", remote),
    row("Isolation", "Runs solvers and project code in a sandbox. Applies after a restart.", mode),
    row("Runs at once", "How many jobs run in parallel. Applies after a restart.", jobs)));
}

export async function requirements(ctx) {
  const { project } = ctx.route;
  ctx.title("Requirements");
  const now = h("ul.rows.reqs"), box = h("div");
  let list = [], saved = "";
  const known = new Map();
  try { list = (await action("requirements", { project })).map(({ status, actual, run, outcome, ...r }) => r); } catch (e) { ctx.el.append(h("div.page.narrow", h("header.page-head", h("h1", "Requirements")), problem(e), h("p.center", h("a", { href: `#/p/${project}/file/requirements.json` }, "Open requirements.json")))); return; }
  saved = JSON.stringify(list);
  const studies = state.project?.studies || [];
  for (const s of studies) if (operation(s.operation)) describe(s.operation).then(d => { known.set(s.id, d.metrics || []); }, () => {});
  const save = async () => { const good = list.filter(r => r.metric && r.study); try { await action("save_requirements", { project, requirements: good }); saved = JSON.stringify(list); mark(); toast("Requirements saved"); } catch (e) { toast(e.message, { tone: "danger" }); } };
  const saveBtn = button("Save", save, { icon: "save", primary: true });
  const mark = () => { const d = JSON.stringify(list) !== saved; ctx.dirty = d; saveBtn.disabled = !d; };
  const draw = () => { const r = state.project?.requirements || []; fill(now, r.map(x => requirement(x, project))); now.hidden = !r.length; };
  ctx.el.append(h("div.page.narrow", h("header.page-head", h("div", h("h1", "Requirements"), h("p.muted", "What the design must achieve. Each one is judged by the newest finished run of its study.")), saveBtn), now, h("h2", "Edit"), studies.length ? box : empty("study", "Make a study first", "A requirement reads a number that a study produces.", h("a.ui-button", { href: `#/p/${project}/new` }, "New study"))));
  if (studies.length) box.append(rules({ list, studies, metrics: r => known.get(r?.study) || [], onchange: mark, noun: "requirement" }).el);
  on("project", draw, ctx.signal);
  ctx.keys = { save };
  draw(); mark();
}
