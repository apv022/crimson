// A small WebGL2 renderer for the scene view: shaded solids, lines of any
// width, a soft shadow on the ground, and finding what is under the pointer.
// It draws what it is given and keeps no state of the scene.

import { add, cross, dot, qrot, qmul, zTo } from "./scene-data.js";

const SOLID_V = `#version 300 es
layout(location=0) in vec3 p; layout(location=1) in vec3 n; uniform mat4 V, M; uniform vec3 S; uniform vec4 G; out vec3 w, N;
void main(){ vec4 q = M*vec4(p*S, 1.); N = mat3(M)*(n/S);
  if (G.w > 0.) { q.xy -= G.xy*max(q.z - G.z, 0.); q.z = G.z; }
  w = q.xyz; gl_Position = V*q; }`;
// Three programs and not one with a switch: a processor that stands in for a
// graphics card works through both sides of a switch for every pixel.
const shaded = normal => `#version 300 es
precision highp float; in vec3 w, N; uniform vec4 C; uniform vec3 eye; out vec4 o;
void main(){
  vec3 v = normalize(eye - w), n = normalize(${normal});
  float f = dot(n, v); if (f < 0.) { n = -n; f = -f; }
  float k = .42 + .16*n.z + .38*max(dot(n, vec3(.34783, -.49690, .79505)), 0.) + .16*f, s = f*f*f; s *= s; s *= s;
  o = vec4(min(C.rgb*k + .05*s*s, 1.)*C.a, C.a);
}`;
const ROUND_F = shaded("N"), FACET_F = shaded("cross(dFdx(w), dFdy(w))"), PLAIN_F = `#version 300 es
precision mediump float; uniform vec4 C; out vec4 o; void main(){ o = C; }`;
const LINE_V = `#version 300 es
layout(location=0) in vec3 a; layout(location=1) in vec3 b; layout(location=2) in vec4 c; layout(location=3) in float w; uniform mat4 V; uniform vec2 R; uniform float near; out vec4 k;
void main(){
  vec4 A = V*vec4(a, 1.), B = V*vec4(b, 1.); k = vec4(c.rgb*c.a, c.a);
  if (A.w < near && B.w < near) { gl_Position = vec4(2., 2., 2., 1.); return; }
  if (A.w < near) A = mix(A, B, (near - A.w)/(B.w - A.w)); else if (B.w < near) B = mix(B, A, (near - B.w)/(A.w - B.w));
  vec2 s = (B.xy/B.w - A.xy/A.w)*R; s = length(s) > 1e-6 ? normalize(s) : vec2(1., 0.);
  int i = gl_VertexID & 3; vec4 P = i < 2 ? A : B;
  P.xy += ((i & 1) == 0 ? 1. : -1.)*vec2(-s.y, s.x)*w/R*P.w; P.z -= 3e-4*P.w; gl_Position = P;
}`;
const LINE_F = `#version 300 es
precision mediump float; in vec4 k; out vec4 o; void main(){ o = k; }`;

// ---------- shapes of size one ----------
const BOX = () => {
  const p = [], n = [], t = [];
  for (let a = 0; a < 3; a++) for (const s of [-1, 1]) {
    const i = p.length / 3;
    for (const [u, v] of [[-1, -1], [1, -1], [1, 1], [-1, 1]]) { const q = [0, 0, 0], m = [0, 0, 0]; q[a] = s; q[(a + 1) % 3] = u; q[(a + 2) % 3] = v; m[a] = s; p.push(...q); n.push(...m); }
    t.push(i, i + 1, i + 2, i, i + 2, i + 3);
  }
  return { p, n, t };
};
/** A surface turned about z from [radius, height, normal radius, normal height] rings. */
const lathe = (rings, seg = 32) => {
  const p = [], n = [], t = [];
  rings.forEach(([r, z, nr, nz]) => { for (let i = 0; i <= seg; i++) { const a = 2 * Math.PI * i / seg, c = Math.cos(a), s = Math.sin(a); p.push(r * c, r * s, z); n.push(nr * c, nr * s, nz); } });
  for (let j = 0; j + 1 < rings.length; j++) for (let i = 0; i < seg; i++) { const a = j * (seg + 1) + i, b = a + seg + 1; t.push(a, a + 1, b + 1, a, b + 1, b); }
  return { p, n, t };
};
const SHAPES = {
  box: BOX,
  sheet: () => ({ p: [-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, 1, 0], n: [0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1], t: [0, 1, 2, 0, 2, 3] }),
  sphere: () => lathe(Array.from({ length: 17 }, (_, i) => { const a = Math.PI * (i / 16 - 0.5); return [Math.cos(a), Math.sin(a), Math.cos(a), Math.sin(a)]; })),
  cylinder: () => lathe([[0, -1, 0, -1], [1, -1, 0, -1], [1, -1, 1, 0], [1, 1, 1, 0], [1, 1, 0, 1], [0, 1, 0, 1]]),
  cone: () => lathe([[0, 0, 0, -1], [1, 0, 0, -1], [1, 0, 1, 1], [0, 1, 1, 1]], 20),
};

