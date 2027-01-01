import { axisLabel, button, h, num } from "../dom.js";
import { csv } from "./plot.js";

const PAGE = 500;
/** A sortable table. link(column, value) may return an href for a cell. */
export function tableView(view, { link } = {}) {
  const t = view.table, cols = t.columns || [];
  let rows = t.rows || [], by = -1, dir = 1, shown = PAGE;
  const numeric = cols.map((_, i) => rows.some(r => typeof r[i] === "number") && rows.every(r => r[i] == null || typeof r[i] === "number"));
  const body = h("tbody"), more = h("div.row.pad");
  const draw = () => {
    body.replaceChildren(...rows.slice(0, shown).map(r => h("tr", cols.map((c, i) => {
      const v = r[i], href = link?.(c, v);
      return h("td", { class: numeric[i] ? "num" : typeof v === "string" && v.length > 32 ? "" : "nw", title: typeof v === "number" ? String(v) : null }, href ? h("a", { href }, v) : v == null ? "–" : num(v, 6));
    }))));
    more.replaceChildren(...(rows.length > shown ? [button(`Show more (${rows.length - shown} left)`, () => { shown += PAGE * 4; draw(); })] : []));
  };
  const heads = cols.map((c, i) => h("th", { scope: "col", "aria-sort": "none", class: numeric[i] ? "num" : "" }, h("button", { type: "button", onclick: () => {
    dir = by === i ? -dir : 1; by = i;
    rows = [...rows].sort((a, b) => { const x = a[i], y = b[i]; if (x == null || y == null) return x == null ? 1 : -1; return (typeof x === "number" && typeof y === "number" ? x - y : String(x).localeCompare(String(y), undefined, { numeric: true })) * dir; });
    heads.forEach((th, k) => th.setAttribute("aria-sort", k !== i ? "none" : dir > 0 ? "ascending" : "descending"));
    draw();
  } }, axisLabel(c.name, c.unit))));
  draw();
  return { el: h("div.table-wrap", { tabindex: 0, role: "region", "aria-label": `Table: ${view.title}` }, h("table.data", h("thead", h("tr", heads)), body), !rows.length && h("p.pad.muted", "No rows."), more),
    exports: { csv: () => csv([cols.map(c => axisLabel(c.name, c.unit)), ...rows]) } };
}
