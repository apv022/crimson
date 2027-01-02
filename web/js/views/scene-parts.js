// The parts of a 3-D scene as a tree, and what is known about the chosen one.

import { fill, h, icon, iconButton, num, unit, withUnit } from "../dom.js";
import { DEG, add, qrot, radius, toRPY, touching } from "./scene-data.js";

const MANY = 1500;
const tidy = (v, d) => +v.toFixed(d);
export const vec = (v, u, d = 4) => `${v.map(x => num(tidy(x, 9), d)).join(", ")}${u ? " " + unit(u) : ""}`;
export const angle = (j, v, d = 5) => v == null ? "not recorded" : j.type === "slide" ? withUnit(num(v, d), "m") : `${num(v * DEG, d)}° (${withUnit(num(v, d), "rad")})`;
const capital = s => s.replace(/[_-]/g, " ").replace(/^./, c => c.toUpperCase());

/** V: the scene view's shared state (scene.js). */
export function partsTree(V) {
  const { m } = V, rows = new Map(), kids = new Map(), shut = new Set();
  for (const b of m.bodies) (kids.get(b.pi) || kids.set(b.pi, []).get(b.pi)).push(b);
  const el = h("div.tree.scene-tree", { role: "tree", "aria-label": "Parts" });
  const draw = () => {
    const out = [], stack = [...(kids.get(-1) || [])].reverse().map(b => [b, 1]), had = el.contains(document.activeElement);
    rows.clear();
    while (stack.length && out.length < MANY) {
      const [b, level] = stack.pop(), sub = kids.get(b.i), open = !shut.has(b.i), j = b.joints.filter(x => x.type !== "free");
      const row = h("button", { type: "button", role: "treeitem", tabindex: -1, "aria-level": level, "aria-expanded": sub ? String(open) : null, "aria-selected": String(b.i === V.selected), style: { "--depth": level - 1 }, onclick: () => V.select(b.i === V.selected ? -1 : b.i) },
        h("i.twist", { onclick: e => { if (!sub) return; e.stopPropagation(); flip(b.i); } }, sub && icon(open ? "chevron-down" : "chevron-end")), h("span", b.name), j.length > 0 && h("span.muted", j.map(x => x.name === b.name ? x.type : `${x.type} ${x.name}`).join(", ")), b.joints.some(x => x.type === "free") && h("span.muted", "free"));
      rows.set(b.i, row); out.push(row);
      if (sub && open) for (const c of [...sub].reverse()) stack.push([c, level + 1]);
    }
    fill(el, out, m.bodies.length > MANY && h("p.none", `The first ${MANY} of ${m.bodies.length} parts.`));
    const at = rows.get(V.selected) || out[0];
    if (at) { at.tabIndex = 0; if (had) at.focus(); }
  };
  const flip = i => { shut.has(i) ? shut.delete(i) : shut.add(i); draw(); };
  el.addEventListener("keydown", e => {
    const list = [...rows.values()], ids = [...rows.keys()], i = list.indexOf(document.activeElement);
    if (i < 0) return;
    const go = n => { if (!list[n]) return; list[i].tabIndex = -1; list[n].tabIndex = 0; list[n].focus(); }, open = list[i].getAttribute("aria-expanded");
    if (e.key === "ArrowDown") go(i + 1); else if (e.key === "ArrowUp") go(i - 1); else if (e.key === "Home") go(0); else if (e.key === "End") go(list.length - 1);
    else if (e.key === "ArrowRight") open === "false" ? flip(ids[i]) : go(i + 1); else if (e.key === "ArrowLeft") open === "true" ? flip(ids[i]) : go(ids.indexOf(m.bodies[ids[i]].pi));
    else return;
    e.preventDefault();
  });
  draw();
  return { el, select() {
    let opened = false;
    for (let i = m.bodies[V.selected]?.pi ?? -1; i >= 0; i = m.bodies[i].pi) opened = shut.delete(i) || opened;
    if (opened) draw();
    for (const [i, r] of rows) r.setAttribute("aria-selected", String(i === V.selected));
    rows.get(V.selected)?.scrollIntoView({ block: "nearest" });
  } };
}

/** Mass, inertia and where they come from, and the part's state at the shown time. */
export function inspector(V, b) {
  const { m, S } = V, reach = Math.max(2e-3, 0.03 * Math.max(0, ...b.geoms.map(radius)));
  const row = (a, ...v) => h("div", h("dt", a), h("dd", v)), from = k => b.info[k] && h("span.scene-from", b.info[k]), rest = Object.entries(b.info).filter(([k]) => !["mass", "inertia", "com"].includes(k));
  const live = []; // [element, what it says now]
  const now = (label, read) => { const dd = h("dd"), line = h("div", h("dt", label), dd); live.push([dd, line, read]); return line; };
  const joints = b.joints.filter(j => j.type !== "free"), force = j => j.type === "slide" ? "N" : "N*m";
  const when = h("p.scene-now");
  const el = h("section.scene-card", { "aria-label": `Part ${b.name}` }, h("header", h("h2.ui-truncate", b.name), h("span.grow"), iconButton("close", "Close", () => V.select(-1))),
    V.setup && h("p.muted.small", "From the last check or simulation. What was changed here since is not in these numbers."),
    h("dl.kv", row("Mass", b.mass ? withUnit(num(b.mass, 5), "kg") : "none recorded", from("mass")),
      b.inertia.length > 0 && row("Inertia", vec(b.inertia, "kg*m^2"), h("span.scene-from", `${b.inertia.length === 3 ? "about its principal axes" : "xx, yy, zz, xy, xz, yz"} through the centre of mass`), from("inertia")),
      b.com && row("Centre of mass", vec(b.com, "m"), h("span.scene-from", "in the part's own frame"), from("com")), b.parent && row("Attached to", b.parent), rest.map(([k, v]) => row(capital(k), v))), when,
    h("dl.kv", now("Position", () => vec(V.W[b.i].p, "m")), now("Roll, pitch, yaw", () => vec(toRPY(V.W[b.i].q).map(x => x * DEG), "deg", 4)), b.com && now("Centre of mass", () => vec(add(V.W[b.i].p, qrot(V.W[b.i].q, b.com)), "m")),
      joints.map(j => [now(`Joint ${j.name}`, () => j.type === "ball" ? "ball joint" : angle(j, V.posing ? V.pose.joints[j.name] ?? m.value(j, 0) : m.value(j, V.k))),
        j.range && row("Its limits", j.type === "slide" ? vec(j.range, "m") : vec(j.range.map(x => x * DEG), "deg")),
        j.force.length > 0 && now(j.type === "slide" ? "Actuator force" : "Actuator torque", () => V.posing ? "" : m.force(j, V.k) == null ? "not recorded" : `${withUnit(num(m.force(j, V.k), 5), force(j))}${j.limit ? `, limit ${withUnit(num(j.limit, 4), force(j))}` : ""}`)]),
      S.contacts && now("Contacts on its surface", () => { if (V.posing) return ""; const list = touching(b, V.W[b.i], m.contacts(V.k), reach); return !list ? "" : list.length ? `${list.length}, together ${withUnit(num(Math.hypot(...list.reduce((s, c) => add(s, c.f), [0, 0, 0])), 4), "N")}` : "none"; })));
  return { el, update() {
    const head = V.posing ? "In this pose" : m.still ? "As placed" : `At ${withUnit(num(m.time[V.k], 5), "s")}`;
    if (when.textContent !== head) when.textContent = head;
    for (const [dd, line, read] of live) { const s = read(); if (dd.textContent !== s) { dd.textContent = s; line.hidden = !s; } }
  } };
}
