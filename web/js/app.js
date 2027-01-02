// The shell: top bar, sidebar, routes, shortcuts.

import { ApiError } from "./api.js";
import { add, button, empty, fill, h, icon, iconButton, loadIcons, menuButton, problem, running } from "./dom.js";
import { newProject, openFolder, projectSettings, dialog } from "./dialogs.js";
import { upload } from "./form.js";
import { palette } from "./palette.js";
import { runList } from "./runlist.js";
import { emit, isOwner, memory, on, openProject, start, state } from "./store.js";
import { init as initMenus } from "../vendor/uikit/js/menu.js";
import { init as initDialogs, confirm } from "../vendor/uikit/js/dialog.js";
import { init as initTips } from "../vendor/uikit/js/tip.js";
import { init as initToasts } from "../vendor/uikit/js/toast.js";
import { toast } from "./notify.js";
import { dismissTop } from "../vendor/uikit/js/dismiss.js";

const PAGES = {
  home: () => import("./pages/home.js").then(m => m.default), overview: () => import("./pages/overview.js").then(m => m.default),
  study: () => import("./pages/study.js").then(m => m.default), new: () => import("./pages/study.js").then(m => m.default),
  runs: () => import("./pages/runs.js").then(m => m.default), compare: () => import("./pages/runs.js").then(m => m.compare),
  run: () => import("./pages/run.js").then(m => m.default), file: () => import("./pages/file.js").then(m => m.default), artifact: () => import("./pages/file.js").then(m => m.default),
  lab: () => import("./pages/lab.js").then(m => m.default),
  git: () => import("./pages/git.js").then(m => m.default), notebook: () => import("./pages/notebook.js").then(m => m.default), terminal: () => import("./pages/terminal.js").then(m => m.default),
  approvals: () => import("./pages/system.js").then(m => m.approvals), activity: () => import("./pages/system.js").then(m => m.activity), tools: () => import("./pages/system.js").then(m => m.tools), agents: () => import("./pages/system.js").then(m => m.agents), requirements: () => import("./pages/system.js").then(m => m.requirements),
};

