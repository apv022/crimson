// Triangle surfaces in WebGL2: turn, zoom, pan, colour by a value, exaggerate
// the displacement. Without WebGL a slower 2D painter draws the same scene.

import { axisLabel, h, num, unit, withUnit } from "../dom.js";
import { on } from "../store.js";
import { colorBar } from "./chart.js";
import { MAPS, THEMES, autoMap, lut, range, spanFor, theme } from "./color.js";
import { csv } from "./plot.js";

const VERT = `#version 300 es
in vec3 p; in vec3 d; in float v; uniform mat4 M; uniform float ex; out float s; out vec3 w;
void main(){ w = p + ex*d; s = v; gl_Position = M*vec4(w,1.); }`;
const FRAG = `#version 300 es
precision highp float; in float s; in vec3 w; uniform sampler2D map; uniform vec2 span; uniform vec3 eye; uniform vec4 flat_; uniform float bands; out vec4 o;
void main(){
  if (flat_.a < 1.5) { o = vec4(flat_.rgb*flat_.a, flat_.a); return; }
  vec3 n = normalize(cross(dFdx(w), dFdy(w)));
  float k = .45 + .55*pow(abs(dot(n, normalize(eye + vec3(.25,.1,.35)))), .8);
  vec3 c = flat_.rgb;
  if (span.x < span.y && s > -1e29) { float t = clamp((s-span.x)/(span.y-span.x), 0., 1.); if (bands > 0.) t = (floor(min(t, .9999)*bands)+.5)/bands; c = texture(map, vec2(t*(255./256.)+.5/256., .5)).rgb; }
  o = vec4(c*k, 1.);
}`;
const rgb = hex => [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255);

