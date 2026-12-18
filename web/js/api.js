// Thin client for the loopback API. Every write carries X-Crimson so a
// cross-site page cannot forge it with a plain form post.

export class ApiError extends Error {
  constructor(message, missing) { super(message); this.missing = missing; }
}

async function call(method, url, body) {
  const res = await fetch(url, {
    method,
    headers: body !== undefined ? { "Content-Type": "application/json", "X-Crimson": "1" } : { "X-Crimson": "1" },
    body: body !== undefined ? JSON.stringify(body) : undefined,
    credentials: "same-origin",
  });
  let data = null;
  try { data = await res.json(); } catch { /* empty */ }
  if (!res.ok) throw new ApiError(data?.error || `${res.status} ${res.statusText}`, data?.missing);
  return data;
}

const q = params => new URLSearchParams(params).toString();

export const api = {
  state: () => call("GET", "/api/state"),
  solvers: () => call("GET", "/api/solvers"),
  open: path => call("POST", "/api/project/open", { path }),
  create: (path, name, example) => call("POST", "/api/project/create", { path, name, example }),
  adopt: () => call("POST", "/api/project/adopt", {}),
  tree: () => call("GET", "/api/tree"),
  read: path => call("GET", `/api/file?${q({ path })}`),
  write: (path, text) => call("PUT", "/api/file", { path, text }),
  newFile: (path, template) => call("POST", "/api/file/new", { path, template }),
  circuitCheck: (text, name) => call("POST", "/api/circuit/check", { text, name }),
  circuitImport: path => call("POST", "/api/circuit/import", { path }),
  sceneCheck: text => call("POST", "/api/scene/check", { text }),
  run: (path, sweep) => call("POST", "/api/run", { path, sweep }),
  job: (id, offset) => call("GET", `/api/job?${q({ id, offset })}`),
  cancel: job => call("POST", "/api/job/cancel", { job }),
  runs: () => call("GET", "/api/runs"),
  runGet: id => call("GET", `/api/run?${q({ id })}`),
  runDelete: id => call("DELETE", `/api/run?${q({ id })}`),
  exportCSV: (series, name) => call("POST", "/api/export/csv", { series, name }),
};