/** "#/p/ID/run/R" -> {name, project, args, query}. */
function parse() {
  const [path, q] = location.hash.replace(/^#\/?/, "").split("?"), s = path.split("/").map(x => { try { return decodeURIComponent(x); } catch { return x; } }), query = new URLSearchParams(q);
  if (s[0] !== "p" || !s[1]) return { name: ["approvals", "activity", "tools", "agents"].includes(s[0]) ? s[0] : "home", project: "", args: [], query };
  const [, project, name = "", ...rest] = s;
  if (name === "file") return { name, project, args: [rest.join("/")], query };
  if (name === "run" && rest[1] === "file") return { name: "artifact", project, args: [rest[0], rest.slice(2).join("/")], query };
  return { name: !name ? "overview" : PAGES[name] ? name : "overview", project, args: rest, query };
}

const main = h("main", { id: "main", tabindex: -1 });
/** The project the shell shows: the page's own, or the open one on shared pages. */
const current = () => ctx?.route.project || (ctx && ctx.route.name !== "home" ? state.id : "");
let ctx = null, here = "", names = 0, asking = false;

async function route(force) {
  const hash = location.hash;
  if (!force && ctx?.dirty && hash !== here) {
    if (asking) return void history.replaceState(null, "", here || "#/");
    asking = true;
    const go = hash;
    history.replaceState(null, "", here || "#/");
    const yes = await confirm({ title: "Leave without saving?", body: "Your changes on this page will be lost.", confirmLabel: "Leave", cancelLabel: "Stay", tone: "danger" });
    asking = false;
    if (!yes) return;
    ctx.dirty = false;
    history.pushState(null, "", go);
  }
  const r = parse(), quiet = force === "quiet", top = quiet ? main.scrollTop : 0;
  ctx?.abort.abort();
  const abort = new AbortController(), my = ctx = { route: r, abort, signal: abort.signal, el: h("div.view-root"), dirty: false, keys: {}, title: t => { if (ctx === my) { my.name = t; titles(); } }, reload: q => { my.dirty = false; route(q ? "quiet" : true); } };
  here = location.hash;
  document.body.classList.remove("has-full", "drawer");
  emit("route", r);
  try {
    if (r.project) {
      if (state.id !== r.project) { fill(main, h("div.boot", h("span.spin"))); await openProject(r.project); } else if (!state.project) await openProject(r.project);
      if (ctx !== my) return;
      if (state.projectError) return void fill(main, problem(state.projectError, () => { state.id = ""; route(true); }), h("p.center", h("a", { href: "#/" }, "All projects")));
      memory.set("last", r.project);
    }
    const page = await PAGES[r.name]();
    if (ctx !== my) return;
    fill(main, my.el);
    await page(my);
    if (quiet) main.scrollTop = top; else { main.scrollTop = 0; if (names++ && !my.el.contains(document.activeElement)) main.focus({ preventScroll: true }); }
  } catch (e) {
    if (e.name === "AbortError" || ctx !== my) return;
    console.error(e);
    fill(main, problem(e, () => route(true)));
  }
}
const titles = () => { const n = state.approvals.length; document.title = `${n ? `(${n}) ` : ""}${[ctx?.name, ctx?.route.project && state.project?.name !== ctx.name && state.project?.name, "Crimson"].filter(Boolean).join(" · ")}`; };

// ---------- top bar ----------
function topbar() {
  const mark = h("a.brand", { href: "#/", "aria-label": "All projects" }, h("img", { src: "mark.svg", alt: "", width: 24, height: 24 }));
  const label = h("span.ui-truncate"), sw = h("button.switcher", { type: "button" }, label, icon("chevron-down"));
  const switcher = menuButton(sw, "Projects", () => [...state.projects.slice(0, 12).map(p => ({ label: p.name, checked: p.id === current(), run: () => { location.hash = `#/p/${p.id}`; } })), state.projects.length ? null : undefined, { label: "All projects", icon: "folder", run: () => { location.hash = "#/"; } }, { label: "New project", icon: "plus", run: () => newProject() }, isOwner() && { label: "Open a folder", icon: "external", run: openFolder }, current() && state.project && { label: "Project settings", icon: "settings", run: () => projectSettings(state.project) }].filter(x => x !== undefined && x !== false && x !== ""));
  const find = h("button.find", { type: "button", onclick: openPalette, "aria-keyshortcuts": "Control+K" }, icon("search"), h("span", "Search or run"), h("kbd", "Ctrl K"));
  const jobs = h("span.jobs", { role: "status" }), badge = h("span.count"), inbox = h("a.ui-button.inbox", { href: "#/approvals", data: { variant: "quiet", size: "sm" } }, icon("shield"), h("span.hide-narrow", "Approvals"), badge);
  const conn = h("span.conn", { role: "status" });
  const theme = v => { let p = {}; try { p = JSON.parse(localStorage.getItem("ui-prefs") || "{}"); } catch { /* unreadable */ } if (v) p.theme = v; else delete p.theme; try { localStorage.setItem("ui-prefs", JSON.stringify(p)); } catch { /* blocked */ } if (v) document.documentElement.dataset.uiTheme = v; else delete document.documentElement.dataset.uiTheme; emit("theme"); };
  const cur = () => document.documentElement.dataset.uiTheme || "";
  const more = menuButton(iconButton("more", "Menu", null, { data: { uiAlign: "end" } }), "Menu", () => [
    { label: "Activity", icon: "pulse", run: () => { location.hash = "#/activity"; } }, { label: "Agents", icon: "agent", run: () => { location.hash = "#/agents"; } }, { label: "Tools", icon: "wrench", run: () => { location.hash = "#/tools"; } }, { label: "Keyboard shortcuts", icon: "info", run: shortcuts }, null,
    { label: "Same as the system", checked: !cur(), run: () => theme("") }, { label: "Light", checked: cur() === "light", run: () => theme("light") }, { label: "Dark", checked: cur() === "dark", run: () => theme("dark") }]);
  const draw = () => {
    label.textContent = current() ? state.project?.name || state.projects.find(p => p.id === current())?.name || "…" : "Projects";
    const n = state.approvals.length;
    fill(badge, n || "", h("span.ui-visually-hidden", " waiting")); badge.hidden = !n; inbox.dataset.on = String(!!n);
    const live = [...state.active.values()].filter(s => !s.parent);
    fill(jobs, live.length > 0 && h("a", { href: live.length === 1 ? `#/p/${live[0].project}/run/${live[0].id}` : current() ? `#/p/${current()}/runs` : "#/", "aria-label": `${live.length} running` }, h("span.spin"), h("span.hide-narrow", live.length === 1 ? live[0].title : `${live.length} running`), h("span.only-narrow", live.length)));
    const c = { live: "", connecting: "", reconnecting: "Reconnecting…", offline: "Offline" }[state.conn];
    fill(conn, c && [icon("offline"), c]); conn.hidden = !c;
    titles();
  };
  on("project projects approvals jobs conn route", draw);
  on("approvals", d => { if (d?.fresh && ctx?.route.name !== "approvals") toast(`${d.approval.actorId || "An agent"} asks for approval: ${d.approval.summary}`, { action: { label: "Review", onAction: () => { location.hash = "#/approvals"; } } }); });
  matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => emit("theme"));
  const drawer = iconButton("sidebar", "Show or hide the sidebar", () => side(), { class: "side-toggle", "aria-controls": "side" });
  return h("header.topbar", drawer, mark, switcher, find, h("span.grow"), conn, jobs, inbox, more);
}
const narrow = matchMedia("(max-width: 900px)");
function side() {
  if (narrow.matches) { const open = document.body.classList.toggle("drawer"); if (open) document.querySelector("#side a, #side button")?.focus(); }
  else { const off = document.body.classList.toggle("no-side"); memory.set("side", !off); }
}

