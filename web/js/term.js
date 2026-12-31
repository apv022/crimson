// A small terminal emulator: the xterm control sequences that shells,
// editors, pagers and REPLs use. Rows are plain DOM text, so selecting,
// copying and screen readers work as on any page.

import { h } from "./dom.js";

const PLAIN = "";
const key = a => a.fg == null && a.bg == null && !a.f ? PLAIN : `${a.fg ?? ""}|${a.bg ?? ""}|${a.f}`;
const BOLD = 1, DIM = 2, ITALIC = 4, UNDER = 8, INVERSE = 16, HIDDEN = 32, STRIKE = 64;
const DEC = Object.fromEntries([..."jklmnqtuvwx"].map((c, i) => [c, "┘┐┌└┼─├┤┴┬│"[i]]));
const wide = c => { const p = c.codePointAt(0); return p >= 0x1100 && (p <= 0x115f || (p >= 0x2e80 && p <= 0xa4cf) || (p >= 0xac00 && p <= 0xd7a3) || (p >= 0xf900 && p <= 0xfaff) || (p >= 0xfe30 && p <= 0xfe6f) || (p >= 0xff00 && p <= 0xff60) || (p >= 0x1f300 && p <= 0x1faff) || (p >= 0x20000 && p <= 0x3fffd)); };
const zero = c => /\p{Mn}|\p{Me}|[\u200b-\u200f\ufe00-\ufe0f]/u.test(c);
const cube = n => { const v = n - 16, f = x => x ? 55 + x * 40 : 0; return `rgb(${f(Math.floor(v / 36))},${f(Math.floor(v / 6) % 6)},${f(v % 6)})`; };
const color = n => n < 16 ? `var(--t${n})` : n < 232 ? cube(n) : `rgb(${Array(3).fill(8 + (n - 232) * 10)})`;

export class Terminal {
  /** opts: {onData(string), onResize(cols, rows), onTitle} */
  constructor(opts) {
    this.o = opts;
    this.cols = 80; this.rows = 24;
    this.dec = new TextDecoder();
    this.main = h("div.term-rows"); this.alt = h("div.term-rows", { hidden: true });
    this.input = h("textarea.term-input", { autocapitalize: "off", autocomplete: "off", autocorrect: "off", spellcheck: "false", "aria-label": "Terminal input", rows: 1 });
    this.probe = h("span.term-probe", { "aria-hidden": "true" }, "M".repeat(50));
    this.caret = h("div.term-caret");
    this.el = h("div.term", this.main, this.alt, this.caret, this.input, this.probe);
    this.reset();
    this.bind();
  }
  reset() {
    this.modes = { wrap: true, cursor: true, app: false, paste: false, alt: false, origin: false, insert: false };
    this.attr = { fg: null, bg: null, f: 0 }; this.x = this.y = 0; this.top = 0; this.bottom = this.rows - 1; this.pend = false;
    this.charset = [false, false]; this.shift = 0; this.saved = null; this.st = "text"; this.buf = ""; this.tabs = null; this.last = " ";
    this.main.replaceChildren(); this.alt.replaceChildren();
    this.screens = [this.blank(this.main), null]; this.s = this.screens[0];
    this.dirty = new Set(this.s); this.paint();
  }
  line() { return { ch: Array(this.cols).fill(" "), at: Array(this.cols).fill(PLAIN), el: h("div") }; }
  blank(box) { const l = Array.from({ length: this.rows }, () => this.line()); box.append(...l.map(x => x.el)); return l; }

