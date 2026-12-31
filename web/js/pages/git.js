import { action } from "../api.js";
import { button, empty, fill, h, icon, loading, plural, problem, time } from "../dom.js";
import { on } from "../store.js";
import { toast } from "../notify.js";

const WORD = { M: "Changed", A: "Added", D: "Deleted", R: "Renamed", "??": "New", U: "Conflict", C: "Copied", T: "Type changed" };
export function diffView(text) {
  const files = [], stat = [];
  let cur = null, a = 0, b = 0;
  for (const l of text.split("\n")) {
    if (l.startsWith("diff --git ")) { files.push(cur = { name: l.replace(/^diff --git a\/.* b\//, ""), rows: [] }); continue; }
    if (!cur) { if (l.trim()) stat.push(l); continue; }
    if (/^(index |--- |\+\+\+ |old mode|new mode|similarity|rename |new file|deleted file)/.test(l) && !cur.rows.length) { if (/^(rename|new file|deleted file|old mode|new mode)/.test(l)) cur.note = [cur.note, l].filter(Boolean).join(", "); continue; }
    const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)/.exec(l);
    if (m) { a = +m[1]; b = +m[2]; cur.rows.push(["hunk", "", "", m[3].trim() || "⋯"]); }
    else if (l[0] === "+") cur.rows.push(["add", "", b++, l.slice(1)]);
    else if (l[0] === "-") cur.rows.push(["del", a++, "", l.slice(1)]);
    else if (l[0] === " ") cur.rows.push(["", a++, b++, l.slice(1)]);
    else if (l) cur.rows.push(["note", "", "", l]);
  }
  return files.map(f => h("section.diff", h("h3.mono", f.name, f.note && h("span.muted", " " + f.note)), h("div.table-wrap", h("table", h("tbody", f.rows.slice(0, 4000).map(([k, x, y, t]) => h("tr", { data: { k } }, h("td.ln", x), h("td.ln", y), h("td.sign", { "aria-label": k === "add" ? "added" : k === "del" ? "removed" : null }, k === "add" ? "+" : k === "del" ? "−" : ""), h("td", h("code", t || " ")))))))));
}

export default async function git(ctx) {
  const { project } = ctx.route, page = h("div.page", loading());
  ctx.title("Changes");
  ctx.el.append(page);
  let skip = new Set(), chosen = "", draft = "";
  const load = async () => {
    let st, log;
    try { st = await action("git_status", { project }); log = await action("git_log", { project, limit: 30 }).catch(() => []); } catch (e) {
      if (e.code === "not_found") return fill(page, empty("branch", "No history yet", "Git keeps every version of the project's files. Results in runs/ are left out unless you add them.", button("Start tracking changes", async () => { try { await action("git_init", { project }); load(); } catch (x) { toast(x.message, { tone: "danger" }); } }, { primary: true })));
      return fill(page, problem(e, load));
    }
    if (ctx.signal.aborted) return;
    const files = st.files.filter(f => !f.path.startsWith("runs/")), runs = st.files.length - files.length;
    const diff = h("div.diffs"), msg = h("textarea.ui-textarea", { rows: 2, placeholder: "What changed and why", "aria-label": "Commit message", value: draft, oninput: () => { draft = msg.value; sync(); } });
    const picked = () => files.filter(f => !skip.has(f.path));
    const commit = button("Commit", async () => {
      commit.setAttribute("aria-busy", "true");
      try { const r = await action("git_commit", { project, message: msg.value, paths: picked().flatMap(f => f.path.split(" -> ")) }); draft = ""; skip = new Set(); chosen = ""; toast(`Committed ${r.commit}`); await load(); } catch (e) { toast(e.message, { tone: "danger" }); commit.removeAttribute("aria-busy"); }
    }, { icon: "check", primary: true });
    const sync = () => { const n = picked().length; commit.disabled = !n || !msg.value.trim(); commit.lastChild.textContent = n && n < files.length ? `Commit ${plural(n, "file")}` : "Commit"; };
    const show = async f => {
      chosen = f?.path || "";
      for (const b of page.querySelectorAll("[data-path]")) b.setAttribute("aria-current", String(b.dataset.path === chosen));
      try {
        const parts = [];
        if (!f || f.status !== "??") { const [w, s] = await Promise.all([false, true].map(staged => action("git_diff", { project, staged, ...(f ? { path: f.path.split(" -> ").pop() } : {}) }))); parts.push(...diffView(s.diff), ...diffView(w.diff)); }
        if (f?.status === "??") { const r = await action("read_file", { project, path: f.path }).catch(() => null); parts.push(r?.text != null ? diffView(`diff --git a/x b/${f.path}\nnew file\n@@ -0,0 +1 @@\n` + r.text.replace(/\n$/, "").split("\n").slice(0, 4000).map(l => "+" + l).join("\n")) : h("p.muted", "A binary or large file.")); }
        fill(diff, parts.flat().length ? parts : h("p.muted", files.length ? "Only new files. Choose one to read it." : "Nothing to show."));
      } catch (e) { fill(diff, problem(e)); }
    };
    const [branch, rest] = [st.branch.split("...")[0].replace(/^No commits yet on /, ""), /\[(.*)\]/.exec(st.branch)?.[1]];
    fill(page, h("header.page-head", h("h1", "Changes"), h("span.row.muted", icon("branch"), branch, rest && ` (${rest})`)),
      h("div.split.git", h("div.stack",
        files.length ? h("section", h("ul.files", files.map(f => h("li", h("input", { type: "checkbox", checked: !skip.has(f.path), "aria-label": `Include ${f.path}`, onchange: e => { e.target.checked ? skip.delete(f.path) : skip.add(f.path); sync(); } }), h("button", { type: "button", data: { path: f.path }, onclick: () => show(f) }, h("span.mono", f.path), h("span.tag", WORD[f.status] || WORD[f.status[0]] || f.status))))), msg, h("div.row.end", commit)) : h("p.muted", "Everything is committed."),
        runs > 0 && h("p.muted.small", `${plural(runs, "result file")} in runs/ not shown.`),
        h("section", h("h2", "History"), log.length ? h("ul.log-list", log.map(c => h("li", h("b", c.subject), h("span.muted.small", h("code", c.hash), " ", c.author, " ", time(c.time))))) : h("p.muted", "No commits yet."))), diff));
    sync();
    show(files.find(f => f.path === chosen));
  };
  on("files", () => { if (document.activeElement?.tagName !== "TEXTAREA") load(); }, ctx.signal);
  await load();
}