// ---------- sidebar ----------
function sidebar() {
  const nav = h("nav", { "aria-label": "Project" }), studies = h("ul.side-list"), tree = h("div.tree", { role: "tree", "aria-label": "Files" }), el = h("aside.sidebar", { id: "side" });
  const opened = new Set(memory.get("open", ["studies", "models", "data", "scripts"]));
  const run = () => ctx?.route.name === "run" || ctx?.route.name === "artifact" ? ctx.route.args[0] : "";
  const runs = runList({ limit: 14, dense: true, current: run });
  const section = (name, more, ...kids) => { const key = "side." + name, d = h("details", { open: memory.get(key, true) }, h("summary", h("span", name)), kids); d.addEventListener("toggle", () => memory.set(key, d.open)); return h("section", { data: { name } }, more && h("div.side-tools", more), d); };
  const add_ = h("input", { type: "file", hidden: true, multiple: true, onchange: async () => { for (const f of add_.files) await upload(state.id, f, "data"); add_.value = ""; } });
  const newFile = async () => { const { askText } = await import("./dialogs.js"), { action } = await import("./api.js"); const path = await askText({ title: "New file", label: "Path in the project", value: "scripts/new.py", ok: "Create" }); if (!path) return; try { await action("write_file", { project: state.id, path, text: "", create_only: true }); location.hash = `#/p/${state.id}/file/${path}`; } catch (e) { toast(e.message, { tone: "danger" }); } };
  const newStudy = h("a.ui-button.ui-icon-button", { "aria-label": "New study", data: { variant: "quiet", size: "sm" } }, icon("plus")), allRuns = h("a.ui-button.ui-icon-button", { "aria-label": "All runs, compare and filter", data: { variant: "quiet", size: "sm" } }, icon("compare"));
  add(el, nav, section("Runs", allRuns, runs.el), section("Studies", newStudy, studies), section("Files", [iconButton("plus", "New file", newFile), iconButton("upload", "Add files from this device", () => add_.click()), add_], tree));

  const drawNav = () => {
    const p = current(), n = ctx?.route.name;
    el.hidden = !p; document.body.classList.toggle("no-project", !p);
    if (!p) return;
    newStudy.href = `#/p/${p}/new`; allRuns.href = `#/p/${p}/runs`;
    const items = [["", "Overview", "home", n === "overview" || n === "requirements"], ["lab", "Lab", "mesh"], ["git", "Changes", "branch"], ["notebook", "Notebook", "notebook"], ["terminal", "Terminal", "terminal"]].filter(([k]) => k !== "terminal" || state.session?.terminal);
    fill(nav, items.map(([k, t, ic, cur]) => h("a", { href: `#/p/${p}${k ? "/" + k : ""}`, "aria-current": cur || n === k ? "page" : null }, icon(ic), h("span", t))));
    const s = state.project?.studies || [];
    fill(studies, s.map(x => h("li", h("a", { href: `#/p/${p}/study/${x.id}`, title: x.error || null, "aria-current": n === "study" && ctx.route.args[0] === x.id ? "page" : null }, icon(x.error ? "error" : "study"), h("span", x.title)))), !s.length && state.project && h("li.none", "No studies yet."));
  };
  const drawTree = () => {
    const focus = tree.contains(document.activeElement) ? document.activeElement.dataset.path : null, cur = ctx?.route.name === "file" ? ctx.route.args[0] : "";
    const node = (n, depth) => {
      const isOpen = n.dir && (opened.has(n.path) || cur.startsWith(n.path + "/"));
      const row = h(n.dir ? "button" : "a", { type: n.dir ? "button" : null, href: n.dir ? null : `#/p/${state.id}/file/${n.path}`, role: "treeitem", tabindex: -1, "aria-level": depth + 1, "aria-expanded": n.dir ? String(isOpen) : null, "aria-current": n.path === cur ? "page" : null, data: { path: n.path }, style: { "--depth": depth }, onclick: n.dir ? () => toggle(n.path) : null }, n.dir ? icon(isOpen ? "chevron-down" : "chevron-end") : icon("file"), h("span", n.name));
      return [row, isOpen ? (n.children?.length ? n.children.map(c => node(c, depth + 1)) : h("span.none", { style: { "--depth": depth + 1 } }, "empty")) : null];
    };
    fill(tree, (state.tree?.children || []).map(n => node(n, 0)), state.truncated && h("p.none", "Only the first 3000 files are listed."));
    const rows = [...tree.querySelectorAll("[role=treeitem]")], at = rows.find(r => r.dataset.path === (focus || cur)) || rows[0];
    if (at) { at.tabIndex = 0; if (focus) at.focus(); }
  };
  const toggle = p => { opened.has(p) ? opened.delete(p) : opened.add(p); memory.set("open", [...opened].slice(-60)); drawTree(); };
  tree.addEventListener("keydown", e => {
    const rows = [...tree.querySelectorAll("[role=treeitem]")], i = rows.indexOf(document.activeElement), r = rows[i];
    if (!r) return;
    const move = k => { if (!rows[k]) return; r.tabIndex = -1; rows[k].tabIndex = 0; rows[k].focus(); }, exp = r.getAttribute("aria-expanded");
    if (e.key === "ArrowDown") move(i + 1); else if (e.key === "ArrowUp") move(i - 1); else if (e.key === "Home") move(0); else if (e.key === "End") move(rows.length - 1);
    else if (e.key === "ArrowRight") exp === "false" ? toggle(r.dataset.path) : exp === "true" && move(i + 1);
    else if (e.key === "ArrowLeft") exp === "true" ? toggle(r.dataset.path) : move(rows.findIndex(x => x.dataset.path === r.dataset.path.split("/").slice(0, -1).join("/")));
    else return;
    e.preventDefault();
  });
  on("route project projects", drawNav);
  on("files route", drawTree);
  on("route", runs.draw);
  // Resize with the mouse; the width is remembered.
  const grip = h("div.grip", { "aria-hidden": "true", onpointerdown: e => { grip.setPointerCapture(e.pointerId); grip.onpointermove = m => { const w = Math.max(180, Math.min(480, m.clientX)); document.documentElement.style.setProperty("--side", `${w}px`); memory.set("width", w); }; grip.onpointerup = () => { grip.onpointermove = null; }; } });
  const w = memory.get("width", 0);
  if (w) document.documentElement.style.setProperty("--side", `${w}px`);
  el.append(grip);
  return el;
}

