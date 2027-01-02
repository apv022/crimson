// The HTTP API. Every URL is relative to the page, so Crimson also works
// under a path prefix.

const V1 = "api/v1/";
const enc = p => p.split("/").map(encodeURIComponent).join("/");

// Signing in puts a session token in the fragment. It is kept in this origin's
// own storage and sent by the page, never by the browser on its own.
const KEY = "crimson.session";
let token = "";
try { token = localStorage.getItem(KEY) || ""; } catch { /* no storage */ }
if (location.hash.startsWith("#session=")) {
  token = location.hash.slice("#session=".length);
  history.replaceState(history.state, "", location.pathname + location.search);
  try { localStorage.setItem(KEY, token); } catch { /* this page only */ }
}
const authed = headers => token ? { ...headers, "Crimson-Session": token } : { ...headers };

export class ApiError extends Error {
  constructor(code, message, status = 0) { super(message); this.code = code; this.status = status; }
}

async function request(path, options) {
  let res;
  try {
    res = await fetch(V1 + path, { credentials: "same-origin", ...options, headers: authed(options?.headers) });
  } catch (e) {
    if (e.name === "AbortError") throw e;
    throw new ApiError("offline", "Crimson cannot be reached.");
  }
  let body = null;
  const text = await res.text();
  try { body = text ? JSON.parse(text) : {}; } catch { /* a proxy's page, not ours */ }
  if (!res.ok || !body) {
    if (!body?.error && [502, 503, 504].includes(res.status)) throw new ApiError("offline", "Crimson is not running or cannot be reached.", res.status);
    throw new ApiError(body?.error?.code || "error", body?.error?.message || `The server answered ${res.status}.`, res.status);
  }
  return body;
}

export const json = (path, body, options = {}) => request(path, { method: "POST", headers: { "Content-Type": "application/json" },
  body: typeof body === "string" ? body : JSON.stringify(body ?? {}), ...options });

/** Run an action and return its result. */
export const action = async (name, args, options) => (await json("actions/" + encodeURIComponent(name), args, options)).result;
export const session = () => request("session");

// Addresses for what cannot send a header: pictures, downloads, event streams.
export const streamURL = path => V1 + path + (token ? (path.includes("?") ? "&" : "?") + "session=" + encodeURIComponent(token) : "");
export const fileURL = (project, path, save) => streamURL(`files/${encodeURIComponent(project)}/${enc(path)}${save ? "?download=1" : ""}`);
export const runURL = (project, run, path, save) => streamURL(`runs/${encodeURIComponent(project)}/${encodeURIComponent(run)}/${enc(path)}${save ? "?download=1" : ""}`);
/** Tell the server something while the page is going away. */
export const farewell = path => { fetch(V1 + path, { method: "POST", keepalive: true, credentials: "same-origin", headers: authed({ "Content-Type": "application/json" }), body: "{}" }).catch(() => {}); };

const TYPES = ["run", "log", "telemetry", "approval", "activity", "project", "packs", "reset"];

/**
 * Follow the event stream. The browser reconnects by itself and resumes with
 * the last id; when it gives up (a proxy error, a restart) we start again.
 * After repeated failures onPoll runs every few seconds instead.
 */
export function follow({ onEvent, onState, onPoll }) {
  let es, timer, poll, last = "", fails = 0, closed = false;
  const open = () => {
    clearTimeout(timer);
    es = new EventSource(streamURL("events" + (last ? "?since=" + encodeURIComponent(last) : "")));
    es.onopen = () => { fails = 0; clearInterval(poll); poll = 0; onState("live"); };
    es.onerror = () => {
      fails++;
      onState(navigator.onLine === false ? "offline" : "reconnecting");
      if (es.readyState === EventSource.CLOSED || fails > 4) {
        es.close();
        timer = setTimeout(open, Math.min(15000, 1000 * 2 ** Math.min(fails, 4)));
      }
      if (fails >= 3 && !poll) poll = setInterval(onPoll, 4000);
    };
    for (const t of TYPES) es.addEventListener(t, e => {
      last = e.lastEventId || last;
      let d;
      try { d = JSON.parse(e.data); } catch { return; }
      onEvent(d);
    });
  };
  const again = () => { if (!closed && es.readyState !== EventSource.OPEN) { es.close(); fails = 0; open(); } };
  addEventListener("online", again);
  addEventListener("offline", () => onState("offline"));
  document.addEventListener("visibilitychange", () => { if (!document.hidden) again(); });
  addEventListener("pagehide", () => { closed = true; es.close(); clearTimeout(timer); });
  addEventListener("pageshow", e => { if (e.persisted) { closed = false; open(); } });
  open();
}