  // ---------- output ----------
  write(bytes) { this.feed(typeof bytes === "string" ? bytes : this.dec.decode(bytes, { stream: true })); }
  feed(text) {
    for (const c of text) {
      const p = c.codePointAt(0);
      if (this.st === "text") {
        if (p >= 32 && p !== 127) { this.put(c); continue; }
        this.control(p);
      } else if (this.st === "esc") this.esc(c, p);
      else if (this.st === "csi") {
        if (p < 32 && p !== 27) this.control(p);
        else if (p >= 0x40 && p <= 0x7e) { this.st = "text"; this.csi(c, this.buf); }
        else if (p === 27) { this.st = "esc"; this.buf = ""; } else if (this.buf.length < 256) this.buf += c;
      } else if (this.st === "osc" || this.st === "dcs") {
        if (p === 7) { this.osc(); this.st = "text"; } else if (p === 27) this.st = this.st + "end"; else if (this.buf.length < 4096) this.buf += c;
      } else if (this.st === "oscend" || this.st === "dcsend") { if (this.st === "oscend") this.osc(); this.st = "text"; if (c !== "\\") { this.st = "esc"; this.buf = ""; this.esc(c, p); } }
      else if (this.st[0] === "(") { this.charset[this.st === "(0" ? 0 : 1] = c === "0"; this.st = "text"; }
      else this.st = "text";
    }
    this.soon();
  }
  control(p) {
    switch (p) {
      case 7: this.el.classList.add("bell"); setTimeout(() => this.el.classList.remove("bell"), 150); break;
      case 8: if (this.x) this.x--; this.pend = false; break;
      case 9: { this.x = Math.min(this.cols - 1, this.x + 8 - this.x % 8); break; }
      case 10: case 11: case 12: this.index(); break;
      case 13: this.x = 0; this.pend = false; break;
      case 14: this.shift = 1; break;
      case 15: this.shift = 0; break;
      case 27: this.st = "esc"; this.buf = ""; break;
    }
  }
  esc(c) {
    this.st = "text";
    switch (c) {
      case "[": this.st = "csi"; this.buf = ""; break;
      case "]": this.st = "osc"; this.buf = ""; break;
      case "P": case "X": case "^": case "_": this.st = "dcs"; this.buf = ""; break;
      case "(": this.st = "(0"; break;
      case ")": this.st = "(1"; break;
      case "*": case "+": case "#": case "%": case " ": this.st = "skip"; break;
      case "7": this.save(); break;
      case "8": this.restore(); break;
      case "D": this.index(); break;
      case "E": this.x = 0; this.index(); break;
      case "M": this.pend = false; this.y === this.top ? this.scroll(-1) : this.y && this.y--; break;
      case "c": this.reset(); break;
      case "=": case ">": break;
    }
  }
  osc() { const m = /^([012]);([^]*)$/.exec(this.buf); if (m) this.o.onTitle?.(m[2].slice(0, 120)); }
  save() { this.saved = { x: this.x, y: this.y, attr: { ...this.attr }, charset: [...this.charset], shift: this.shift }; }
  restore() { const s = this.saved; if (!s) { this.x = this.y = 0; return; } this.x = Math.min(s.x, this.cols - 1); this.y = Math.min(s.y, this.rows - 1); this.attr = { ...s.attr }; this.charset = [...s.charset]; this.shift = s.shift; this.pend = false; }

