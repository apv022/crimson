// A project file, or a file a run produced: edit text, look at the rest.

import { action, ApiError, fileURL, runURL } from "../api.js";
import { button, bytes, debounce, empty, fill, h, icon, iconButton, loading, menuButton, plural, problem } from "../dom.js";
import { askText, versions } from "../dialogs.js";
import { editor } from "../editor.js";
import { connect, served } from "../lsp.js";
import { isOwner, on, state } from "../store.js";
import { tableView } from "../views/table.js";
import { viewPanel } from "../views/index.js";
import { toast } from "../notify.js";
import { confirm } from "../../vendor/uikit/js/dialog.js";

const EXT = { py: "python", m: "octave", jl: "julia", mac: "maxima", c: "c", h: "c", cpp: "cpp", hpp: "cpp", go: "go", rs: "rust", sh: "shell", cir: "netlist", scad: "openscad", geo: "gmsh", inp: "calculix", mo: "modelica", json: "json", md: "markdown", csv: "csv", tsv: "csv", html: "html", png: "image", svg: "image", jpg: "image", jpeg: "image", gif: "image", webp: "image", stl: "stl" };
const KERNEL = { python: "python", octave: "octave", julia: "julia" };

export default async function file(ctx) {
  const { project, args, query } = ctx.route, ofRun = ctx.route.name === "artifact", run = ofRun ? args[0] : "", path = ofRun ? args[1] : args[0];
  const name = path.split("/").pop(), ext = name.split(".").pop().toLowerCase(), url = save => ofRun ? runURL(project, run, path, save) : fileURL(project, path, save);
  ctx.title(name);
  const tools = h("div.row"), state_ = h("span.muted.small", { role: "status" }), body = h("div.file-body", loading());
  ctx.el.append(h("div.page.fill", h("header.page-head.slim", h("div.grow", h("h1", name), h("div.meta", ofRun && h("a", { href: `#/p/${project}/run/${run}` }, "From a run"), h("span.mono", path), state_)), tools), body));
  let f, disk;
  const read = () => ofRun ? action("artifact", { project, run, path }, { signal: ctx.signal }).then(r => { if (r.next < r.size) throw new ApiError("bad_request", `This file has ${bytes(r.size)}, which is too much for this page.`); return { ...r, kind: EXT[ext] || "text", size: r.text != null ? r.text.length : Math.floor((r.base64 || "").length * 0.75) }; }) : action("read_file", { project, path }, { signal: ctx.signal });
  const fetchLink = h("a.ui-button.ui-icon-button", { href: url(true), download: "", "aria-label": "Download", data: { variant: "quiet", size: "sm" } }, icon("download"));
  try { f = await read(); } catch (e) {
    if (e.name === "AbortError") return;
    tools.append(fetchLink);
    return fill(body, e.code === "bad_request" ? empty("file", "Too large to show here", e.message, h("a.ui-button", { href: url(true), download: "" }, icon("download"), "Download")) : problem(e, () => ctx.reload()));
  }
  const remove = async () => { if (!await confirm({ title: `Delete ${name}?`, body: "This cannot be undone here.", confirmLabel: "Delete", tone: "danger" })) return; try { await action("delete_file", { project, path }); ctx.dirty = false; location.hash = `#/p/${project}`; toast(`Deleted ${path}`); } catch (e) { toast(e.message, { tone: "danger" }); } };
  const rename = async copy => {
    const to = await askText({ title: copy ? "Copy file" : "Rename or move", label: "New path in the project", value: path, ok: copy ? "Copy" : "Rename" });
    if (!to || to === path) return;
    try { const now = await read(); await action("write_file", { project, path: to, create_only: true, ...(now.text != null ? { text: ed ? ed.value : now.text } : { base64: now.base64 }) }); if (!copy) await action("delete_file", { project, path }); ctx.dirty = false; location.hash = `#/p/${project}/file/${to}`; } catch (e) { toast(e.message, { tone: "danger" }); }
  };
  let ed = null, wrap = null;
  const more = menuButton(iconButton("more", "More", null, { data: { uiAlign: "end" } }), "File", () => [{ label: "Download", icon: "download", run: () => fetchLink.click() }, !ofRun && { label: "Copy", icon: "copy", run: () => rename(true) }, !ofRun && { label: "Rename or move", icon: "edit", run: () => rename(false) }, !ofRun && { label: "Earlier versions", icon: "rerun", run: () => versions(project, path) }, !ofRun && { label: "Delete", icon: "trash", danger: true, run: remove }].filter(Boolean));
  state_.textContent = bytes(f.size);
  disk = f.text;

  // Ways to look at the file; text can always be edited as text.
  const looks = {};
  const view = (type, extra) => viewPanel({ type, title: name, ...extra }, { project, run, signal: ctx.signal, title: false });
  if (f.kind === "image") looks.Picture = () => { const img = h("img", { src: url(), alt: name }); return h("div.view-image", img); };
  if (f.kind === "csv" && f.text != null) looks.Table = () => tableView(parseCsv(f.text, ext === "tsv" ? "\t" : null)).el;
  if (f.kind === "csv" && f.text != null) { const p = csvPlot(f.text, ext === "tsv" ? "\t" : null); if (p) looks.Plot = () => view("plot", { plot: p }); }
  if (f.kind === "markdown") looks.Read = () => h("div.prose", markdown(f.text || "", project, path));
  if (f.kind === "html") looks.Page = () => h("iframe.report", { src: url(), title: name, sandbox: "" });
  if (ext === "stl") { try { const m = stl(f); if (m) looks["3D"] = () => view("mesh", { mesh: m }); } catch { /* text or download still work */ } }
  if (f.text != null) looks.Text = text;
  const names = Object.keys(looks);
  if (!names.length) { fill(tools, more); return fill(body, empty("file", "No viewer for this kind of file", `${bytes(f.size)}. Download it to open it elsewhere.`, h("a.ui-button", { href: url(true), download: "" }, icon("download"), "Download"))); }
  const seg = names.length > 1 ? h("div.seg", { role: "group", "aria-label": "Show as" }, names.map(n => h("button", { type: "button", onclick: () => look(n) }, n))) : null;
  const saveBtn = button("Save", () => save(), { icon: "save", primary: true, disabled: true });
  const kern = !ofRun && KERNEL[f.kind] && (!state.kernels.length || state.kernels.some(k => k.id === KERNEL[f.kind]));
  const look = n => { seg && [...seg.children].forEach(b => b.setAttribute("aria-pressed", String(b.textContent === n))); if (ed) f.text = ed.value; saveBtn.hidden = n !== "Text" || ofRun; fill(body, looks[n]()); };
  fill(tools, seg, kern && h("a.ui-button", { href: `#/p/${project}/notebook/${KERNEL[f.kind]}?file=${encodeURIComponent(path)}`, data: { size: "sm" } }, icon("notebook"), h("span", "Open as notebook")), f.kind === "study" && h("a.ui-button", { href: `#/p/${project}/study/${name.replace(/\.json$/, "")}`, data: { size: "sm" } }, icon("study"), h("span", "Open study")), !ofRun && saveBtn, more);
  look(query.get("line") && looks.Text ? "Text" : names[0]);

  async function save() {
    if (!ed || ofRun || ed.value === disk) return;
    const v = ed.value;
    saveBtn.setAttribute("aria-busy", "true");
    try { await action("write_file", { project, path, text: v }); disk = f.text = v; mark(); state_.textContent = "Saved"; } catch (e) { toast(e.message, { tone: "danger" }); }
    saveBtn.removeAttribute("aria-busy");
  }
  function mark() { const d = !!ed && ed.value !== disk; ctx.dirty = d; saveBtn.disabled = !d; if (d) state_.textContent = "Not saved"; else if (state_.textContent === "Not saved") state_.textContent = bytes(f.size); }

  function text() {
    if (ed) { requestAnimationFrame(() => ed.focus()); return wrap; }
    const list = h("ul.problems", { hidden: true }), foot = h("div.ed-foot", { hidden: true });
    ed = editor({ text: f.text, kind: f.kind, readonly: ofRun || null, label: name, onchange: v => { mark(); tell(v); } });
    const wrap_ = h("div.ed-wrap", ed.el, list, foot);
    const n = +query.get("line");
    if (n) requestAnimationFrame(() => ed.goto(n));
    let link = null;
    const tell = debounce(v => link?.change(v), 350);
    if (!ofRun && isOwner() && served(f.kind) && state.project?.path) {
      foot.hidden = false; foot.textContent = "Starting the language server…";
      connect({ project, kind: f.kind, path, root: state.project.path, text: f.text, onend: () => { foot.textContent = "The language server stopped."; }, onproblems: p => {
        ed.problems(p);
        list.hidden = !p.length;
        fill(list, p.slice(0, 200).map(d => h("li", h("button", { type: "button", onclick: () => ed.goto(d.line) }, icon(d.severity === "error" ? "error" : d.severity === "warning" ? "warning" : "info"), h("span.num.muted", `${d.line}:${d.column}`), h("span", d.message), d.source && h("span.muted", d.source)))));
        foot.textContent = p.length ? plural(p.length, "problem") : "No problems found";
      } }).then(l => { if (ctx.signal.aborted) return l.close(); link = l; if (foot.textContent.startsWith("Starting")) foot.textContent = `Checked by ${l.name}`; if (ed.value !== f.text) l.change(ed.value); ctx.signal.addEventListener("abort", () => l.close()); },
        e => { foot.textContent = e.status === 404 || e.code === "not_found" ? "" : `No live checking: ${e.message}`; foot.hidden = !foot.textContent; });
    }
    wrap = wrap_;
    return wrap_;
  }
  ctx.keys = { save };
  // Another person or agent may write the same file.
  on("activity", async a => {
    if (ofRun || a.project !== project || !/^(write_file|file_restore)$/.test(a.action) || a.action === "write_file" && !a.summary?.includes(path)) return;
    const now = await read().catch(() => null);
    if (!now || now.text == null || now.text === disk) return;
    if (ed && ed.value !== disk) { toast("This file was changed elsewhere. Saving replaces that version.", { action: { label: "Load it", onAction: () => { ctx.dirty = false; ctx.reload(); } } }); return; }
    disk = f.text = now.text;
    if (ed) { ed.set(now.text); mark(); state_.textContent = "Updated by " + a.actor.replace(/^agent /, ""); } else ctx.reload();
  }, ctx.signal);
}