export function meshView(view, { signal, wheel } = {}) {
  const m = view.mesh, P = Float32Array.from(m.positions, v => v ?? 0), nv = P.length / 3, T = Uint32Array.from(m.triangles);
  const D = m.displacement?.length === P.length ? Float32Array.from(m.displacement, v => v ?? 0) : null;
  const scalars = m.scalars || [];
  const box = [[Infinity, Infinity, Infinity], [-Infinity, -Infinity, -Infinity]];
  for (let i = 0; i < P.length; i++) { const a = i % 3; if (P[i] < box[0][a]) box[0][a] = P[i]; if (P[i] > box[1][a]) box[1][a] = P[i]; }
  if (!nv) { box[0] = [0, 0, 0]; box[1] = [1, 1, 1]; }
  const C = [0, 1, 2].map(i => (box[0][i] + box[1][i]) / 2), R = Math.hypot(...[0, 1, 2].map(i => box[1][i] - box[0][i])) / 2 || 1;
  let peak = 0;
  if (D) for (let i = 0; i < D.length; i += 3) peak = Math.max(peak, Math.hypot(D[i], D[i + 1], D[i + 2]));
  const auto = peak ? nice(0.2 * R / peak) : 0;
  const flat2d = box[1][2] - box[0][2] < 1e-9 * R;

  const cam = { az: -0.9, el: 0.45, zoom: 1, x: 0, y: 0 };
  if (flat2d) { cam.az = -Math.PI / 2; cam.el = Math.PI / 2; }
  const home = { ...cam };
  let field = scalars.length ? 0 : -1, ex = auto > 1 ? auto : peak ? 1 : 0, map, span, bands = false, cursor = null;
  const vals = () => scalars[field]?.values;
  const pick = i => { field = i; const r = vals() ? range(vals()) : [0, 0]; map = autoMap(r); span = vals() ? spanFor(map, r) : [0, 0]; };
  pick(field);

  // ---------- edges ----------
  const triEdges = () => { const e = new Uint32Array(T.length * 2); for (let i = 0; i < T.length; i += 3) e.set([T[i], T[i + 1], T[i + 1], T[i + 2], T[i + 2], T[i]], i * 2); return e; };
  const edgeSets = { none: () => new Uint32Array(0), given: () => Uint32Array.from(m.edges), outline: () => outline(P, T, R), all: triEdges };
  const cache = {}, edges = k => cache[k] ||= edgeSets[k]();
  let edge = m.edges?.length ? "given" : "outline";

  // ---------- camera ----------
  const axes = () => {
    const { az, el } = cam, d = [Math.cos(el) * Math.cos(az), Math.cos(el) * Math.sin(az), Math.sin(el)], r = [-Math.sin(az), Math.cos(az), 0];
    return { d, r, u: [d[1] * r[2] - d[2] * r[1], d[2] * r[0] - d[0] * r[2], d[0] * r[1] - d[1] * r[0]] };
  };
  const ppu = (w, H) => Math.min(w - 60, H) * 0.47 * cam.zoom / R;
  const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
  const matrix = (w, H) => {
    const { d, r, u } = axes(), s = ppu(w, H), sx = 2 * s / w, sy = 2 * s / H, sz = -1 / (20 * R);
    return [r[0] * sx, u[0] * sy, d[0] * sz, 0, r[1] * sx, u[1] * sy, d[1] * sz, 0, r[2] * sx, u[2] * sy, d[2] * sz, 0,
      -dot(r, C) * sx + 2 * cam.x / w, -dot(u, C) * sy - 2 * cam.y / H, -dot(d, C) * sz, 1];
  };
  const offX = w => vals() ? -34 : 0; // leave room for the colour bar

  // ---------- GPU ----------
  const surface = h("canvas.mesh-gl"), over = h("canvas", { tabindex: 0, role: "img", "aria-label": `${view.title}: 3D surface, ${nv} points. Arrow keys turn, plus and minus zoom.` }), tip = h("div.chart-tip", { hidden: true });
  const el = h("div.chart.mesh", surface, over, tip);
  let gl = null, prog, buf, count = {};
  const init = () => {
    gl = surface.getContext("webgl2", { antialias: true, alpha: false, preserveDrawingBuffer: false });
    if (!gl) return;
    prog = gl.createProgram();
    for (const [type, src] of [[gl.VERTEX_SHADER, VERT], [gl.FRAGMENT_SHADER, FRAG]]) { const s = gl.createShader(type); gl.shaderSource(s, src); gl.compileShader(s); gl.attachShader(prog, s); }
    ["p", "d", "v"].forEach((n, i) => gl.bindAttribLocation(prog, i, n));
    gl.linkProgram(prog);
    if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) { console.warn("3D shader:", gl.getProgramInfoLog(prog)); gl = null; return; }
    gl.useProgram(prog);
    buf = { v: gl.createBuffer(), tri: gl.createBuffer(), line: gl.createBuffer(), tex: gl.createTexture(), u: Object.fromEntries(["M", "ex", "span", "eye", "flat_", "bands"].map(n => [n, gl.getUniformLocation(prog, n)])) };
    const attr = (i, data, size) => { gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer()); gl.bufferData(gl.ARRAY_BUFFER, data, gl.STATIC_DRAW); gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, size, gl.FLOAT, false, 0, 0); };
    attr(0, P, 3);
    if (D) attr(1, D, 3); else gl.vertexAttrib3f(1, 0, 0, 0);
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, buf.tri); gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, T, gl.STATIC_DRAW);
    gl.enable(gl.DEPTH_TEST); gl.depthFunc(gl.LEQUAL); gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
    upload();
  };
  const upload = () => {
    if (!gl) return;
    const v = vals();
    if (v) { gl.bindBuffer(gl.ARRAY_BUFFER, buf.v); gl.bufferData(gl.ARRAY_BUFFER, Float32Array.from(v, x => x == null || !isFinite(x) ? -1e30 : x), gl.STATIC_DRAW); gl.enableVertexAttribArray(2); gl.vertexAttribPointer(2, 1, gl.FLOAT, false, 0, 0); }
    else { gl.disableVertexAttribArray(2); gl.vertexAttrib1f(2, -1e30); }
    gl.bindTexture(gl.TEXTURE_2D, buf.tex);
    gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGB, 256, 1, 0, gl.RGB, gl.UNSIGNED_BYTE, lut(map));
    for (const [k, x] of [[gl.TEXTURE_MIN_FILTER, gl.LINEAR], [gl.TEXTURE_MAG_FILTER, gl.LINEAR], [gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE], [gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE]]) gl.texParameteri(gl.TEXTURE_2D, k, x);
    const e = edges(edge);
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, buf.line); gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, e, gl.STATIC_DRAW); count.line = e.length;
  };
  const solid = t => t === THEMES.light ? "#b9c4d4" : "#8b97ab";
  const paintGL = (w, H, t) => {
    const M = matrix(w, H), u = buf.u;
    M[12] += 2 * offX(w) / w;
    gl.viewport(0, 0, surface.width, surface.height);
    gl.clearColor(...rgb(t.bg), 1); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    gl.uniformMatrix4fv(u.M, false, M); gl.uniform1f(u.ex, ex); gl.uniform3f(u.eye, ...axes().d); gl.uniform1f(u.bands, bands ? 10 : 0);
    gl.uniform2f(u.span, ...(vals() ? span : [1, 0])); gl.uniform4f(u.flat_, ...rgb(solid(t)), 2);
    gl.enable(gl.POLYGON_OFFSET_FILL); gl.polygonOffset(1, 1);
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, buf.tri); gl.drawElements(gl.TRIANGLES, T.length, gl.UNSIGNED_INT, 0);
    gl.disable(gl.POLYGON_OFFSET_FILL);
    if (count.line) {
      gl.enable(gl.BLEND);
      gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, buf.line);
      const dense = count.line > 20000;
      gl.uniform4f(u.flat_, ...rgb("#101216"), dense ? 0.16 : count.line > 3000 ? 0.28 : 0.5); gl.drawElements(gl.LINES, count.line, gl.UNSIGNED_INT, 0);
      if (D && ex && !dense && ghost) { gl.uniform1f(u.ex, 0); gl.uniform4f(u.flat_, ...rgb(t.muted), 0.28); gl.drawElements(gl.LINES, count.line, gl.UNSIGNED_INT, 0); }
      gl.disable(gl.BLEND);
    }
  };
  let ghost = !!D;

  // ---------- 2D fallback ----------
  const project = (w, H) => {
    const { d, r, u } = axes(), s = ppu(w, H), out = new Float32Array(nv * 3), ox = w / 2 + cam.x + offX(w), oy = H / 2 + cam.y;
    for (let i = 0, k = 0; i < nv; i++, k += 3) {
      const x = P[k] - C[0] + (D ? ex * D[k] : 0), y = P[k + 1] - C[1] + (D ? ex * D[k + 1] : 0), z = P[k + 2] - C[2] + (D ? ex * D[k + 2] : 0);
      out[k] = ox + (x * r[0] + y * r[1] + z * r[2]) * s; out[k + 1] = oy - (x * u[0] + y * u[1] + z * u[2]) * s; out[k + 2] = x * d[0] + y * d[1] + z * d[2];
    }
    return out;
  };
  const paint2D = (g, w, H, t) => {
    g.fillStyle = t.bg; g.fillRect(0, 0, w, H);
    const q = project(w, H), v = vals(), table = lut(map), base = rgb(solid(t)).map(x => x * 255);
    if (!turning || T.length < 30000) {
      const n = T.length / 3, order = new Uint32Array(n), depth = new Float32Array(n);
      for (let i = 0; i < n; i++) { order[i] = i; depth[i] = q[T[i * 3] * 3 + 2] + q[T[i * 3 + 1] * 3 + 2] + q[T[i * 3 + 2] * 3 + 2]; }
      order.sort((a, b) => depth[a] - depth[b]);
      g.lineWidth = 0.7;
      for (const i of order) {
        const [a, b, c] = [T[i * 3] * 3, T[i * 3 + 1] * 3, T[i * 3 + 2] * 3], s = ppu(w, H);
        const e = [q[b] - q[a], q[b + 1] - q[a + 1], (q[b + 2] - q[a + 2]) * s], f = [q[c] - q[a], q[c + 1] - q[a + 1], (q[c + 2] - q[a + 2]) * s];
        const nz = e[0] * f[1] - e[1] * f[0], len = Math.hypot(e[1] * f[2] - e[2] * f[1], e[2] * f[0] - e[0] * f[2], nz) || 1, k = 0.45 + 0.55 * Math.abs(nz) / len;
        let col = base;
        if (v) { let x = Math.max(0, Math.min(0.9999, ((v[a / 3] + v[b / 3] + v[c / 3]) / 3 - span[0]) / (span[1] - span[0]))); if (bands) x = (Math.floor(x * 10) + 0.5) / 10; const o = Math.round(x * 255) * 3; col = [table[o], table[o + 1], table[o + 2]]; }
        g.fillStyle = g.strokeStyle = `rgb(${col.map(x => Math.round(x * k))})`;
        g.beginPath(); g.moveTo(q[a], q[a + 1]); g.lineTo(q[b], q[b + 1]); g.lineTo(q[c], q[c + 1]); g.closePath(); g.fill(); g.stroke();
      }
      return;
    }
    const e = edges("outline");
    g.strokeStyle = t.muted; g.lineWidth = 1; g.beginPath();
    for (let i = 0; i < e.length; i += 2) { g.moveTo(q[e[i] * 3], q[e[i] * 3 + 1]); g.lineTo(q[e[i + 1] * 3], q[e[i + 1] * 3 + 1]); }
    g.stroke();
  };

  // ---------- overlay ----------
  const decorate = (g, w, H, t) => {
    if (vals()) colorBar(g, t, w - 72, 16, Math.min(H - 32, 320), lut(map), span, axisLabel(scalars[field].name, scalars[field].unit));
    const { d, r, u } = axes(), o = [40, H - 38];
    g.font = "600 11px system-ui, sans-serif"; g.textAlign = "center"; g.textBaseline = "middle"; g.lineWidth = 2;
    [0, 1, 2].sort((a, b) => d[a] - d[b]).forEach(i => {
      const c = [t.series[7], t.series[5], t.series[0]][i];
      g.strokeStyle = g.fillStyle = c; g.beginPath(); g.moveTo(...o); g.lineTo(o[0] + r[i] * 24, o[1] - u[i] * 24); g.stroke(); g.fillText("xyz"[i], o[0] + r[i] * 33, o[1] - u[i] * 33);
    });
    // Scale bar
    const s = ppu(w, H), len = nice(90 / s), px = len * s;
    if (px > 10 && w > 260) { g.strokeStyle = t.muted; g.fillStyle = t.muted; g.lineWidth = 1.5; g.beginPath(); g.moveTo(92, H - 22); g.lineTo(92, H - 17); g.lineTo(92 + px, H - 17); g.lineTo(92 + px, H - 22); g.stroke(); g.font = "11px system-ui, sans-serif"; g.fillText(withUnit(num(len, 3), m.unit), 92 + px / 2, H - 29); }
    if (cursor) { g.strokeStyle = t.bg; g.lineWidth = 4; g.beginPath(); g.arc(cursor.x, cursor.y, 5, 0, 7); g.stroke(); g.strokeStyle = t.text; g.lineWidth = 1.5; g.stroke(); }
  };

  let raf = 0, turning = false;
  const draw = () => { cancelAnimationFrame(raf); raf = requestAnimationFrame(now); };
  const size = (c, w, H, k) => { const a = Math.round(w * k), b = Math.round(H * k); if (c.width !== a || c.height !== b) { c.width = a; c.height = b; } };
  const now = () => {
    const w = el.clientWidth, H = el.clientHeight, k = Math.min(2.5, devicePixelRatio || 1), t = theme();
    if (w < 30 || H < 30) return;
    size(over, w, H, k);
    const g = over.getContext("2d");
    g.setTransform(k, 0, 0, k, 0, 0); g.clearRect(0, 0, w, H);
    if (gl) { size(surface, w, H, k); paintGL(w, H, t); } else paint2D(g, w, H, t);
    decorate(g, w, H, t);
  };
  init();
  surface.addEventListener("webglcontextlost", e => { e.preventDefault(); gl = null; if (!signal?.aborted) draw(); });
  surface.addEventListener("webglcontextrestored", () => { init(); draw(); });
  const ro = new ResizeObserver(draw);
  ro.observe(el);
  signal?.addEventListener("abort", () => { ro.disconnect(); cancelAnimationFrame(raf); const g = gl; gl = null; g?.getExtension("WEBGL_lose_context")?.loseContext(); });
  on("theme", draw, signal);

  // ---------- input ----------
  const touches = new Map(), at = e => { const b = over.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
  const turn = (dx, dy) => { cam.az -= dx * 0.008; cam.el = Math.max(-Math.PI / 2, Math.min(Math.PI / 2, cam.el + dy * 0.008)); draw(); };
  const zoom = (f, x = el.clientWidth / 2, y = el.clientHeight / 2) => {
    const z = Math.max(0.1, Math.min(400, cam.zoom * f)), q = z / cam.zoom, cx = el.clientWidth / 2 + offX(), cy = el.clientHeight / 2;
    cam.x = (x - cx) - ((x - cx) - cam.x) * q; cam.y = (y - cy) - ((y - cy) - cam.y) * q; cam.zoom = z; draw();
  };
  over.addEventListener("wheel", e => { if (wheel === false && !e.ctrlKey && document.activeElement !== over) return; e.preventDefault(); zoom(Math.exp(-Math.max(-60, Math.min(60, e.deltaY)) * 0.004), ...at(e)); }, { passive: false });
  over.addEventListener("pointerdown", e => { touches.set(e.pointerId, at(e)); over.setPointerCapture(e.pointerId); turning = true; hide(); });
  over.addEventListener("pointermove", e => {
    const p = at(e), w = touches.get(e.pointerId);
    if (!w) return e.pointerType === "mouse" && hoverSoon(p);
    if (touches.size === 2) {
      const o = [...touches].find(([i]) => i !== e.pointerId)[1], len = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1]) || 1;
      cam.x += (p[0] - w[0]) / 2; cam.y += (p[1] - w[1]) / 2;
      zoom(len(p, o) / len(w, o), (p[0] + o[0]) / 2, (p[1] + o[1]) / 2);
    } else if (e.shiftKey || e.buttons & 6) { cam.x += p[0] - w[0]; cam.y += p[1] - w[1]; draw(); } else turn(p[0] - w[0], p[1] - w[1]);
    touches.set(e.pointerId, p);
  });
  const up = e => { touches.delete(e.pointerId); if (!touches.size) { turning = false; draw(); } };
  over.addEventListener("pointerup", up); over.addEventListener("pointercancel", up);
  over.addEventListener("contextmenu", e => e.preventDefault());
  over.addEventListener("pointerleave", () => hide());
  over.addEventListener("dblclick", () => { Object.assign(cam, home); draw(); });
  over.addEventListener("keydown", e => {
    const k = { ArrowLeft: [-12, 0], ArrowRight: [12, 0], ArrowUp: [0, -12], ArrowDown: [0, 12] }[e.key];
    if (k) turn(...k); else if (e.key === "+" || e.key === "=") zoom(1.2); else if (e.key === "-") zoom(1 / 1.2); else if (e.key === "0") { Object.assign(cam, home); draw(); } else return;
    e.preventDefault();
  });
  const hide = () => { cancelAnimationFrame(hoverRaf); if (cursor) { cursor = null; tip.hidden = true; draw(); } };
  let hoverRaf = 0;
  const hoverSoon = p => {
    if (nv > 400000) return;
    cancelAnimationFrame(hoverRaf);
    hoverRaf = requestAnimationFrame(() => {
      const w = el.clientWidth, q = project(w, el.clientHeight);
      let best = -1, z = -Infinity;
      for (let i = 0; i < nv; i++) { const d2 = (q[i * 3] - p[0]) ** 2 + (q[i * 3 + 1] - p[1]) ** 2; if (d2 < 140 && q[i * 3 + 2] - d2 * R * 0.0004 > z) { z = q[i * 3 + 2] - d2 * R * 0.0004; best = i; } }
      if (best < 0) return hide();
      cursor = { x: q[best * 3], y: q[best * 3 + 1] };
      const rows = scalars.map(s => [s.name, withUnit(num(s.values[best]), s.unit)]);
      if (D) rows.push(["displacement", withUnit(num(Math.hypot(D[best * 3], D[best * 3 + 1], D[best * 3 + 2])), m.unit)]);
      tip.replaceChildren(h("div.chart-tip-title", `(${[0, 1, 2].map(i => num(P[best * 3 + i], 4)).join(", ")}) ${unit(m.unit)}`), ...rows.map(([a, b]) => h("div.chart-tip-row", h("span", a), h("b", b))));
      tip.hidden = false;
      const b = tip.getBoundingClientRect(), x = cursor.x + 14 + b.width > w ? cursor.x - 14 - b.width : cursor.x + 14;
      tip.style.transform = `translate(${Math.max(2, x)}px, ${Math.max(2, Math.min(el.clientHeight - b.height - 2, cursor.y - b.height / 2))}px)`;
      draw();
    });
  };

  const look = (az, e) => { Object.assign(cam, home, { az, el: e }); draw(); };
  const HALF = Math.PI / 2, views = { "": "View", iso: "Isometric", top: "Top (−z)", front: "Front (+y)", side: "Side (−x)" };
  const setEx = v => { ex = v; slider.value = v <= 0 ? 0 : 1 + 99 * Math.log(1 + v) / Math.log(1 + top); out.textContent = `×${num(v, 3)}`; draw(); };
  const top = Math.max(10, auto * 10), out = h("output.num");
  const slider = h("input", { type: "range", min: 0, max: 100, step: 0.5, "aria-label": "Displacement exaggeration", oninput: () => { const s = +slider.value; ex = s < 1 ? 0 : Math.exp((s - 1) / 99 * Math.log(1 + top)) - 1; ex = +ex.toPrecision(2); out.textContent = `×${num(ex, 3)}`; draw(); } });
  if (D) setEx(ex);
  return {
    el: h("div.view-plot", el, D && h("div.playbar", h("span", "Displacement"), slider, out,
      h("button.ui-button", { type: "button", data: { size: "sm", variant: "quiet" }, onclick: () => setEx(1) }, "True scale"), auto > 1 && h("button.ui-button", { type: "button", data: { size: "sm", variant: "quiet" }, onclick: () => setEx(auto) }, "Auto"))),
    chart: { reset: () => { Object.assign(cam, home); draw(); }, zoom: f => zoom(1 / f), draw },
    software: !gl,
    toggles: [scalars.length && { label: "bands", on: () => bands, set: v => { bands = v; draw(); } }, D && { label: "original", on: () => ghost, set: v => { ghost = v; draw(); } }].filter(Boolean),
    choices: [
      scalars.length && { label: "Colour by", value: () => String(field), options: { ...Object.fromEntries(scalars.map((s, i) => [i, s.name])), "-1": "Plain" }, set: v => { pick(+v); upload(); draw(); } },
      { label: "Edges", value: () => edge, options: { ...(m.edges?.length ? { given: "Edges" } : { outline: "Outline" }), all: "All triangles", none: "No edges" }, set: v => { edge = v; upload(); draw(); } },
      { label: "Direction", value: () => "", options: views, set: v => ({ iso: () => look(-0.9, 0.45), top: () => look(-HALF, HALF), front: () => look(-HALF, 0), side: () => look(0, 0) })[v]?.(), momentary: true },
    ].filter(Boolean),
    exports: {
      png: () => {
        const w = Math.max(600, el.clientWidth), H = Math.max(400, el.clientHeight), t = THEMES.light, c = h("canvas", { width: w * 2, height: (H + 30) * 2 }), g = c.getContext("2d");
        const keep = cursor;
        cursor = null;
        g.scale(2, 2); g.fillStyle = t.bg; g.fillRect(0, 0, w, H + 30);
        g.fillStyle = t.text; g.font = "600 14px system-ui, sans-serif"; g.textBaseline = "top"; g.fillText(view.title, 16, 9);
        g.translate(0, 30);
        if (gl) { size(surface, w, H, 2); paintGL(w, H, t); g.drawImage(surface, 0, 0, w, H); } else paint2D(g, w, H, t);
        decorate(g, w, H, t);
        cursor = keep;
        draw();
        return new Promise(r => c.toBlob(r, "image/png"));
      },
      csv: () => csv([["x", "y", "z"].map(a => axisLabel(a, m.unit)).concat(D ? ["ux", "uy", "uz"].map(a => axisLabel(a, m.unit)) : [], scalars.map(s => axisLabel(s.name, s.unit))),
        ...Array.from({ length: nv }, (_, i) => [P[i * 3], P[i * 3 + 1], P[i * 3 + 2], ...(D ? [D[i * 3], D[i * 3 + 1], D[i * 3 + 2]] : []), ...scalars.map(s => s.values[i])])]),
    },
  };
}

