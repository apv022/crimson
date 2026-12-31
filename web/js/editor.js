// A small code editor: a textarea over coloured lines, with line numbers,
// problem marks, indenting, comment toggle, find and go to line.

import { h, iconButton } from "./dom.js";

const C = "auto break case char class const continue default do double else enum extern float for goto if int long namespace new private public return short signed sizeof static struct switch template this typedef union unsigned using virtual void volatile while bool true false nullptr override";
const LANGS = {
  python: { line: ["#"], str: ['"""', "'''", '"', "'"], kw: "and as assert async await break class continue def del elif else except False finally for from global if import in is lambda None nonlocal not or pass raise return True try while with yield match case" },
  octave: { line: ["%", "#"], block: [["%{", "%}"]], str: ['"', "'"], tick: true, kw: "break case catch continue do else elseif end end_try_catch endfor endfunction endif endswitch endwhile for function global if otherwise persistent return switch try until while" },
  julia: { line: ["#"], block: [["#=", "=#"]], str: ['"""', '"'], kw: "abstract baremodule begin break catch const continue do else elseif end export false finally for function global if import let local macro module mutable nothing quote return struct true try using while in where" },
  maxima: { block: [["/*", "*/"]], str: ['"'], kw: "block do else elseif false for from if in lambda local return step then thru true unless while" },
  c: { line: ["//"], block: [["/*", "*/"]], str: ['"', "'"], pre: true, kw: C },
  go: { line: ["//"], block: [["/*", "*/"]], str: ['"', "`", "'"], kw: "break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false error string int float64 bool byte" },
  rust: { line: ["//"], block: [["/*", "*/"]], str: ['"'], kw: "as async await break const continue crate else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while" },
  openscad: { line: ["//"], block: [["/*", "*/"]], str: ['"'], kw: "module function if else for let each true false undef include use cube sphere cylinder polyhedron square circle polygon union difference intersection translate rotate scale mirror linear_extrude rotate_extrude hull minkowski color" },
  modelica: { line: ["//"], block: [["/*", "*/"]], str: ['"'], kw: "algorithm and annotation block class connect connector constant discrete else elseif elsewhen encapsulated end equation expandable extends external false final flow for function if import in initial inner input loop model not operator or outer output package parameter partial protected public record redeclare replaceable return stream then true type when while within Real Integer Boolean String" },
  shell: { line: ["#"], str: ['"', "'"], kw: "case do done elif else esac exit export fi for function if in local return set shift then unset until while" },
  json: { str: ['"'], kw: "true false null" },
  netlist: { start: ["*"], line: [";", "$ "], nocase: true, word: /^\.[a-z]+/i, kw: "" },
  calculix: { start: ["**"], nocase: true, word: /^\*[A-Z][A-Z ]*/i, kw: "" },
  markdown: { start: ["#"], str: ["`"], kw: "" },
};
const KIND = { cpp: "c", arduino: "c", gmsh: "openscad", study: "json", requirements: "json", scene: "json", circuit: "json", kicad: "json" };
const COMMENT = { python: "# ", octave: "% ", julia: "# ", shell: "# ", c: "// ", go: "// ", rust: "// ", openscad: "// ", modelica: "// ", netlist: "* ", calculix: "** " };
export const language = kind => KIND[kind] || kind;

function lang(kind) {
  const L = LANGS[language(kind)];
  if (L && !L.words) L.words = new Set(L.kw.split(" "));
  return L;
}

/** Split one line into [class, text] parts; state is the open block's end. */
function tokens(L, line, state) {
  const out = [];
  let i = 0, plain = 0;
  const put = (cls, a, b) => { if (plain < a) out.push(["", line.slice(plain, a)]); if (b > a) out.push([cls, line.slice(a, b)]); plain = i = b; };
  const until = (end, from) => { let k = from; while (k < line.length) { if (line[k] === "\\" && end.length === 1) { k += 2; continue; } if (line.startsWith(end, k)) return k + end.length; k++; } return -1; };
  if (state) { const e = until(state.end, 0); if (e < 0) return [[[state.cls, line]], state]; put(state.cls, 0, e); state = null; }
  else {
    if (L.start?.some(s => line.startsWith(s))) return [[["com", line]], null];
    const w = L.word?.exec(line); if (w) put("kw", 0, w[0].length);
    if (L.pre && /^\s*#/.test(line)) return [[["pre", line]], null];
  }
  while (i < line.length) {
    const c = line[i];
    const b = L.block?.find(x => line.startsWith(x[0], i));
    if (b) { const e = until(b[1], i + b[0].length); if (e < 0) { put("com", i, line.length); return [out, { end: b[1], cls: "com" }]; } put("com", i, e); continue; }
    if (L.line?.some(s => line.startsWith(s, i))) { put("com", i, line.length); break; }
    const s = L.str?.find(x => line.startsWith(x, i));
    if (s && !(L.tick && c === "'" && i && /[\w)\]}'.]/.test(line[i - 1]))) {
      const e = until(s, i + s.length);
      if (e < 0) { put("str", i, line.length); if (s.length === 3 || s === "`") return [out, { end: s, cls: "str" }]; break; }
      const key = language("json") && L === LANGS.json && /^\s*:/.test(line.slice(e));
      put(key ? "key" : "str", i, e); continue;
    }
    if (/[0-9]/.test(c) && !(i && /[\w]/.test(line[i - 1]))) { const m = /^0x[\da-f]+|^\d*\.?\d+(e[+-]?\d+)?/i.exec(line.slice(i)); put("num", i, i + (m ? m[0].length : 1)); continue; }
    if (/[A-Za-z_]/.test(c)) {
      const m = /^\w+/.exec(line.slice(i))[0];
      if (L.words.has(m)) put("kw", i, i + m.length);
      else if (line[i + m.length] === "(") put("fn", i, i + m.length);
      else i += m.length;
      continue;
    }
    i++;
  }
  if (plain < line.length) out.push(["", line.slice(plain)]);
  return [out, null];
}

