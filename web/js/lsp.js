// A language-server client that only asks for problems (diagnostics).

import { json, streamURL } from "./api.js";
import { state } from "./store.js";

const SERVED = { python: "python", c: "c", cpp: "cpp", arduino: "cpp" };
// Language servers come with the terminal (docs/API.md); without it, do not ask.
export const served = kind => state.session?.terminal && SERVED[kind];

/** Resolves to {change(text), close(), name} or throws when there is no server. */
export async function connect({ project, kind, path, root, text, onproblems, onend }) {
  const language = SERVED[kind], { id } = await json("lsp/open", { project, language });
  const uri = "file://" + (root.replace(/\/$/, "") + "/" + path).split("/").map(encodeURIComponent).join("/");
  const es = new EventSource(streamURL(`lsp/${id}/stream`)), waiting = new Map();
  let seq = 0, version = 1, open = true, chain = Promise.resolve();
  const send = m => (chain = chain.then(() => open && json(`lsp/${id}/send`, { jsonrpc: "2.0", ...m })).catch(() => {}));
  const ask = (method, params) => new Promise((ok, no) => { const n = ++seq; waiting.set(n, { ok, no }); send({ id: n, method, params }); });
  const close = () => {
    if (!open) return;
    open = false; es.close();
    navigator.sendBeacon?.(streamURL(`lsp/${id}/close`), new Blob(["{}"], { type: "application/json" })) || json(`lsp/${id}/close`).catch(() => {});
  };
  es.addEventListener("message", e => {
    let m;
    try { m = JSON.parse(e.data); } catch { return; }
    if (m.id != null && m.method) return send({ id: m.id, result: m.method === "workspace/configuration" ? (m.params?.items || []).map(() => null) : null });
    if (m.id != null) { const w = waiting.get(m.id); waiting.delete(m.id); return m.error ? w?.no(new Error(m.error.message)) : w?.ok(m.result); }
    if (m.method === "textDocument/publishDiagnostics" && decodeURIComponent(m.params.uri) === decodeURIComponent(uri)) onproblems(m.params.diagnostics.map(d => ({ line: d.range.start.line + 1, column: d.range.start.character + 1, severity: ["error", "error", "warning", "info", "info"][d.severity || 1], message: d.message, source: d.source })));
  });
  es.onerror = () => { if (open && es.readyState === EventSource.CLOSED) { open = false; onend?.(); } };
  addEventListener("pagehide", close, { once: true });
  try {
    const late = new Promise((_, no) => setTimeout(() => no(new Error("the language server did not answer")), 15000));
    const info = await Promise.race([late, ask("initialize", { processId: null, rootUri: "file://" + root.split("/").map(encodeURIComponent).join("/"), capabilities: { textDocument: { publishDiagnostics: {}, synchronization: {} } } })]);
    send({ method: "initialized", params: {} });
    send({ method: "textDocument/didOpen", params: { textDocument: { uri, languageId: language, version, text } } });
    return { name: info?.serverInfo?.name || "language server", close, change: t => open && send({ method: "textDocument/didChange", params: { textDocument: { uri, version: ++version }, contentChanges: [{ text: t }] } }) };
  } catch (e) { close(); throw e; }
}