/** 1, 2 or 5 times a power of ten, not above v. */
function nice(v) { const e = 10 ** Math.floor(Math.log10(v)), k = v / e; return (k >= 5 ? 5 : k >= 2 ? 2 : 1) * e; }

/** Edges where the surface bends sharply or ends; coincident vertices count as one. */
function outline(P, T, R) {
  if (T.length > 1800000) return new Uint32Array(0);
  const ids = new Map(), weld = new Uint32Array(P.length / 3), q = 1e5 / R;
  for (let i = 0; i < weld.length; i++) { const k = `${Math.round(P[i * 3] * q)},${Math.round(P[i * 3 + 1] * q)},${Math.round(P[i * 3 + 2] * q)}`; let v = ids.get(k); if (v === undefined) ids.set(k, v = i); weld[i] = v; }
  const seen = new Map(), out = [];
  for (let i = 0; i < T.length; i += 3) {
    const v = [T[i], T[i + 1], T[i + 2]], p = v.map(k => [P[k * 3], P[k * 3 + 1], P[k * 3 + 2]]);
    const a = [0, 1, 2].map(k => p[1][k] - p[0][k]), b = [0, 1, 2].map(k => p[2][k] - p[0][k]);
    const n = [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]], l = Math.hypot(...n);
    if (!l) continue;
    for (let k = 0; k < 3; k++) {
      const x = v[k], y = v[(k + 1) % 3], wx = weld[x], wy = weld[y], key = wx < wy ? wx * 4294967296 + wy : wy * 4294967296 + wx, s = seen.get(key);
      if (!s) seen.set(key, { n: n.map(c => c / l), x, y, c: 1 });
      else { s.c++; if (Math.abs(s.n[0] * n[0] + s.n[1] * n[1] + s.n[2] * n[2]) / l < 0.87) s.sharp = true; }
    }
  }
  for (const s of seen.values()) if (s.sharp || s.c === 1) out.push(s.x, s.y);
  return Uint32Array.from(out);
}
