// Moving joints and loose things by hand: sliders, numbers, dragging a part,
// and the three arrows of a chosen thing. This follows the joints and nothing
// else. What gravity, contacts and motors do is up to the simulation.

import { button, fill, h, iconButton, unit } from "../dom.js";
import { DEG, add, cross, dot, fromRPY, qrot, toRPY, unitVec } from "./scene-data.js";

const AXES = [[1, 0, 0], [0, 1, 0], [0, 0, 1]], tidy = (v, d) => +v.toFixed(d);

/** V: the scene view's shared state. V.setup, if any: {objects: Set of names that may be placed, reset(), onpose()}. */
export function posing(V) {
  const { m, cam } = V, setup = V.setup;
  const turning = m.joints.filter(j => (j.type === "hinge" || j.type === "slide") && j.bi >= 0);
  const loose = m.bodies.filter(b => b.joints.some(j => j.type === "free") || setup?.objects.has(b.name));
  const of = j => V.pose.joints[j.name] ?? m.q(j, 0), at = b => V.pose.bodies[b.name] || m.pose(b, 0);
  const within = (j, v) => j.range ? Math.max(j.range[0], Math.min(j.range[1], v)) : v;
  const moved = () => { fields.forEach(f => f()); setup?.onpose(); V.dirty(); };
  let fields = [];

  // ---------- numbers and sliders ----------
  const number = (name, aria, get, set, u, step, digits) => {
    const i = h("input.ui-input", { type: "number", step, inputmode: "decimal", "aria-label": name ? `${aria}, ${name}` : aria, onchange: () => { const v = parseFloat(i.value); if (isFinite(v) && Math.abs(v) < 1e6) { set(v); i.blur(); moved(); } else i.value = tidy(get(), digits); }, onkeydown: e => { if (e.key === "Enter") i.blur(); } });
    fields.push(() => { if (document.activeElement !== i) i.value = tidy(get(), digits); });
    return h("label.scene-num", h("span", name), i, h("span.muted", unit(u)));
  };
  const slider = j => {
    const slide = j.type === "slide", s = slide ? 1 : DEG, [lo, hi] = j.range || (slide ? [-V.rig, V.rig] : [-Math.PI, Math.PI]), u = slide ? "m" : "deg";
    const r = h("input", { type: "range", min: lo, max: hi, step: (hi - lo) / 1000, "aria-label": `Joint ${j.name}`, oninput: () => { V.pose.joints[j.name] = within(j, +r.value); moved(); } });
    fields.push(() => { r.value = of(j); r.setAttribute("aria-valuetext", `${tidy(of(j) * s, 3)} ${unit(u)}`); });
    return h("div.scene-joint", h("span.field-label", j.name, h("span.opt", j.range ? `${tidy(lo * s, slide ? 4 : 1)} to ${tidy(hi * s, slide ? 4 : 1)}${slide ? " m" : "°"}` : "no limits")), r,
      number("", `Joint ${j.name}, value`, () => of(j) * s, v => { V.pose.joints[j.name] = within(j, v / s); }, u, slide ? 0.01 : 1, slide ? 4 : 2));
  };
  const placers = new Map();
  /** One thing that can be placed anywhere. Opening it chooses it, which shows its arrows. */
  const placer = b => {
    const where = h("span.muted"), d = h("details.scene-free", { open: loose.length < 3 }, h("summary", { onclick: () => { if (!d.open) V.select(b.i); } }, b.name, where), h("div", numbers(b)));
    fields.push(() => { where.textContent = at(b).p.map(x => tidy(x, 3)).join(", ") + " m"; });
    placers.set(b.i, d);
    return d;
  };
  const numbers = b => [
    ["x", "y", "z"].map((a, i) => number(a, b.name, () => at(b).p[i], v => { const w = at(b), p = [...w.p]; p[i] = v; V.pose.bodies[b.name] = { p, q: w.q }; }, "m", 0.01, 4)),
    ["roll", "pitch", "yaw"].map((a, i) => number(a, b.name, () => toRPY(at(b).q)[i] * DEG, v => { const w = at(b), e = toRPY(w.q); e[i] = v / DEG; V.pose.bodies[b.name] = { p: [...w.p], q: fromRPY(e) }; }, "deg", 1, 2))];
  /** Point out the numbers of the chosen thing. */
  const chose = () => { for (const [i, f] of placers) { f.dataset.on = String(i === V.selected); if (i === V.selected) f.open = true; } placers.get(V.selected)?.scrollIntoView({ block: "nearest" }); };
  const card = () => {
    fields = [];
    const foot = h("div.row"), some = () => Object.keys(V.pose.joints).length + Object.keys(V.pose.bodies).length > 0;
    const el = h("section.scene-card.scene-pose", { "aria-label": "Start pose" }, h("header", h("h2", "Start pose"), h("span.grow"), !setup && iconButton("close", "Close", () => V.setPosing(false))),
      h("p.muted.small", "A preview of where things stand, not physics. Use the sliders, or drag a part in the picture."), turning.map(slider), loose.slice(0, 60).map(placer), foot);
    fields.push(() => fill(foot,
      setup ? button("Back to the saved pose", () => { setup.reset(); moved(); }, { icon: "undo", quiet: true, disabled: !setup.changed() })
        : [V.experiment && button("Use as the start", () => V.takePose(), { icon: "edit", disabled: !some(), title: `Opens ${V.experiment} in the lab with this pose` }), button("Put it back", () => { V.pose = { joints: {}, bodies: {} }; moved(); }, { icon: "undo", quiet: true, disabled: !some() })]));
    fields.forEach(f => f());
    return { el, update() {}, refresh: () => fields.forEach(f => f()) };
  };

  // ---------- dragging ----------
  const meet = (x, y, o, n) => { const r = cam.ray(x, y), d = dot(r.dir, n); if (Math.abs(d) < 1e-6) return null; const s = dot(add(o, r.from, -1), n) / d; return s > 0 ? add(r.from, r.dir, s) : null; };
  /** How far along the line o + s a the pointer is. */
  const along = (x, y, o, a) => { const r = cam.ray(x, y), w = add(o, r.from, -1), b = dot(a, r.dir), c = dot(r.dir, r.dir), D = c - b * b; return D < 1e-3 * c ? null : (b * dot(r.dir, w) - c * dot(a, w)) / D; };
  const chosen = () => V.posing && V.selected >= 0 && loose.includes(m.bodies[V.selected]) ? m.bodies[V.selected] : null;
  /** The arrows of the chosen thing: {axis, from, to} in the world. */
  const arrows = () => { const b = chosen(); if (!b) return []; const o = V.W[b.i].p, l = cam.dist * 0.13; return AXES.map((a, i) => ({ i, a, from: o, to: add(o, a, l) })); };
  const arrowAt = (x, y, reach) => {
    let best = null, d = reach;
    for (const r of arrows()) {
      const p = cam.project(r.from), q = cam.project(r.to);
      if (!p || !q) continue;
      const u = [q[0] - p[0], q[1] - p[1]], L = Math.hypot(...u);
      if (L < 8) continue; // it points at the eye
      const s = Math.max(0.25, Math.min(1.12, ((x - p[0]) * u[0] + (y - p[1]) * u[1]) / (L * L))), e = Math.hypot(x - p[0] - s * u[0], y - p[1] - s * u[1]);
      if (e < d) { d = e; best = r; }
    }
    return best;
  };
  /** Take hold of an arrow, or of the joint or thing that carries body i. */
  const grab = (i, x, y, reach) => {
    const arrow = arrowAt(x, y, reach);
    if (arrow) {
      const b = chosen(), w = at(b), s0 = along(x, y, w.p, arrow.a);
      return s0 == null ? null : { move(px, py) { const s = along(px, py, w.p, arrow.a); if (s != null) V.pose.bodies[b.name] = { p: add(w.p, arrow.a, s - s0), q: w.q }; moved(); } };
    }
    const W = V.W;
    for (; i >= 0; i = m.bodies[i].pi) {
      const b = m.bodies[i];
      if (loose.includes(b)) { // over the ground; its arrows lift it
        const w = at(b), a = meet(x, y, w.p, [0, 0, 1]);
        return a && { move(px, py) { const c = meet(px, py, w.p, [0, 0, 1]); if (c) V.pose.bodies[b.name] = { p: add(w.p, add(c, a, -1)), q: w.q }; moved(); } };
      }
      const j = b.joints.find(q => turning.includes(q));
      if (!j) continue;
      const o = add(W[i].p, qrot(W[i].q, j.anchor)), a = unitVec(qrot(W[i].q, j.axis)), across = Math.abs(dot(a, cam.b.d)) < 0.2;
      let v = of(j), lx = x, ly = y;
      return { move(px, py) {
        if (j.type === "slide") { const s = along(lx, ly, o, a), e = along(px, py, o, a); if (s != null && e != null) v += e - s; }
        else if (!across) { const p = meet(lx, ly, o, a), q = meet(px, py, o, a); if (p && q) { const u = add(p, o, -1), w = add(q, o, -1); v += Math.atan2(dot(cross(u, w), a), dot(u, w)); } }
        else { const s = cross(a, cam.b.d); v += ((px - lx) * dot(s, cam.b.r) - (py - ly) * dot(s, cam.b.u)) * 0.01; } // the axis lies across the view
        V.pose.joints[j.name] = within(j, v); lx = px; ly = py;
        moved();
      } };
    }
    return null;
  };
  return { chose, possible: turning.length + loose.length > 0, turning, loose, card, grab, arrows, arrowAt };
}
