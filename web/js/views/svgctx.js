// The part of the canvas 2D API our charts use, writing SVG instead, so an
// exported SVG is drawn by the same code as the screen.

const esc = s => String(s).replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
const f = v => +v.toFixed(2);

export class SvgCtx {
  constructor(w, h) {
    Object.assign(this, { w, h, out: [], defs: [], d: "", stack: [], close: 0, clips: 0, dash: [], m: [1, 0, 0, 1, 0, 0],
      fillStyle: "#000", strokeStyle: "#000", lineWidth: 1, globalAlpha: 1, font: "12px sans-serif", textAlign: "start", textBaseline: "alphabetic", lineJoin: "miter", lineCap: "butt" });
    this.canvas = { width: w, height: h };
  }
  state() { const { fillStyle, strokeStyle, lineWidth, globalAlpha, font, textAlign, textBaseline, dash, close, m, lineJoin, lineCap } = this; return { fillStyle, strokeStyle, lineWidth, globalAlpha, font, textAlign, textBaseline, dash, close, m, lineJoin, lineCap }; }
  save() { this.stack.push(this.state()); }
  restore() { const s = this.stack.pop(); for (let i = s.close; i < this.close; i++) this.out.push("</g>"); Object.assign(this, s); }
  pt(x, y) { const [a, b, c, d, e, g] = this.m; return [f(a * x + c * y + e), f(b * x + d * y + g)]; }
  translate(x, y) { const [a, b, c, d, e, g] = this.m; this.m = [a, b, c, d, a * x + c * y + e, b * x + d * y + g]; }
  rotate(t) { const [a, b, c, d, e, g] = this.m, s = Math.sin(t), k = Math.cos(t); this.m = [a * k + c * s, b * k + d * s, c * k - a * s, d * k - b * s, e, g]; }
  beginPath() { this.d = ""; }
  moveTo(x, y) { this.d += "M" + this.pt(x, y).join(" "); }
  lineTo(x, y) { this.d += (this.d ? "L" : "M") + this.pt(x, y).join(" "); }
  closePath() { this.d += "Z"; }
  rect(x, y, w, h) { this.moveTo(x, y); this.lineTo(x + w, y); this.lineTo(x + w, y + h); this.lineTo(x, y + h); this.closePath(); }
  arc(x, y, r) { const [a, b] = this.pt(x - r, y), [c, d] = this.pt(x + r, y); this.d += `M${a} ${b}A${f(r)} ${f(r)} 0 1 0 ${c} ${d}A${f(r)} ${f(r)} 0 1 0 ${a} ${b}Z`; }
  clip() { const id = "c" + ++this.clips; this.defs.push(`<clipPath id="${id}"><path d="${this.d}"/></clipPath>`); this.out.push(`<g clip-path="url(#${id})">`); this.close++; }
  setLineDash(d) { this.dash = d; }
  alpha() { return this.globalAlpha < 1 ? ` opacity="${this.globalAlpha}"` : ""; }
  stroke() { if (this.d) this.out.push(`<path d="${this.d}" fill="none" stroke="${this.strokeStyle}" stroke-width="${this.lineWidth}" stroke-linejoin="round"${this.dash.length ? ` stroke-dasharray="${this.dash}"` : ""}${this.alpha()}/>`); }
  fill() { if (this.d) this.out.push(`<path d="${this.d}" fill="${this.fillStyle}"${this.alpha()}/>`); }
  fillRect(x, y, w, h) { const d = this.d; this.d = ""; this.rect(x, y, w, h); this.fill(); this.d = d; }
  strokeRect(x, y, w, h) { const d = this.d; this.d = ""; this.rect(x, y, w, h); this.stroke(); this.d = d; }
  measureText(s) { SvgCtx.probe ||= document.createElement("canvas").getContext("2d"); SvgCtx.probe.font = this.font; return SvgCtx.probe.measureText(s); }
  fillText(s, x, y) {
    const [px, py] = this.pt(x, y), size = parseFloat(/([\d.]+)px/.exec(this.font)?.[1] || 12), rot = Math.atan2(this.m[1], this.m[0]) * 180 / Math.PI;
    const dy = { middle: size * 0.35, top: size * 0.8, bottom: -size * 0.2 }[this.textBaseline] || 0;
    this.out.push(`<text x="0" y="${f(dy)}" transform="translate(${px} ${py})${rot ? ` rotate(${f(rot)})` : ""}" font-size="${size}" font-family="system-ui, sans-serif"${/^(600|bold)/.test(this.font) ? ' font-weight="600"' : ""} text-anchor="${{ center: "middle", right: "end", end: "end" }[this.textAlign] || "start"}" fill="${this.fillStyle}"${this.alpha()}>${esc(s)}</text>`);
  }
  drawImage(img, ...a) {
    const [x, y, w, h] = a.length > 4 ? a.slice(4) : a;
    const c = document.createElement("canvas");
    if (a.length > 4) { c.width = Math.max(1, a[2]); c.height = Math.max(1, a[3]); c.getContext("2d").drawImage(img, a[0], a[1], a[2], a[3], 0, 0, c.width, c.height); }
    else { c.width = img.width; c.height = img.height; c.getContext("2d").drawImage(img, 0, 0); }
    this.out.push(`<image x="${f(x)}" y="${f(y)}" width="${f(w)}" height="${f(h)}" preserveAspectRatio="none"${this.imageSmoothingEnabled === false ? ' image-rendering="pixelated"' : ""} href="${c.toDataURL("image/png")}"/>`);
  }
  toString() {
    return `<svg xmlns="http://www.w3.org/2000/svg" width="${this.w}" height="${this.h}" viewBox="0 0 ${this.w} ${this.h}">\n<defs>${this.defs.join("")}</defs>\n${this.out.join("\n")}${"</g>".repeat(this.close)}\n</svg>\n`;
  }
}