const matrix = ({ p, q: [w, x, y, z] }) => new Float32Array([1 - 2 * (y * y + z * z), 2 * (x * y + w * z), 2 * (x * z - w * y), 0, 2 * (x * y - w * z), 1 - 2 * (x * x + z * z), 2 * (y * z + w * x), 0, 2 * (x * z + w * y), 2 * (y * z - w * x), 1 - 2 * (x * x + y * y), 0, p[0], p[1], p[2], 1]);

/** An orbiting camera. Angles in radians, distance in metres. */
export class Camera {
  constructor() { Object.assign(this, { az: -0.9, el: 0.42, dist: 3, target: [0, 0, 0], fov: 0.62 }); }
  basis() {
    const c = Math.cos(this.el), d = [c * Math.cos(this.az), c * Math.sin(this.az), Math.sin(this.el)], r = [-Math.sin(this.az), Math.cos(this.az), 0];
    return { d, r, u: cross(d, r), eye: add(this.target, d, this.dist) };
  }
  /** w, h: viewport; reach: how far the scene extends from the target. */
  set(w, h, reach) {
    const b = this.basis(), f = 1 / Math.tan(this.fov / 2), near = Math.max(this.dist * 0.02, this.dist - reach * 1.5), far = this.dist + reach * 6, a = (far + near) / (near - far), e = 2 * far * near / (near - far);
    const row = (v, s) => [v[0] * s, v[1] * s, v[2] * s, -dot(v, b.eye) * s], x = row(b.r, f * h / w), y = row(b.u, f), z = row(b.d, 1);
    const m = new Float32Array(16);
    for (let i = 0; i < 4; i++) { m[i * 4] = x[i]; m[i * 4 + 1] = y[i]; m[i * 4 + 2] = a * z[i] + (i === 3 ? e : 0); m[i * 4 + 3] = -z[i]; }
    return Object.assign(this, { V: m, b, w, h, f, near });
  }
  /** World point to pixels; null behind the eye. */
  project(p) {
    const m = this.V, g = i => m[i] * p[0] + m[i + 4] * p[1] + m[i + 8] * p[2] + m[i + 12], w = g(3);
    return w < this.near ? null : [(g(0) / w + 1) * this.w / 2, (1 - g(1) / w) * this.h / 2, w];
  }
  /** The ray through a pixel. */
  ray(x, y) { const u = (2 * x / this.w - 1) * this.w / this.h / this.f, v = (1 - 2 * y / this.h) / this.f; return { from: this.b.eye, dir: [0, 1, 2].map(i => this.b.r[i] * u + this.b.u[i] * v - this.b.d[i]) }; }
}

