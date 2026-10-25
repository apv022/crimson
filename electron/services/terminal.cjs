const path = require("node:path");

function createTerminalService({ pty, getProjectRoot, getMainWindow }) {
  let session;

  function notify(channel, payload) {
    const mainWindow = getMainWindow();
    if (!mainWindow || mainWindow.isDestroyed?.() || mainWindow.webContents.isDestroyed?.()) return;
    try { mainWindow.webContents.send(channel, payload); }
    catch { /* The renderer may have closed between the destroyed check and send. */ }
  }

  function start({ cols = 80, rows = 24 } = {}) {
    if (session) return { running: true, cwd: session.cwd };

    const cwd = path.resolve(getProjectRoot());
    const shell = process.env.SHELL || (process.platform === "win32" ? "powershell.exe" : "/bin/bash");
    const terminal = pty.spawn(shell, [], {
      name: "xterm-256color",
      cols: normalizeDimension(cols, 80),
      rows: normalizeDimension(rows, 24),
      cwd,
      env: { ...process.env, CRIMSON_PROJECT: cwd },
    });
    const current = { terminal, cwd, subscriptions: [] };
    session = current;
    current.subscriptions.push(terminal.onData(data => {
      if (session === current) notify("crimson:terminal-output", data);
    }));
    current.subscriptions.push(terminal.onExit(({ exitCode, signal }) => {
      if (session !== current) return;
      session = undefined;
      dispose(current);
      notify("crimson:terminal-exit", { exitCode, signal });
    }));
    return { running: true, cwd };
  }

  function write(data) {
    if (!session) throw new Error("Terminal is not running");
    session.terminal.write(String(data));
    return true;
  }

  function resize({ cols, rows }) {
    if (!session) return false;
    session.terminal.resize(normalizeDimension(cols, 80), normalizeDimension(rows, 24));
    return true;
  }

  function stop() {
    const current = session;
    if (!current) return false;
    session = undefined;
    dispose(current);
    current.terminal.kill();
    notify("crimson:terminal-exit", { exitCode: null, signal: null });
    return true;
  }

  return { start, write, resize, stop, restart: stop };
}

function normalizeDimension(value, fallback) {
  const dimension = Number(value);
  return Number.isFinite(dimension) ? Math.max(2, Math.min(500, Math.floor(dimension))) : fallback;
}

function dispose(current) {
  for (const subscription of current.subscriptions) subscription?.dispose?.();
  current.subscriptions.length = 0;
}

module.exports = { createTerminalService };