  put(c) {
    if (this.charset[this.shift] && DEC[c]) c = DEC[c];
    const l0 = this.s[this.y];
    if (c > "\u02ff" && zero(c)) { const x = this.pend ? this.x : Math.max(0, this.x - 1); l0.ch[x] += c; this.dirty.add(l0); return; }
    const w = c > "\u10ff" && wide(c) ? 2 : 1;
    if (this.pend || this.x + w > this.cols) { if (this.modes.wrap) { this.x = 0; this.index(); } else this.x = this.cols - w; this.pend = false; }
    const l = this.s[this.y], k = key(this.attr);
    if (this.modes.insert) { l.ch.splice(this.x, 0, ...Array(w).fill(" ")); l.at.splice(this.x, 0, ...Array(w).fill(k)); l.ch.length = l.at.length = this.cols; }
    l.ch[this.x] = c; l.at[this.x] = k;
    if (w === 2) { l.ch[this.x + 1] = ""; l.at[this.x + 1] = k; }
    this.dirty.add(l); this.last = c;
    if (this.x + w >= this.cols) { this.x = this.cols - 1; this.pend = true; } else this.x += w;
  }
  index() { this.pend = false; if (this.y === this.bottom) this.scroll(1); else if (this.y < this.rows - 1) this.y++; }
  /** Move the scroll region up by n lines (down when negative). */
  scroll(n, top = this.top) {
    const s = this.s, bot = this.bottom;
    for (let i = 0; i < Math.min(Math.abs(n), bot - top + 1); i++) {
      const l = this.line();
      this.fillLine(l, 0, this.cols);
      if (n > 0) {
        const [gone] = s.splice(top, 1);
        s.splice(bot, 0, l);
        (s[bot - 1] === l ? gone.el : (s[bot - 1] || gone).el).after(l.el);
        if (top === 0 && !this.modes.alt) { this.flush(gone); this.back = (this.back || 0) + 1; if (this.back > 4000) { this.main.firstChild.remove(); this.back--; } } else gone.el.remove();
      } else {
        const [gone] = s.splice(bot, 1);
        s[top] ? s[top].el.before(l.el) : gone.el.before(l.el);
        gone.el.remove();
        s.splice(top, 0, l);
      }
      this.dirty.add(l);
    }
  }
  fillLine(l, a, b) { const k = this.attr.bg == null ? PLAIN : `|${this.attr.bg}|0`; for (let i = Math.max(0, a); i < Math.min(b, this.cols); i++) { l.ch[i] = " "; l.at[i] = k; } this.dirty.add(l); }

