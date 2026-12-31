import { button, empty, fill, h, icon, menuButton, iconButton } from "../dom.js";
import { newProject, openFolder, projectSettings } from "../dialogs.js";
import { isOwner, on, state } from "../store.js";

const DOMAIN = { electronics: "pulse", fem: "mesh", cad: "mesh", cfd: "field", physics: "anim", math: "code", numerics: "code", control: "plot", embedded: "terminal" };

export default function home(ctx) {
  ctx.title("Projects");
  const draw = () => {
    const live = id => [...state.active.values()].filter(r => r.project === id).length;
    fill(ctx.el, h("div.page.narrow",
      h("header.page-head", h("h1", "Projects"), h("div.row", isOwner() && button("Open a folder", openFolder, { icon: "folder" }), button("New project", () => newProject(), { icon: "plus", primary: true }))),
      state.projects.length ? h("ul.rows", state.projects.map(p => h("li", h("a.row-link", { href: `#/p/${p.id}` }, icon("folder"), h("span.row-text", h("b", p.name), h("span.muted.mono.small", p.path)), live(p.id) > 0 && h("span.status", { data: { tone: "live" } }, h("span.spin"), `${live(p.id)} running`)), menuButton(iconButton("more", `Actions for ${p.name}`, null, { data: { uiAlign: "end" } }), p.name, () => [{ label: "Settings", icon: "settings", run: () => projectSettings(p) }]))))
        : empty("folder", "No projects yet", "A project is a normal folder with your models, studies and results. Start with an example below, or an empty one."),
      state.examples.length > 0 && [h("h2", "Examples"), h("p.muted", "Each one is a small problem with a known answer. You get your own copy to change."), h("ul.rows", state.examples.map(e => h("li", h("button.row-link", { type: "button", onclick: () => newProject(e.id) }, icon(DOMAIN[e.domain] || "study"), h("span.row-text", h("b", e.name), h("span.muted.small.clamp", e.description)), e.needs?.length > 0 && h("span.muted.small.hide-narrow", `needs ${e.needs.join(", ")}`), icon("plus")))))]));
  };
  on("projects jobs", draw, ctx.signal);
  draw();
}
