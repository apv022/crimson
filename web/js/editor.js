// A focused code editor: a textarea over a highlighted <pre>, with line
// numbers, auto-indent, tab handling and comment toggling. No dependencies.

import { h } from "./util.js";

const PY_KW = new Set("False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield match case".split(" "));
const PY_BI = new Set("print len range abs min max sum zip map filter enumerate sorted list dict set tuple int float str bool round open isinstance type super object Exception ValueError".split(" "));

function esc(s) { return s.replace(/[&<>]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;" }[c])); }
const span = (cls, text) => `<span class="${cls}">${esc(text)}</span>`;

function highlightPython(src) {
  const re = /(#[^\n]*)|("""[\s\S]*?(?:"""|$)|'''[\s\S]*?(?:'''|$)|[rbfuRBFU]{0,2}"(?:\\.|[^"\\\n])*"?|[rbfuRBFU]{0,2}'(?:\\.|[^'\\\n])*'?)|(@[A-Za-z_][\w.]*)|(\b\d[\d_]*(?:\.\d*)?(?:[eE][+-]?\d+)?j?\b|\.\d+(?:[eE][+-]?\d+)?)|([A-Za-z_]\w*)/g;
  let out = "", last = 0, m, prev = "";
  while ((m = re.exec(src))) {
    out += esc(src.slice(last, m.index));
    if (m[1]) out += span("tok-com", m[1]);
    else if (m[2]) out += span("tok-str", m[2]);
    else if (m[3]) out += span("tok-deco", m[3]);
    else if (m[4]) out += span("tok-num", m[4]);
    else if (m[5]) {
      const w = m[5];
      if (PY_KW.has(w)) out += span("tok-kw", w);
      else if (prev === "def" || prev === "class") out += span("tok-fn", w);
      else if (PY_BI.has(w) && src[re.lastIndex] === "(") out += span("tok-bi", w);
      else out += esc(w);
      prev = w;
    }
    last = re.lastIndex;
  }
  return out + esc(src.slice(last));
}

function highlightJSON(src) {
  const re = /("(?:\\.|[^"\\\n])*")(\s*:)?|(-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b)|\b(true|false|null)\b/g;
  let out = "", last = 0, m;
  while ((m = re.exec(src))) {
    out += esc(src.slice(last, m.index));
    if (m[1]) out += m[2] ? span("tok-key", m[1]) + esc(m[2]) : span("tok-str", m[1]);
    else if (m[3]) out += span("tok-num", m[3]);
    else out += span("tok-kw", m[4]);
    last = re.lastIndex;
  }
  return out + esc(src.slice(last));
}

function highlightSpice(src) {
  return src.split("\n").map(line => {
    const t = line.trimStart();
    if (t.startsWith("*") || t.startsWith(";")) return span("tok-com", line);
    if (t.startsWith(".")) return line.replace(/^(\s*)(\.\w+)(.*)$/, (_, a, b, c) => esc(a) + span("tok-dot", b) + esc(c));
    const m = /^(\s*)([A-Za-z]\w*)(.*)$/.exec(line);
    if (!m) return esc(line);
    const rest = m[3].replace(/(\b\d+(?:\.\d*)?(?:e[+-]?\d+)?(?:meg|[tgkmunpf])?\b)|([^\d]+)/gi, (all, n, o) => n ? span("tok-num", n) : esc(o));
    return esc(m[1]) + span("tok-ref", m[2]) + rest;
  }).join("\n");
}

const HIGHLIGHT = { python: highlightPython, json: highlightJSON, scene: highlightJSON, circuit: highlightJSON, netlist: highlightSpice };

export class CodeEditor {
  constructor({ text = "", kind = "text", onChange, onSave, onRun }) {
    this.kind = kind;
    this.onChange = onChange;
    this.highlight = HIGHLIGHT[kind];
    this.el = h("div", { class: "code" + (this.highlight ? "" : " plain") });
    this.gutter = h("div", { class: "gutter" });
    this.pre = h("pre", { "aria-hidden": "true" });
    this.ta = h("textarea", { spellcheck: false, autocapitalize: "off", autocomplete: "off", wrap: "off", "aria-label": "Editor" });
    this.el.append(this.gutter, h("div", { class: "area" }, this.pre, this.ta));
    this.ta.value = text;
    this.lines = 0;
    this.ta.addEventListener("input", () => { this.render(); this.onChange?.(this.ta.value); });
    this.ta.addEventListener("scroll", () => this.sync());
    this.ta.addEventListener("keydown", e => this.key(e, onSave, onRun));
    this.ta.addEventListener("keyup", () => this.markLine());
    this.ta.addEventListener("click", () => this.markLine());
    this.render();
  }

  get value() { return this.ta.value; }
  set value(v) { if (v !== this.ta.value) { this.ta.value = v; this.render(); } }
  focus() { this.ta.focus({ preventScroll: true }); }

  render() {
    const v = this.ta.value;
    if (this.highlight && v.length < 300000) this.pre.innerHTML = this.highlight(v) + "\n";
    else this.pre.textContent = this.highlight ? v + "\n" : "";
    const n = v.split("\n").length;
    if (n !== this.lines) {
      this.lines = n;
      const frag = document.createDocumentFragment();
      for (let i = 1; i <= n; i++) frag.append(h("div", {}, i));
      this.gutter.replaceChildren(frag);
    }
    this.sync();
    this.markLine();
  }

  sync() {
    this.pre.scrollTop = this.ta.scrollTop;
    this.pre.scrollLeft = this.ta.scrollLeft;
    this.gutter.scrollTop = this.ta.scrollTop;
  }

  markLine() {
    const line = this.ta.value.slice(0, this.ta.selectionStart).split("\n").length;
    if (line === this.curLine) return;
    this.gutter.children[this.curLine - 1]?.classList.remove("cur");
    this.gutter.children[line - 1]?.classList.add("cur");
    this.curLine = line;
  }

  replace(start, end, text, selStart, selEnd) {
    this.ta.setSelectionRange(start, end);
    // execCommand keeps the browser's undo stack; fall back to setRangeText.
    if (!document.execCommand("insertText", false, text)) {
      this.ta.setRangeText(text, start, end, "end");
      this.ta.dispatchEvent(new Event("input"));
    }
    if (selStart != null) this.ta.setSelectionRange(selStart, selEnd ?? selStart);
  }

  key(e, onSave, onRun) {
    const ta = this.ta, v = ta.value, s = ta.selectionStart, en = ta.selectionEnd;
    const mod = e.ctrlKey || e.metaKey;
    if (mod && e.key === "s") { e.preventDefault(); onSave?.(); return; }
    if (mod && e.key === "Enter") { e.preventDefault(); onRun?.(); return; }
    const indent = this.kind === "python" ? "    " : "  ";
    if (e.key === "Tab") {
      e.preventDefault();
      const ls = v.lastIndexOf("\n", s - 1) + 1;
      if (s === en && !e.shiftKey) { this.replace(s, en, indent); return; }
      const le = v.indexOf("\n", en - (en > s && v[en - 1] === "\n" ? 1 : 0));
      const blockEnd = le === -1 ? v.length : le;
      const block = v.slice(ls, blockEnd);
      const lines = block.split("\n");
      const changed = e.shiftKey
        ? lines.map(l => l.replace(new RegExp(`^ {1,${indent.length}}`), ""))
        : lines.map(l => indent + l);
      const text = changed.join("\n");
      this.replace(ls, blockEnd, text, ls, ls + text.length);
      return;
    }
    if (e.key === "Enter" && !mod && !e.shiftKey && !e.altKey) {
      const ls = v.lastIndexOf("\n", s - 1) + 1;
      const line = v.slice(ls, s);
      let pad = /^\s*/.exec(line)[0];
      if (this.kind === "python" && /:\s*(#.*)?$/.test(line)) pad += indent;
      if (/[[{(]\s*$/.test(line) && this.kind !== "python") pad += indent;
      e.preventDefault();
      this.replace(s, en, "\n" + pad);
      return;
    }
    if (mod && e.key === "/") {
      e.preventDefault();
      const mark = this.kind === "python" ? "# " : this.kind === "netlist" ? "* " : null;
      if (!mark) return;
      const ls = v.lastIndexOf("\n", s - 1) + 1;
      let le = v.indexOf("\n", en);
      if (le === -1) le = v.length;
      const lines = v.slice(ls, le).split("\n");
      const allCommented = lines.every(l => !l.trim() || l.trimStart().startsWith(mark.trim()));
      const text = lines.map(l => {
        if (!l.trim()) return l;
        if (allCommented) return l.replace(new RegExp(`^(\\s*)${mark.trim().replace(/[*]/g, "\\*")} ?`), "$1");
        const p = /^\s*/.exec(l)[0];
        return p + mark + l.slice(p.length);
      }).join("\n");
      this.replace(ls, le, text, ls, ls + text.length);
    }
  }
}