  csi(c, buf) {
    const priv = /^[?>=!]/.test(buf) ? buf[0] : "", p = buf.replace(/^[?>=!]/, "").split(/[;:]/).map(v => v === "" ? NaN : parseInt(v, 10)), n = Math.max(1, p[0] || 1), l = this.s[this.y];
    if (/[ $"']$/.test(buf)) return;
    const X = v => Math.max(0, Math.min(this.cols - 1, v)), Y = v => Math.max(0, Math.min(this.rows - 1, v));
    if (priv === "?" && (c === "h" || c === "l")) return p.forEach(m => this.mode(m, c === "h"));
    if (priv && c !== "c") return;
    if (c !== "m" && c !== "n" && c !== "c") this.pend = false;
    switch (c) {
      case "A": this.y = Math.max(this.y >= this.top ? this.top : 0, this.y - n); break;
      case "B": case "e": this.y = Math.min(this.y <= this.bottom ? this.bottom : this.rows - 1, this.y + n); break;
      case "C": case "a": this.x = X(this.x + n); break;
      case "D": this.x = X(this.x - n); break;
      case "E": this.x = 0; this.y = Y(this.y + n); break;
      case "F": this.x = 0; this.y = Y(this.y - n); break;
      case "G": case "`": this.x = X(n - 1); break;
      case "d": this.y = Y(n - 1); break;
      case "H": case "f": this.y = Y((p[0] || 1) - 1 + (this.modes.origin ? this.top : 0)); this.x = X((p[1] || 1) - 1); break;
      case "I": for (let i = 0; i < n; i++) this.control(9); break;
      case "Z": for (let i = 0; i < n; i++) this.x = Math.max(0, Math.ceil(this.x / 8) * 8 - 8); break;
      case "J": {
        const k = p[0] || 0;
        if (k === 0) { this.fillLine(l, this.x, this.cols); for (let i = this.y + 1; i < this.rows; i++) this.fillLine(this.s[i], 0, this.cols); }
        else if (k === 1) { this.fillLine(l, 0, this.x + 1); for (let i = 0; i < this.y; i++) this.fillLine(this.s[i], 0, this.cols); }
        else if (k === 2) this.s.forEach(r => this.fillLine(r, 0, this.cols));
        else if (k === 3 && !this.modes.alt) { while (this.back > 0) { this.main.firstChild.remove(); this.back--; } }
        break;
      }
      case "K": { const k = p[0] || 0; this.fillLine(l, k === 0 ? this.x : 0, k === 1 ? this.x + 1 : this.cols); break; }
      case "L": case "M": if (this.y >= this.top && this.y <= this.bottom) { const alt = this.modes.alt; this.modes.alt = true; this.scroll(c === "L" ? -n : n, this.y); this.modes.alt = alt; } break;
      case "S": this.scroll(n); break;
      case "T": this.scroll(-n); break;
      case "P": { const k = Math.min(n, this.cols - this.x); l.ch.splice(this.x, k); l.at.splice(this.x, k); while (l.ch.length < this.cols) { l.ch.push(" "); l.at.push(PLAIN); } this.dirty.add(l); break; }
      case "@": { const k = Math.min(n, this.cols - this.x); l.ch.splice(this.x, 0, ...Array(k).fill(" ")); l.at.splice(this.x, 0, ...Array(k).fill(PLAIN)); l.ch.length = l.at.length = this.cols; this.dirty.add(l); break; }
      case "X": this.fillLine(l, this.x, this.x + n); break;
      case "b": for (let i = 0; i < Math.min(n, 4096); i++) this.put(this.last); break;
      case "r": { const a = (p[0] || 1) - 1, b = Math.min(this.rows, p[1] || this.rows) - 1; if (a < b) { this.top = a; this.bottom = b; this.x = 0; this.y = this.modes.origin ? a : 0; } break; }
      case "s": this.save(); break;
      case "u": this.restore(); break;
      case "h": case "l": if (p[0] === 4) this.modes.insert = c === "h"; break;
      case "n": if (p[0] === 6) this.o.onData(`\x1b[${this.y + 1};${this.x + 1}R`); else if (p[0] === 5) this.o.onData("\x1b[0n"); break;
      case "c": if (!priv) this.o.onData("\x1b[?1;2c"); else if (priv === ">") this.o.onData("\x1b[>0;1;0c"); break;
      case "m": this.sgr(p); break;
    }
  }
  sgr(p) {
    const a = this.attr;
    for (let i = 0; i < p.length; i++) {
      const v = p[i] || 0;
      if (v === 0) { a.fg = a.bg = null; a.f = 0; }
      else if (v === 1) a.f |= BOLD; else if (v === 2) a.f |= DIM; else if (v === 3) a.f |= ITALIC; else if (v === 4) a.f |= UNDER; else if (v === 7) a.f |= INVERSE; else if (v === 8) a.f |= HIDDEN; else if (v === 9) a.f |= STRIKE;
      else if (v === 22) a.f &= ~(BOLD | DIM); else if (v === 23) a.f &= ~ITALIC; else if (v === 24) a.f &= ~UNDER; else if (v === 27) a.f &= ~INVERSE; else if (v === 28) a.f &= ~HIDDEN; else if (v === 29) a.f &= ~STRIKE;
      else if (v >= 30 && v <= 37) a.fg = v - 30; else if (v === 39) a.fg = null; else if (v >= 40 && v <= 47) a.bg = v - 40; else if (v === 49) a.bg = null;
      else if (v >= 90 && v <= 97) a.fg = v - 82; else if (v >= 100 && v <= 107) a.bg = v - 92;
      else if (v === 38 || v === 48) {
        let c = null;
        if (p[i + 1] === 5) { c = Math.min(255, p[i + 2] || 0); i += 2; } else if (p[i + 1] === 2) { c = "#" + [2, 3, 4].map(k => Math.min(255, p[i + k] || 0).toString(16).padStart(2, "0")).join(""); i += 4; }
        if (v === 38) a.fg = c; else a.bg = c;
      }
    }
  }
  mode(m, on) {
    const M = this.modes;
    if (m === 1) M.app = on; else if (m === 6) { M.origin = on; this.x = 0; this.y = on ? this.top : 0; } else if (m === 7) M.wrap = on; else if (m === 25) M.cursor = on; else if (m === 2004) M.paste = on;
    else if (m === 47 || m === 1047 || m === 1049) {
      if (on === M.alt) return;
      if (on && m === 1049) this.save();
      M.alt = on;
      if (on) { this.alt.replaceChildren(); this.screens[1] = this.blank(this.alt); this.s = this.screens[1]; this.s.forEach(l => this.dirty.add(l)); } else this.s = this.screens[0];
      this.main.hidden = on; this.alt.hidden = !on; this.top = 0; this.bottom = this.rows - 1;
      if (!on && m === 1049) this.restore();
      this.stick = true;
    }
  }

  // ---------- drawing ----------
  soon() { this.raf ||= requestAnimationFrame(() => this.paint()); }
  flush(l) {
    this.dirty.delete(l);
    let end = this.cols;
    while (end > 0 && l.ch[end - 1] === " " && l.at[end - 1] === PLAIN) end--;
    const out = [];
    for (let i = 0; i < end;) { let j = i, t = ""; while (j < end && l.at[j] === l.at[i]) t += l.ch[j++]; out.push(this.span(l.at[i], t)); i = j; }
    l.el.replaceChildren(...(out.length ? out : ["\u200b"]));
  }
  span(k, t) {
    if (!k) return document.createTextNode(t);
    const [f, b, flags] = k.split("|"), n = +flags, val = v => v === "" ? null : v[0] === "#" ? v : color(+v);
    let fg = val(f), bg = val(b);
    if (n & BOLD && f !== "" && +f < 8) fg = color(+f + 8);
    if (n & INVERSE) [fg, bg] = [bg || "var(--term-bg)", fg || "var(--term-fg)"];
    const e = h("span", { style: { color: n & HIDDEN ? "transparent" : fg || "", backgroundColor: bg || "" }, class: [n & BOLD && "b", n & DIM && "d", n & ITALIC && "i", n & UNDER && "u", n & STRIKE && "s"].filter(Boolean).join(" ") });
    e.textContent = t;
    return e;
  }
  paint() {
    this.raf = 0;
    const stick = this.stick !== false && (this.stick || this.el.scrollHeight - this.el.scrollTop - this.el.clientHeight < 40);
    for (const l of this.dirty) this.flush(l);
    this.dirty.clear();
    const row = this.s[this.y]?.el;
    this.caret.hidden = !this.modes.cursor || !this.cw;
    if (row && this.cw) {
      const at = `translate(${this.x * this.cw + this.pad}px, ${row.offsetTop}px)`;
      this.caret.style.transform = at; this.input.style.transform = at;
    }
    if (stick) this.el.scrollTop = this.el.scrollHeight;
    this.stick = null;
  }
  fit() {
    const b = this.probe.getBoundingClientRect();
    if (!b.width || !this.el.clientWidth) return;
    this.cw = b.width / 50; this.ch = this.s[0].el.getBoundingClientRect().height || b.height; this.pad = 8;
    const cols = Math.max(20, Math.min(400, Math.floor((this.el.clientWidth - 2 * this.pad - 2) / this.cw))), rows = Math.max(5, Math.min(200, Math.floor((this.el.clientHeight - 8) / this.ch)));
    this.caret.style.width = `${this.cw}px`; this.caret.style.height = `${this.ch}px`;
    if (cols !== this.cols || rows !== this.rows) { this.resize(cols, rows); this.o.onResize?.(cols, rows); }
    this.stick = true; this.soon();
  }
  resize(cols, rows) {
    for (const [i, s] of this.screens.entries()) {
      if (!s) continue;
      for (const l of s) { while (l.ch.length < cols) { l.ch.push(" "); l.at.push(PLAIN); } l.ch.length = l.at.length = cols; this.dirty.add(l); }
      const active = s === this.s;
      this.cols = cols;
      while (s.length < rows) { const l = this.line(); (s.at(-1)?.el ? s.at(-1).el.after(l.el) : null); s.push(l); }
      while (s.length > rows) {
        // Drop empty rows below the cursor first, then push the top into history.
        const below = active ? s.length - 1 > this.y : s.at(-1).ch.every(c => c === " ");
        if (below) s.pop().el.remove(); else { const g = s.shift(); this.flush(g); if (i === 0) this.back = (this.back || 0) + 1; else g.el.remove(); if (active) this.y--; }
      }
    }
    this.cols = cols; this.rows = rows; this.top = 0; this.bottom = rows - 1; this.x = Math.min(this.x, cols - 1); this.y = Math.max(0, Math.min(this.y, rows - 1)); this.pend = false;
  }

  // ---------- input ----------
  send(s) { this.stick = true; this.o.onData(s); }
  paste(t) { t = t.replace(/\r?\n/g, "\r"); this.send(this.modes.paste ? `\x1b[200~${t.replaceAll("\x1b", "")}\x1b[201~` : t); }
  press(name, mod = 0) {
    const arrows = { ArrowUp: "A", ArrowDown: "B", ArrowRight: "C", ArrowLeft: "D", Home: "H", End: "F" }, tilde = { Insert: 2, Delete: 3, PageUp: 5, PageDown: 6, F5: 15, F6: 17, F7: 18, F8: 19, F9: 20, F10: 21, F11: 23, F12: 24 }, m = mod ? `;${mod + 1}` : "";
    if (arrows[name]) return mod ? `\x1b[1${m}${arrows[name]}` : (this.modes.app ? "\x1bO" : "\x1b[") + arrows[name];
    if (tilde[name]) return `\x1b[${tilde[name]}${m}~`;
    if (/^F[1-4]$/.test(name)) return "\x1bO" + "PQRS"[name[1] - 1];
    return { Enter: "\r", Backspace: "\x7f", Tab: mod & 1 ? "\x1b[Z" : "\t", Escape: "\x1b" }[name];
  }
  ctrl(c) { const p = c.toUpperCase().charCodeAt(0); return p >= 64 && p < 96 ? String.fromCharCode(p - 64) : c === " " ? "\0" : c === "?" ? "\x7f" : c === "/" ? "\x1f" : null; }
  bind() {
    const i = this.input;
    this.el.addEventListener("click", () => { if (getSelection().isCollapsed) i.focus({ preventScroll: true }); });
    i.addEventListener("focus", () => this.el.classList.add("focus"));
    i.addEventListener("blur", () => this.el.classList.remove("focus"));
    i.addEventListener("keydown", e => {
      if (e.isComposing) return;
      const c = e.key, mod = (e.shiftKey ? 1 : 0) | (e.altKey ? 2 : 0) | (e.ctrlKey ? 4 : 0);
      if (e.metaKey || (e.ctrlKey && e.shiftKey && /^[cvk]$/i.test(c)) || (e.ctrlKey && c === "`")) { if (e.ctrlKey && /^c$/i.test(c)) { e.preventDefault(); document.execCommand("copy"); } return; }
      if (e.ctrlKey && c.toLowerCase() === "c" && !getSelection().isCollapsed && this.el.contains(getSelection().anchorNode)) { document.execCommand("copy"); getSelection().removeAllRanges(); return e.preventDefault(); }
      if (e.shiftKey && (c === "PageUp" || c === "PageDown")) { this.el.scrollTop += (c === "PageUp" ? -0.9 : 0.9) * this.el.clientHeight; return e.preventDefault(); }
      let out = this.press(c, mod);
      if (out == null && c.length === 1) { if (e.ctrlKey && !e.altKey) out = this.ctrl(c); else if (e.altKey && !e.ctrlKey) out = "\x1b" + c; }
      else if (out && c === "Backspace" && e.altKey) out = "\x1b\x7f";
      if (out == null) return;
      e.preventDefault(); e.stopPropagation();
      this.send(out);
    });
    i.addEventListener("input", e => { if (e.isComposing) return; const v = i.value; i.value = ""; if (v) this.send(this.sticky ? this.ctrl(v[0]) ?? v : v.replace(/\n/g, "\r")); if (this.sticky) this.onSticky?.(); });
    i.addEventListener("compositionend", () => { const v = i.value; i.value = ""; if (v) this.send(v); });
    i.addEventListener("paste", e => { e.preventDefault(); this.paste(e.clipboardData.getData("text")); });
    this.ro = new ResizeObserver(() => { clearTimeout(this.rt); this.rt = setTimeout(() => this.fit(), 60); });
    this.ro.observe(this.el);
  }
  focus() { this.input.focus({ preventScroll: true }); }
  dispose() { this.ro.disconnect(); cancelAnimationFrame(this.raf); }
}