/** Phones get their main places at the bottom. */
function tabbar() {
  const el = h("nav.tabbar", { "aria-label": "Main" });
  on("route approvals project", () => {
    const p = current() || memory.get("last", ""), n = ctx?.route.name, c = state.approvals.length;
    const it = (href, ic, t, cur, count) => h("a", { href, "aria-current": cur ? "page" : null, "aria-label": count ? `${t}, ${count} waiting` : null }, h("span.tab-icon", icon(ic), count > 0 && h("span.count", count)), h("span", t));
    fill(el, p ? [it(`#/p/${p}`, "home", "Project", n === "overview"), it(`#/p/${p}/lab`, "mesh", "Lab", n === "lab"), it(`#/p/${p}/runs`, "pulse", "Runs", n === "runs" || n === "run")] : it("#/", "folder", "Projects", n === "home"),
      it("#/approvals", "shield", "Approvals", n === "approvals", c), h("button", { type: "button", onclick: current() ? side : openPalette }, h("span.tab-icon", icon("menu")), h("span", "Browse")));
  });
  return el;
}

// ---------- commands and keys ----------
const go = to => () => { location.hash = to; }, inProject = () => !!current() && !!state.project, sub = s => () => { location.hash = `#/p/${current()}${s && "/" + s}`; };
const COMMANDS = [
  { label: "Run", keys: "Ctrl Enter", icon: "run", when: () => ctx?.keys.run, run: () => ctx.keys.run() },
  { label: "Save", keys: "Ctrl S", icon: "save", when: () => ctx?.keys.save, run: () => ctx.keys.save() },
  { label: "Cancel the run", keys: "Ctrl .", icon: "stop", when: () => liveRun(), run: () => cancel() },
  { label: "New study", keys: "N", icon: "study", when: inProject, run: sub("new") },
  { label: "All runs", keys: "R", icon: "pulse", when: inProject, run: sub("runs") },
  { label: "Lab: experiments and robot models", keys: "L", icon: "mesh", when: inProject, run: sub("lab") },
  { label: "Changes (Git)", keys: "C", icon: "branch", when: inProject, run: sub("git") },
  { label: "Notebook", keys: "B", icon: "notebook", when: inProject, run: sub("notebook") },
  { label: "Terminal", keys: "Ctrl `", icon: "terminal", when: () => inProject() && state.session?.terminal, run: sub("terminal") },
  { label: "Requirements", icon: "check", when: inProject, run: sub("requirements") },
  { label: "Project overview", keys: "O", icon: "home", when: inProject, run: () => sub("")() },
  { label: "Approvals", keys: "A", icon: "shield", run: go("#/approvals") },
  { label: "Activity", icon: "pulse", run: go("#/activity") },
  { label: "Agents and what they may do", icon: "agent", run: go("#/agents") },
  { label: "Tools on this computer", icon: "wrench", run: go("#/tools") },
  { label: "All projects", keys: "P", icon: "folder", run: go("#/") },
  { label: "New project", icon: "plus", run: () => newProject() },
  { label: "Show or hide the sidebar", keys: "Ctrl B", icon: "sidebar", when: inProject, run: () => side() },
  { label: "Keyboard shortcuts", keys: "?", icon: "info", run: () => shortcuts() },
];
const liveRun = () => ctx?.keys.cancel && [...state.active.values()].some(s => s.project === current() && running(s.status));
const cancel = () => ctx?.keys.cancel?.();
function openPalette() { palette(COMMANDS); }
function shortcuts() {
  const row = (k, t) => h("div", h("dt", t), h("dd", k.split(" ").map(x => h("kbd", x))));
  dialog({ title: "Keyboard shortcuts", ok: "", wide: true, body: [h("dl.kv.keys", row("Ctrl K", "Search or run anything"), COMMANDS.filter(c => c.keys).map(c => row(c.keys, c.label)), row("1 … 9", "Show a result of the open run"), row("F", "Full screen for the result"), row("Esc", "Close, or leave full screen")), h("p.muted.small", "On plots: drag to zoom, Shift+drag to move, wheel or + and − to zoom, 0 or double-click for everything. On 3D: drag or arrows to turn, Shift+drag to move; in a motion, Space plays, comma and full stop step, Home and End go to its ends. In code: Tab indents; Esc then Tab leaves the editor.")] });
}
addEventListener("keydown", e => {
  if (e.defaultPrevented) return;
  const mod = e.ctrlKey || e.metaKey, k = e.key.toLowerCase(), modal = document.querySelector("dialog[open]"), typing = e.target.closest?.("input:not([type=checkbox]):not([type=range]), textarea, select, [contenteditable]");
  if (mod && !e.altKey && !e.shiftKey) {
    if (k === "k") { e.preventDefault(); return void (document.querySelector("dialog.palette")?.close() ?? (modal || openPalette())); }
    if (modal) return;
    const f = { enter: () => ctx?.keys.run?.(), s: () => ctx?.keys.save?.(), ".": cancel, b: () => inProject() && side(), "`": () => inProject() && state.session?.terminal && sub("terminal")() }[k];
    if (f) { e.preventDefault(); f(); }
    return;
  }
  if (modal || mod || e.altKey) return;
  if (e.key === "Escape") { if (document.body.classList.contains("drawer")) return side(); return document.querySelector(".view.is-full .full-toggle")?.click(); }
  if (typing) return;
  if (k === "f") { const t = document.querySelector(".view.is-full .full-toggle") || main.querySelector(".view .full-toggle"); if (t) { e.preventDefault(); t.click(); } return; }
  if (/^[1-9]$/.test(k)) return ctx?.keys.digit?.(+k - 1);
  const c = COMMANDS.find(x => x.keys?.toLowerCase() === k);
  if (c && (!c.when || c.when())) { e.preventDefault(); c.run(); }
});
addEventListener("beforeunload", e => { if (ctx?.dirty) e.preventDefault(); });