function parseCsv(text, sep) {
  sep ||= (text.slice(0, 2000).match(/;/g) || []).length > (text.slice(0, 2000).match(/,/g) || []).length ? ";" : ",";
  const rows = [];
  let row = [], cell = "", q = false;
  for (let i = 0; i <= text.length && rows.length < 50001; i++) {
    const c = text[i];
    if (q) { if (c === '"' && text[i + 1] === '"') { cell += '"'; i++; } else if (c === '"') q = false; else if (c === undefined) q = false; else cell += c; if (c !== undefined) continue; }
    if (c === '"' && !cell) q = true;
    else if (c === sep) { row.push(cell); cell = ""; }
    else if (c === "\n" || c === undefined) { row.push(cell.replace(/\r$/, "")); cell = ""; if (row.length > 1 || row[0]) rows.push(row); row = []; }
    else cell += c;
  }
  const val = s => { const t = s.trim(); return t && !isNaN(+t) ? +t : s; }, head = rows[0] || [], named = head.some(x => isNaN(+x) || !x.trim());
  const width = Math.max(0, ...rows.slice(0, 200).map(r => r.length));
  return { title: "Table", table: { columns: Array.from({ length: width }, (_, i) => ({ name: named ? head[i] || `Column ${i + 1}` : `Column ${i + 1}` })), rows: (named ? rows.slice(1) : rows).map(r => r.map(val)) } };
}
function csvPlot(text, sep) {
  const { table: t } = parseCsv(text, sep), n = t.rows.length;
  const good = t.columns.map((c, i) => i).filter(i => n > 1 && t.rows.filter(r => typeof r[i] === "number").length > n * 0.8);
  if (good.length < 2) return null;
  const get = i => t.rows.map(r => typeof r[i] === "number" ? r[i] : null);
  return { x: { label: t.columns[good[0]].name }, y: {}, series: good.slice(1, 9).map(i => ({ name: t.columns[i].name, x: get(good[0]), y: get(i) })) };
}