/** Collects line segments for one picture. Long curves that stay the same go into `curves` and are sent to the graphics card once. */
export class Lines {
  constructor() { this.a = []; this.curves = []; }
  /** points: flat x, y, z, the same array every time; segments: how many of them to draw. */
  curve(points, c, w = 2, segments = points.length / 3 - 1) { if (segments > 0) this.curves.push({ points, c, w, segments }); }
  add(p, q, c, w = 1.5) { this.a.push(p[0], p[1], p[2], q[0], q[1], q[2], c[0], c[1], c[2], c[3] ?? 1, w); }
  strip(points, c, w) { for (let i = 1; i < points.length; i++) this.add(points[i - 1], points[i], c, w); }
}
/** The solids of an arrow's head, and its shaft as a line. */
export function arrow(solids, lines, from, v, c, head) {
  const l = Math.hypot(...v);
  if (!(l > 0)) return;
  const d = v.map(x => x / l), k = Math.min(head, l * 0.6), tip = add(from, v);
  lines.add(from, add(tip, d, -k * 0.9), c, 3);
  solids.push({ shape: "cone", S: [k * 0.38, k * 0.38, k], p: add(tip, d, -k), q: zTo(d), C: c, id: -1 });
}

export class Renderer {
  constructor(canvas) {
    this.canvas = canvas;
    this.start();
  }
  get ok() { return !!this.gl; }
  start() {
    // With alpha, the canvas has the same kind of pixels as our own picture, which the copy in draw() needs. Everything drawn is opaque.
    const gl = this.canvas.getContext("webgl2", { antialias: false, alpha: true, stencil: true });
    if (!gl) return;
    this.own = !gl.getParameter(gl.SAMPLES); // some browsers smooth the edges anyway
    const program = (vs, fs, names) => {
      const p = gl.createProgram();
      for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) { const s = gl.createShader(type); gl.shaderSource(s, src); gl.compileShader(s); gl.attachShader(p, s); }
      gl.linkProgram(p);
      if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error("3-D shader: " + (gl.getProgramInfoLog(p) || "not linked"));
      return { p, u: Object.fromEntries(names.map(n => [n, gl.getUniformLocation(p, n)])) };
    };
    try {
      this.solids = [ROUND_F, FACET_F, PLAIN_F].map(f => program(SOLID_V, f, ["V", "M", "S", "G", "C", "eye"]));
      this.line = program(LINE_V, LINE_F, ["V", "R", "near"]);
    } catch (e) { console.warn(e); return; }
    this.meshes = new Map(); this.curves = new Map();
    // Four corners per segment and not one instance per segment: without a
    // graphics card every instance costs as much as a draw call of its own.
    this.corners = gl.createBuffer(); this.room = 0;
    this.lineArray = gl.createVertexArray(); this.lineBuffer = gl.createBuffer();
    gl.bindVertexArray(this.lineArray); gl.bindBuffer(gl.ARRAY_BUFFER, this.lineBuffer); gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, this.corners);
    [[3, 0], [3, 12], [4, 24], [1, 40]].forEach(([n, at], i) => { gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, n, gl.FLOAT, false, 44, at); });
    gl.bindVertexArray(null);
    gl.enable(gl.DEPTH_TEST); gl.depthFunc(gl.LEQUAL); gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
    this.gl = gl;
  }
  /** shape: the name of a unit shape, or a mesh {positions, triangles}. */
  mesh(shape) {
    let m = this.meshes.get(shape);
    if (m) return m;
    const gl = this.gl, s = typeof shape === "string" ? SHAPES[shape]() : { p: shape.positions, t: shape.triangles };
    m = { vao: gl.createVertexArray(), count: s.t.length, flat: !s.n };
    gl.bindVertexArray(m.vao);
    const put = (i, data) => { gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer()); gl.bufferData(gl.ARRAY_BUFFER, Float32Array.from(data, x => x ?? 0), gl.STATIC_DRAW); gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, 3, gl.FLOAT, false, 0, 0); };
    put(0, s.p); if (s.n) put(1, s.n);
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, gl.createBuffer()); gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, Uint32Array.from(s.t), gl.STATIC_DRAW);
    gl.bindVertexArray(null);
    this.meshes.set(shape, m);
    return m;
  }
  /** Two triangles for each of n segments; the same numbers serve every line. */
  reach(n) {
    if (n <= this.room) return;
    const { gl } = this, t = new Uint32Array((this.room = Math.max(1024, n, this.room * 2)) * 6);
    for (let i = 0; i < this.room; i++) t.set([0, 1, 2, 2, 1, 3].map(k => i * 4 + k), i * 6);
    gl.bindVertexArray(this.lineArray); gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, this.corners); gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, t, gl.STATIC_DRAW); gl.bindVertexArray(null);
  }
  /** The segments of a curve that does not change, kept on the card. */
  curve(points) {
    let m = this.curves.get(points);
    if (m) return m;
    const { gl } = this, n = points.length / 3 - 1, a = new Float32Array(n * 24);
    for (let i = 0; i < n; i++) for (let k = 0; k < 4; k++) for (let j = 0; j < 6; j++) a[(i * 4 + k) * 6 + j] = points[i * 3 + j];
    m = gl.createVertexArray();
    gl.bindVertexArray(m); gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer()); gl.bufferData(gl.ARRAY_BUFFER, a, gl.STATIC_DRAW);
    for (const i of [0, 1]) { gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, 3, gl.FLOAT, false, 24, i * 12); }
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, this.corners); gl.bindVertexArray(null);
    this.curves.set(points, m);
    return m;
  }
  lines(cam, { a: list, curves }) {
    const { gl, line, canvas } = this, n = list.length / 11, k = canvas.width / cam.w;
    if (!n && !curves.length) return;
    this.reach(Math.max(n, ...curves.map(c => c.segments)));
    gl.useProgram(line.p); gl.enable(gl.BLEND); gl.depthMask(false);
    gl.uniformMatrix4fv(line.u.V, false, cam.V); gl.uniform2f(line.u.R, canvas.width, canvas.height); gl.uniform1f(line.u.near, cam.near);
    for (const c of curves) { gl.bindVertexArray(this.curve(c.points)); gl.vertexAttrib4f(2, c.c[0], c.c[1], c.c[2], c.c[3] ?? 1); gl.vertexAttrib1f(3, c.w * k); gl.drawElements(gl.TRIANGLES, c.segments * 6, gl.UNSIGNED_INT, 0); }
    if (n) {
      const a = new Float32Array(n * 44);
      for (let i = 0, o = 0; i < n; i++) for (let c = 0; c < 4; c++, o += 11) { for (let j = 0; j < 10; j++) a[o + j] = list[i * 11 + j]; a[o + 10] = list[i * 11 + 10] * k; }
      gl.bindVertexArray(this.lineArray); gl.bindBuffer(gl.ARRAY_BUFFER, this.lineBuffer); gl.bufferData(gl.ARRAY_BUFFER, a, gl.DYNAMIC_DRAW); gl.drawElements(gl.TRIANGLES, n * 6, gl.UNSIGNED_INT, 0);
    }
    gl.depthMask(true); this.now = null; gl.disable(gl.BLEND);
  }
  /** The view and, for shadows, the ground to flatten on, for all three programs. */
  view(V, eye, G) { for (const { p, u } of this.solids) { const { gl } = this; gl.useProgram(p); gl.uniformMatrix4fv(u.V, false, V); gl.uniform4f(u.G, ...G); if (eye) gl.uniform3f(u.eye, ...eye); this.now = p; } }
  /** plain: in one colour, without light. */
  one(s, plain, C = s.C) {
    const { gl } = this, m = this.mesh(s.shape), { p, u } = this.solids[plain ? 2 : m.flat ? 1 : 0];
    if (this.now !== p) { gl.useProgram(p); this.now = p; }
    gl.uniformMatrix4fv(u.M, false, matrix(s)); gl.uniform3f(u.S, ...s.S.map(x => x || 1e-9)); gl.uniform4f(u.C, C[0], C[1], C[2], C[3] ?? 1);
    gl.bindVertexArray(m.vao); gl.drawElements(gl.TRIANGLES, m.count, gl.UNSIGNED_INT, 0);
  }
  /** Smooth edges come from a picture of our own with four samples a pixel, so that they can be left out where they cost too much. */
  target(w, h) {
    const { gl } = this;
    if (this.soft?.w === w && this.soft.h === h) return this.soft.f;
    if (this.soft) { gl.deleteFramebuffer(this.soft.f); this.soft.b.forEach(b => gl.deleteRenderbuffer(b)); }
    const f = gl.createFramebuffer(), b = [], n = Math.min(4, gl.getParameter(gl.MAX_SAMPLES));
    gl.bindFramebuffer(gl.FRAMEBUFFER, f);
    for (const [at, kind] of [[gl.COLOR_ATTACHMENT0, gl.RGBA8], [gl.DEPTH_STENCIL_ATTACHMENT, gl.DEPTH24_STENCIL8]]) { const r = gl.createRenderbuffer(); b.push(r); gl.bindRenderbuffer(gl.RENDERBUFFER, r); gl.renderbufferStorageMultisample(gl.RENDERBUFFER, n, kind, w, h); gl.framebufferRenderbuffer(gl.FRAMEBUFFER, at, gl.RENDERBUFFER, r); }
    this.soft = { w, h, f: gl.checkFramebufferStatus(gl.FRAMEBUFFER) === gl.FRAMEBUFFER_COMPLETE ? f : null, b };
    return this.soft.f;
  }
  /** Whether the card is still drawing the last picture. Asking for more then only makes a queue. */
  get busy() {
    const { gl, fence } = this;
    if (!gl || !fence || gl.clientWaitSync(fence, 0, 0) === gl.TIMEOUT_EXPIRED) return !!fence;
    gl.deleteSync(fence); this.fence = null;
    return false;
  }
  /**
   * One picture, with smooth edges or without. f: {bg, solids, ghosts: [[solid]], lines, ground: solid or null, shade: ground height or null}.
   * A solid is {shape, S: scale, p, q, C: rgba, id}.
   */
  draw(cam, f, smooth = true) {
    const { gl, canvas } = this, NO = [0, 0, 0, 0];
    const into = smooth && this.own ? this.target(canvas.width, canvas.height) : null;
    gl.bindFramebuffer(gl.FRAMEBUFFER, into);
    gl.viewport(0, 0, canvas.width, canvas.height);
    gl.clearColor(...f.bg, 1); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT | gl.STENCIL_BUFFER_BIT);
    this.view(cam.V, cam.b.eye, NO);
    const clear = s => (s.C[3] ?? 1) < 0.99;
    // The ground comes after what stands on it, so that no pixel is drawn twice.
    for (const s of f.solids) if (!clear(s)) this.one(s);
    if (f.ground) { gl.enable(gl.POLYGON_OFFSET_FILL); gl.polygonOffset(2, 4); this.one(f.ground, true); gl.disable(gl.POLYGON_OFFSET_FILL); }
    if (f.shade != null) { // flattened along the light, each pixel darkened once
      gl.enable(gl.BLEND); gl.enable(gl.STENCIL_TEST); gl.stencilFunc(gl.EQUAL, 0, 255); gl.stencilOp(gl.KEEP, gl.KEEP, gl.INCR); gl.depthMask(false);
      this.view(cam.V, null, [0.12, -0.18, f.shade + cam.dist * 2e-4, 1]);
      for (const s of f.solids) if (s.id >= 0 && !clear(s)) this.one(s, true, [0, 0, 0, 0.16]);
      this.view(cam.V, null, NO); gl.depthMask(true); gl.disable(gl.STENCIL_TEST); gl.disable(gl.BLEND);
    }
    this.lines(cam, f.lines);
    const far = s => -dot(s.p, cam.b.d);
    const glass = f.solids.filter(clear).sort((a, b) => far(b) - far(a));
    if (glass.length) { gl.enable(gl.BLEND); gl.depthMask(false); for (const s of glass) this.one(s); gl.depthMask(true); gl.disable(gl.BLEND); }
    // A ghost shows only its nearest surface, and gives way to the run itself.
    gl.enable(gl.POLYGON_OFFSET_FILL); gl.polygonOffset(1, 2);
    for (const g of f.ghosts || []) {
      gl.colorMask(false, false, false, false); for (const s of g) this.one(s); gl.colorMask(true, true, true, true);
      gl.enable(gl.BLEND); for (const s of g) this.one(s); gl.disable(gl.BLEND);
    }
    gl.disable(gl.POLYGON_OFFSET_FILL);
    gl.bindVertexArray(null);
    if (into) {
      const w = canvas.width, h = canvas.height;
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, into); gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null);
      gl.blitFramebuffer(0, 0, w, h, 0, 0, w, h, gl.COLOR_BUFFER_BIT, gl.NEAREST); gl.invalidateFramebuffer(gl.READ_FRAMEBUFFER, [gl.COLOR_ATTACHMENT0, gl.DEPTH_STENCIL_ATTACHMENT]);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    }
    if (this.fence) gl.deleteSync(this.fence);
    this.fence = gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0); gl.flush();
  }
  /** The id of the solid nearest to a pixel, or -1. Looks at the 9 by 9 pixels around it. */
  pick(cam, solids, x, y) {
    const { gl } = this, n = 9;
    if (!this.fbo) {
      this.fbo = gl.createFramebuffer(); gl.bindFramebuffer(gl.FRAMEBUFFER, this.fbo);
      for (const [at, fmt] of [[gl.COLOR_ATTACHMENT0, gl.RGBA8], [gl.DEPTH_ATTACHMENT, gl.DEPTH_COMPONENT16]]) { const b = gl.createRenderbuffer(); gl.bindRenderbuffer(gl.RENDERBUFFER, b); gl.renderbufferStorage(gl.RENDERBUFFER, fmt, n, n); gl.framebufferRenderbuffer(gl.FRAMEBUFFER, at, gl.RENDERBUFFER, b); }
    }
    const V = Float32Array.from(cam.V), sx = cam.w / n, sy = cam.h / n, cx = 2 * x / cam.w - 1, cy = 1 - 2 * y / cam.h;
    for (let i = 0; i < 16; i += 4) { V[i] = sx * (V[i] - cx * V[i + 3]); V[i + 1] = sy * (V[i + 1] - cy * V[i + 3]); }
    gl.bindFramebuffer(gl.FRAMEBUFFER, this.fbo); gl.viewport(0, 0, n, n); gl.clearColor(0, 0, 0, 0); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    this.view(V, null, [0, 0, 0, 0]);
    for (const s of solids) if (s.id >= 0) this.one(s, true, [((s.id + 1) & 255) / 255, ((s.id + 1) >> 8) / 255, 0, 1]);
    const px = new Uint8Array(n * n * 4);
    gl.readPixels(0, 0, n, n, gl.RGBA, gl.UNSIGNED_BYTE, px); gl.bindFramebuffer(gl.FRAMEBUFFER, null); gl.bindVertexArray(null);
    let best = -1, d = Infinity;
    for (let j = 0; j < n; j++) for (let i = 0; i < n; i++) { const o = (j * n + i) * 4, id = px[o] + px[o + 1] * 256 - 1, r = (i - 4) ** 2 + (j - 4) ** 2; if (id >= 0 && r < d) { d = r; best = id; } }
    return best;
  }
  lost() { this.gl = this.fbo = this.soft = this.fence = null; }
  close() { const g = this.gl; this.lost(); g?.getExtension("WEBGL_lose_context")?.loseContext(); }
}

/** The solids that make up a geom, placed by the body's pose. */
export function place(out, geom, body, C, id) {
  const [a = 0, b = 0, c = 0] = geom.size || [], q = qmul(body.q, geom.quat?.length ? geom.quat : [1, 0, 0, 0]), p = add(body.p, qrot(body.q, geom.pos?.length ? geom.pos : [0, 0, 0])), put = (shape, S, at = p) => out.push({ shape, S, p: at, q, C, id });
  switch (geom.type) {
    case "box": return put("box", [a, b, c]);
    case "sphere": return put("sphere", [a, a, a]);
    case "ellipsoid": return put("sphere", [a, b, c]);
    case "cylinder": return put("cylinder", [a, a, b]);
    case "capsule": { const e = qrot(q, [0, 0, b]); put("cylinder", [a, a, b]); put("sphere", [a, a, a], add(p, e)); return put("sphere", [a, a, a], add(p, e, -1)); }
    case "mesh": return geom.mesh?.triangles?.length && put(geom.mesh, [1, 1, 1]);
  }
}
