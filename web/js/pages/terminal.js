// Shells in the project folder. They stay open while you move around the
// page and end when closed here or with the page.

import { json, streamURL } from "../api.js";
import { button, empty, fill, h, icon, iconButton } from "../dom.js";
import { state } from "../store.js";
import { Terminal } from "../term.js";

const open = new Map(); // project -> [{id, term, title, ended}]
const b64 = s => { const b = new TextEncoder().encode(s); let t = ""; for (let i = 0; i < b.length; i += 8192) t += String.fromCharCode(...b.subarray(i, i + 8192)); return btoa(t); };

async function start(project, changed) {
  const s = { term: null, id: "", title: "Shell", ended: null, chain: Promise.resolve(), queue: "" };
  const pump = () => { const q = s.queue; s.queue = ""; return q && json(`terminal/${s.id}/input`, { data: b64(q) }).catch(e => { if (!s.ended) end(e.message); }); };
  // Typed keys go in order, several at once when the line is slow.
  const send = d => { if (s.ended) return; const idle = !s.queue; s.queue += d; if (idle) s.chain = s.chain.then(pump); };
  const end = why => { if (s.ended) return; s.ended = why; s.es?.close(); s.term.write(`\r\n\x1b[2m[${why}]\x1b[0m\r\n`); changed(); };
  s.term = new Terminal({ onData: send, onResize: (cols, rows) => s.id && !s.ended && json(`terminal/${s.id}/resize`, { cols, rows }).catch(() => {}), onTitle: t => { s.title = t.split(/[\\/]/).pop() || t; changed(); } });
  s.open = async () => {
    s.term.fit();
    const r = await json("terminal/open", { project, cols: s.term.cols, rows: s.term.rows });
    s.id = r.id;
    s.es = new EventSource(streamURL(`terminal/${s.id}/stream`));
    s.es.addEventListener("data", e => { let d = e.data; try { const j = JSON.parse(d); if (typeof j === "string") d = j; else if (j?.data) d = j.data; } catch { /* plain base64 */ } s.term.write(Uint8Array.from(atob(d), c => c.charCodeAt(0))); });
    s.es.addEventListener("exit", e => { let c; try { c = JSON.parse(e.data).code; } catch { /* unknown */ } end(`the shell ended${c ? ` with code ${c}` : ""}`); });
    s.es.onerror = () => { if (s.es.readyState === EventSource.CLOSED) end("connection lost"); };
  };
  s.close = () => { if (s.id && !s.ended) { s.ended = "closed"; s.es?.close(); json(`terminal/${s.id}/close`).catch(() => {}); } s.term.dispose(); };
  return s;
}
addEventListener("pagehide", () => { for (const l of open.values()) for (const s of l) if (s.id && !s.ended) navigator.sendBeacon?.(streamURL(`terminal/${s.id}/close`), new Blob(["{}"], { type: "application/json" })); });

export default async function terminal(ctx) {
  const { project } = ctx.route;
  ctx.title("Terminal");
  if (!state.session?.terminal) return ctx.el.append(empty("terminal", "The terminal is not available here", state.session?.mode === "sol" ? "It is switched off when Crimson is reached through Sol. It works on the computer that runs Crimson." : "This server does not offer a terminal."));
  const list = open.get(project) || open.set(project, []).get(project);
  let current = list.at(-1);
  const tabs = h("div.tabs", { role: "tablist", "aria-label": "Shells" }), box = h("div.term-box");
  const draw = () => {
    fill(tabs, list.map((s, i) => h("span.tab-pair", h("button", { type: "button", role: "tab", "aria-selected": String(s === current), onclick: () => show(s) }, icon("terminal"), h("span", `${i + 1} ${s.title}${s.ended ? " (ended)" : ""}`)), iconButton("close", `Close shell ${i + 1}`, () => { s.close(); list.splice(list.indexOf(s), 1); if (current === s) current = list.at(-1); current ? show(current) : none(); }))), iconButton("plus", "New shell", add));
  };
  const none = () => { draw(); fill(box, empty("terminal", "No shell is open", "A shell starts in the project folder, with your own permissions.", button("Open a shell", add, { icon: "terminal", primary: true }))); };
  const show = s => { current = s; draw(); fill(box, s.term.el); requestAnimationFrame(() => { s.term.fit(); s.term.focus(); }); };
  async function add() {
    const s = await start(project, () => draw());
    list.push(s); current = s; draw(); fill(box, s.term.el);
    await new Promise(r => requestAnimationFrame(r));
    try { await s.open(); s.term.focus(); } catch (e) { list.splice(list.indexOf(s), 1); s.term.dispose(); current = list.at(-1); draw(); fill(box, empty("terminal", "No shell could be opened", e.message, button("Try again", add))); }
  }
  const press = n => () => { current?.term.send(current.term.press(n)); current?.term.focus(); };
  const ctrl = h("button.chip", { type: "button", "aria-pressed": "false", onclick: () => { const t = current?.term; if (!t) return; t.sticky = !t.sticky; ctrl.setAttribute("aria-pressed", String(t.sticky)); t.onSticky = () => { t.sticky = false; ctrl.setAttribute("aria-pressed", "false"); }; t.focus(); } }, "Ctrl");
  const keys = h("div.term-keys", { role: "group", "aria-label": "Extra keys" }, [["Esc", "Escape"], ["Tab", "Tab"]].map(([t, k]) => h("button.chip", { type: "button", onclick: press(k) }, t)), ctrl, [["←", "ArrowLeft"], ["↑", "ArrowUp"], ["↓", "ArrowDown"], ["→", "ArrowRight"]].map(([t, k]) => h("button.chip", { type: "button", "aria-label": k.slice(5), onclick: press(k) }, t)));
  ctx.el.append(h("div.page.fill.term-page", h("h1.ui-visually-hidden", "Terminal"), tabs, box, keys));
  if (current) show(current); else await add();
}