/** Binary or text STL to a mesh view. */
function stl(f) {
  let pos;
  if (f.base64 != null) {
    const b = Uint8Array.from(atob(f.base64), c => c.charCodeAt(0)), d = new DataView(b.buffer), n = d.getUint32(80, true);
    if (b.length < 84 + n * 50) return null;
    pos = new Array(n * 9);
    for (let i = 0; i < n; i++) for (let k = 0; k < 9; k++) pos[i * 9 + k] = d.getFloat32(84 + i * 50 + 12 + k * 4, true);
  } else pos = [...f.text.matchAll(/vertex\s+(\S+)\s+(\S+)\s+(\S+)/g)].flatMap(m => [+m[1], +m[2], +m[3]]);
  return pos.length ? { positions: pos, triangles: pos.length / 3 < 3e6 ? Array.from({ length: pos.length / 3 }, (_, i) => i) : [] } : null;
}

/** Enough Markdown for a README: blocks, lists, tables, code, links. Text only, never HTML. */
export function markdown(src, project, path) {
  const inline = t => {
    const out = [], re = /`([^`]+)`|\*\*([^*]+)\*\*|\*([^*\s][^*]*)\*|!?\[([^\]]*)\]\(([^)\s]+)[^)]*\)|<(https?:[^>\s]+)>/g;
    let i = 0;
    for (const m of t.matchAll(re)) {
      if (m.index > i) out.push(t.slice(i, m.index));
      i = m.index + m[0].length;
      if (m[1] != null) out.push(h("code", m[1])); else if (m[2] != null) out.push(h("b", m[2])); else if (m[3] != null) out.push(h("em", m[3]));
      else {
        const to = m[5] || m[6], label = m[4] || to;
        if (m[0][0] === "!") { const p = local(to); out.push(p ? h("img", { src: fileURL(project, p), alt: label }) : label); }
        else if (/^https?:/.test(to)) out.push(h("a", { href: to, target: "_blank", rel: "noreferrer noopener" }, label));
        else { const p = local(to); out.push(p ? h("a", { href: `#/p/${project}/file/${p}` }, label) : label); }
      }
    }
    out.push(t.slice(i));
    return out;
  };
  const local = to => { if (/^[a-z]+:|^#|^\//i.test(to)) return null; const parts = [...path.split("/").slice(0, -1)]; for (const s of to.split("#")[0].split("/")) s === ".." ? parts.pop() : s !== "." && s && parts.push(s); return parts.join("/"); };
  const L = src.replace(/\r/g, "").split("\n"), out = [];
  for (let i = 0; i < L.length;) {
    const l = L[i];
    let m;
    if (/^\s*```/.test(l)) { const code = []; i++; while (i < L.length && !/^\s*```/.test(L[i])) code.push(L[i++]); i++; out.push(h("pre.output", code.join("\n"))); }
    else if ((m = /^(#{1,6})\s+(.*)/.exec(l))) { out.push(h("h" + Math.min(4, m[1].length + 1), inline(m[2]))); i++; }
    else if (/^\s*\|.*\|/.test(l) && /^\s*\|?[\s:|-]+$/.test(L[i + 1] || "")) {
      const cells = r => r.trim().replace(/^\||\|$/g, "").split("|").map(c => c.trim()), rows = [];
      const head = cells(l);
      i += 2;
      while (i < L.length && /\|/.test(L[i])) rows.push(cells(L[i++]));
      out.push(h("div.table-wrap", h("table.data", h("thead", h("tr", head.map(c => h("th", inline(c))))), h("tbody", rows.map(r => h("tr", r.map(c => h("td", inline(c)))))))));
    } else if (/^\s*([-*+]|\d+[.)])\s+/.test(l)) {
      const num = /^\s*\d/.test(l), items = [];
      while (i < L.length && (/^\s*([-*+]|\d+[.)])\s+/.test(L[i]) || (/^\s+\S/.test(L[i]) && items.length))) { if (/^\s*([-*+]|\d+[.)])\s+/.test(L[i])) items.push(L[i].replace(/^\s*([-*+]|\d+[.)])\s+/, "")); else items[items.length - 1] += " " + L[i].trim(); i++; }
      out.push(h(num ? "ol" : "ul", items.map(t => h("li", inline(t)))));
    } else if (/^\s*>/.test(l)) { const q = []; while (i < L.length && /^\s*>/.test(L[i])) q.push(L[i++].replace(/^\s*>\s?/, "")); out.push(h("blockquote", inline(q.join(" ")))); }
    else if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(l)) { out.push(h("hr")); i++; }
    else if (!l.trim()) i++;
    else { const p = []; while (i < L.length && L[i].trim() && !/^(#{1,6}\s|\s*```|\s*>|\s*([-*+]|\d+[.)])\s+|\s*\|)/.test(L[i])) p.push(L[i++]); if (!p.length) p.push(L[i++]); out.push(h("p", inline(p.join(" ")))); }
  }
  return out;
}