// ---------- start ----------
const app = document.getElementById("app");
async function boot() {
  try { await start(); } catch (e) {
    app.removeAttribute("aria-busy");
    if (e instanceof ApiError && (e.status === 401 || e.code === "unauthorized")) return void fill(app, empty("lock", "Sign in to Crimson", "Open the link Crimson printed when it started, or run “crimson app” on that computer."));
    fill(app, e.code === "offline" ? empty("offline", "Crimson cannot be reached", "It may be stopped or restarting. This page tries again by itself.", button("Try again", boot, { icon: "refresh" })) : problem(e, boot));
    if (e.code === "offline") setTimeout(() => { if (!state.session || !main.isConnected) boot(); }, 4000);
    return;
  }
  if (main.isConnected) return;
  document.body.classList.toggle("no-side", !memory.get("side", true));
  fill(app, topbar(), h("div.frame", sidebar(), h("div.shade", { onclick: side }), main), tabbar());
  app.removeAttribute("aria-busy");
  initMenus(); initDialogs(); initTips(); initToasts();
  addEventListener("hashchange", () => route());
  document.querySelector(".skip").addEventListener("click", e => { e.preventDefault(); main.focus(); });
  window.crimsonBack = () => document.body.classList.contains("drawer") ? (side(), true) : dismissTop();
  route(true);
}
loadIcons().catch(() => {}).then(boot);
