import { action } from "../api.js";
import { button, empty, fill, h, icon, iconButton, menuButton, plural, relation, verdict } from "../dom.js";
import { projectSettings, versions } from "../dialogs.js";
import { reportDialog } from "./runs.js";
import { runList } from "../runlist.js";
import { runHref } from "../run.js";
import { files, on, operation, state } from "../store.js";
import { toast } from "../notify.js";

export function requirement(r, project) {
  return h("li", { data: { status: r.status } }, verdict(r.status), h("div.row-text", h("b", r.text || r.name || r.metric), h("span.muted.small", `${r.metric.replace(/_/g, " ")} ${relation(r.op)} ${[].concat(r.value).join(" to ")}${r.tolerance ? ` ± ${r.tolerance}` : ""}${r.actual ? `, last run: ${r.actual}` : ""}`)), r.run ? h("a.small", { href: runHref(project, r.run) }, "Evidence") : h("a.small", { href: `#/p/${project}/study/${r.study}` }, "Open study"));
}

export default function overview(ctx) {
  const id = ctx.route.project, runs = runList({ signal: ctx.signal, limit: 12 });
  const draw = () => {
    const p = state.project;
    if (!p) return;
    ctx.title(p.name);
    const reqs = p.requirements || [], fails = reqs.filter(r => r.status === "fail").length, open = reqs.filter(r => r.status === "unknown").length;
    const readme = files(f => /^readme\.md$/i.test(f.path))[0], reports = files(f => /^reports\/.*\.html$/i.test(f.path));
    fill(ctx.el, h("div.page",
      h("header.page-head", h("div", h("h1", p.name), p.description && h("p.muted", p.description)), h("div.row",
        button("Report", () => reportDialog(id), { icon: "report" }), h("a.ui-button", { href: `#/p/${id}/new`, data: { variant: "primary", size: "sm" } }, icon("plus"), "New study"),
        menuButton(iconButton("more", "More", null, { data: { uiAlign: "end" } }), "Project", () => [readme && { label: "Read me", icon: "text", run: () => { location.hash = `#/p/${id}/file/${readme.path}`; } }, { label: "Earlier versions of files", icon: "rerun", run: () => versions(id) }, { label: "Settings", icon: "settings", run: () => projectSettings(p) }].filter(Boolean)))),
      p.legacy && h("div.alert", { data: { tone: "warn" } }, icon("info"), h("div", h("b", "This folder is not a full Crimson project yet"), h("p", "Crimson can add a manifest and studies for old circuits and scenes. Existing files stay as they are."), button("See what would be added", () => migrate(id)))),
      p.problems?.map(x => h("div.alert", { data: { tone: "bad" } }, icon("error"), h("p", x))),
      h("div.split",
        h("section", h("h2", "Runs", h("a.more", { href: `#/p/${id}/runs` }, "All runs")), runs.el),
        h("div.stack",
          h("section", h("h2", "Requirements", reqs.length > 0 && h("span.muted", fails ? `${fails} failing` : open ? `${open} without evidence` : "all met"), h("a.more", { href: `#/p/${id}/requirements` }, reqs.length ? "Edit" : "Add")), reqs.length ? h("ul.rows.reqs", reqs.map(r => requirement(r, id))) : h("p.muted", "Say what the design must achieve and Crimson checks it after every run.")),
          h("section", h("h2", "Studies", h("a.more", { href: `#/p/${id}/new` }, "New")), p.studies?.length ? h("ul.rows", p.studies.map(s => h("li", h("a.row-link", { href: `#/p/${id}/study/${s.id}` }, icon(s.error ? "error" : "study"), h("span.row-text", h("b", s.title), h("span.muted.small", s.error || [operation(s.operation)?.title || s.operation, s.sweep && "sweep", s.checks && plural(s.checks, "check")].filter(Boolean).join(", "))))))) : empty("study", "No studies yet", "A study is an operation with its parameters and checks, saved in the project.")),
          reports.length > 0 && h("section", h("h2", "Reports"), h("ul.rows", reports.slice(-6).reverse().map(f => h("li", h("a.row-link", { href: `#/p/${id}/file/${f.path}` }, icon("report"), h("span.row-text", h("b", f.name))))))))),
    ));
  };
  on("project files operations", draw, ctx.signal);
  draw();
}

async function migrate(project) {
  try {
    const r = await action("migrate", { project, dry_run: true });
    const { dialog } = await import("../dialogs.js");
    dialog({ title: "Make this a full project", ok: r.added?.length ? "Add these files" : "", body: [h("p", r.added?.length ? "These files would be added:" : "Nothing needs to be added."), h("ul", (r.added || []).map(f => h("li.mono", f))), r.skipped?.length && [h("p", "Left alone:"), h("ul", r.skipped.map(f => h("li.mono.muted", f)))]], onsubmit: async () => { await action("migrate", { project }); toast("Project files added"); } });
  } catch (e) { toast(e.message, { tone: "danger" }); }
}