/** opts: text, kind, readonly, minLines, maxLines, label, onchange, onrun. */
export function editor(opts = {}) {
  const L = lang(opts.kind), kind = language(opts.kind);
  const code = h("pre.ed-code", { "aria-hidden": "true" }), gutter = h("pre.ed-gutter", { "aria-hidden": "true" });
  const ta = h("textarea.ed-input", { spellcheck: "false", autocapitalize: "off", autocomplete: "off", autocorrect: "off", wrap: "off", "aria-label": opts.label || "Code", readonly: opts.readonly || null, value: opts.text || "" });
  const body = h("div.ed-body", code, ta), scroll = h("div.ed-scroll", gutter, body);
  const el = h("div.editor", { data: { fixed: opts.maxLines ? null : "fill" } }, scroll);
  if (opts.minLines) scroll.style.minHeight = `${opts.minLines * 1.55 + 1}em`;
  if (opts.maxLines) scroll.style.maxHeight = `${opts.maxLines * 1.55 + 1}em`;
  let lines = [], marks = new Map(), current = -1;

  const sync = () => {
    const next = ta.value.split("\n");
    let a = 0;
    while (a < lines.length && a < next.length && lines[a].text === next[a]) a++;
    let b = 0;
    while (b < lines.length - a && b < next.length - a && lines[lines.length - 1 - b].text === next[next.length - 1 - b]) b++;
    const gone = lines.splice(a, lines.length - a - b), added = next.slice(a, next.length - b).map(text => ({ text, el: h("div") }));
    gone.forEach(l => l.el.remove());
    const before = lines[a]?.el || null;
    const frag = document.createDocumentFragment();
    added.forEach(l => frag.append(l.el));
    code.insertBefore(frag, before);
    lines.splice(a, 0, ...added);
    const big = next.length > 8000;
    let state = a ? lines[a - 1].out : null;
    for (let i = a; i < lines.length; i++) {
      const l = lines[i], fresh = i < a + added.length;
      if (!fresh && l.in?.end === state?.end) break;
      l.in = state;
      if (!L || big || l.text.length > 2000) { l.el.textContent = l.text || "\u200b"; l.out = null; }
      else { const [parts, out] = tokens(L, l.text, state); l.el.replaceChildren(...parts.map(([c, t]) => c ? h("span." + c, t) : t)); if (!parts.length) l.el.textContent = "\u200b"; l.out = out; }
      state = l.out;
    }
    if (gutter.childElementCount !== lines.length) {
      while (gutter.childElementCount > lines.length) gutter.lastChild.remove();
      const f = document.createDocumentFragment();
      for (let i = gutter.childElementCount; i < lines.length; i++) f.append(h("div", String(i + 1)));
      gutter.append(f);
    }
    mark();
  };
  let marked = false;
  const mark = () => {
    if (!marks.size && !marked) return;
    marked = marks.size > 0;
    for (const [i, g] of [...gutter.children].entries()) {
      const m = marks.get(i + 1);
      if (!m && !g.dataset.mark) continue;
      if (m) { g.dataset.mark = m.severity; g.title = m.message; lines[i].el.dataset.mark = m.severity; }
      else { delete g.dataset.mark; g.title = ""; delete lines[i].el.dataset.mark; }
    }
  };
  const caret = () => {
    const n = ta.value.slice(0, ta.selectionStart).split("\n").length - 1;
    if (n === current) return;
    lines[current]?.el.classList.remove("here"); lines[n]?.el.classList.add("here"); current = n;
    opts.oncaret?.(n + 1);
  };
  const insert = text => { if (!document.execCommand("insertText", false, text)) { ta.setRangeText(text, ta.selectionStart, ta.selectionEnd, "end"); ta.dispatchEvent(new Event("input")); } };
  const block = () => { const v = ta.value, a = v.lastIndexOf("\n", ta.selectionStart - 1) + 1; let b = v.indexOf("\n", Math.max(a, ta.selectionEnd - (ta.selectionEnd > ta.selectionStart ? 1 : 0))); if (b < 0) b = v.length; return [a, b]; };
  const rewrite = fn => { const [a, b] = block(), text = ta.value.slice(a, b), out = fn(text.split("\n")).join("\n"); if (out === text) return; ta.setSelectionRange(a, b); insert(out); ta.setSelectionRange(a, a + out.length); };

  ta.addEventListener("input", () => { sync(); caret(); opts.onchange?.(ta.value); });
  for (const t of ["keyup", "pointerup", "focus"]) ta.addEventListener(t, caret);
  ta.addEventListener("keydown", e => {
    const mod = e.ctrlKey || e.metaKey;
    if (e.key === "Escape") { tabOut = true; return; }
    if (e.key === "Tab" && !mod && !opts.readonly && !tabOut) {
      e.preventDefault();
      if (e.shiftKey) rewrite(ls => ls.map(l => l.replace(/^( {1,4}|\t)/, "")));
      else if (ta.selectionStart !== ta.selectionEnd) rewrite(ls => ls.map(l => l && "    " + l));
      else insert(kind === "json" ? "  " : "    ");
    } else if (e.key === "Enter" && !mod && !e.shiftKey && !e.isComposing) {
      const v = ta.value, a = v.lastIndexOf("\n", ta.selectionStart - 1) + 1, line = v.slice(a, ta.selectionStart), pad = /^\s*/.exec(line)[0];
      if (pad || /[:{[(]\s*$/.test(line)) { e.preventDefault(); insert("\n" + pad + (/[:{[(]\s*$/.test(line) ? (kind === "json" ? "  " : "    ") : "")); }
    } else if (mod && e.key === "/" && COMMENT[kind]) {
      e.preventDefault();
      const c = COMMENT[kind], bare = c.trimEnd();
      rewrite(ls => ls.every(l => !l.trim() || l.trimStart().startsWith(bare)) ? ls.map(l => l.replace(bare, "\0").replace(/\0 ?/, "")) : ls.map(l => l.trim() ? c + l : l));
    } else if (mod && e.key.toLowerCase() === "f") { e.preventDefault(); e.stopPropagation(); openFind(); }
    if (e.key !== "Shift") tabOut = false;
  });
  let tabOut = false; // Escape, then Tab leaves the editor

  // ---------- find ----------
  const q = h("input.ui-input", { type: "search", placeholder: "Find", "aria-label": "Find in this file" }), count = h("span.muted");
  const find = h("div.ed-find", { hidden: true, role: "search" }, q, count, iconButton("chevron-up", "Previous match", () => step(-1)), iconButton("chevron-down", "Next match", () => step(1)), iconButton("close", "Close", () => { find.hidden = true; ta.focus(); }));
  el.prepend(find);
  const hits = () => { const s = q.value.toLowerCase(), v = ta.value.toLowerCase(), out = []; if (s) for (let i = v.indexOf(s); i >= 0 && out.length < 5000; i = v.indexOf(s, i + s.length)) out.push(i); return out; };
  const step = d => {
    const list = hits();
    if (!list.length) { count.textContent = q.value ? "none" : ""; return; }
    const at = ta.selectionStart;
    let k = d > 0 ? list.findIndex(i => i > at) : list.findLastIndex(i => i < at);
    if (k < 0) k = d > 0 ? 0 : list.length - 1;
    count.textContent = `${k + 1} of ${list.length}`;
    ta.setSelectionRange(list[k], list[k] + q.value.length);
    reveal(ta.value.slice(0, list[k]).split("\n").length);
    lines.forEach(l => l.el.classList.remove("found"));
    lines[ta.value.slice(0, list[k]).split("\n").length - 1]?.el.classList.add("found");
  };
  q.addEventListener("input", () => { ta.setSelectionRange(0, 0); step(1); });
  q.addEventListener("keydown", e => { if (e.key === "Enter") { e.preventDefault(); step(e.shiftKey ? -1 : 1); } else if (e.key === "Escape") { e.stopPropagation(); find.hidden = true; ta.focus(); } });
  const openFind = () => { find.hidden = false; const s = ta.value.slice(ta.selectionStart, ta.selectionEnd); if (s && !s.includes("\n")) q.value = s; q.focus(); q.select(); };
  const reveal = n => { const l = lines[n - 1]?.el; if (l) scroll.scrollTop = Math.max(0, l.offsetTop - scroll.clientHeight / 2); };

  sync();
  return {
    el, input: ta,
    get value() { return ta.value; },
    set(text) { const p = ta.selectionStart; ta.value = text; ta.setSelectionRange(p, p); sync(); },
    focus: () => ta.focus(),
    find: openFind,
    /** list of {line, severity, message} */
    problems(list) { marks = new Map(); for (const d of list) if (d.line && (!marks.has(d.line) || d.severity === "error")) marks.set(d.line, d); mark(); },
    goto(n, focus = true) { const v = ta.value.split("\n"), a = v.slice(0, n - 1).join("\n").length + (n > 1 ? 1 : 0); ta.setSelectionRange(a, a + (v[n - 1] || "").length); if (focus) ta.focus({ preventScroll: true }); requestAnimationFrame(() => { reveal(n); caret(); }); },
  };
}
