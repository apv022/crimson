const { contextBridge, ipcRenderer } = require("electron");

function reportError(report) {
  try {
    const source = report && typeof report === "object" ? report : { message: report };
    const safe = {};
    for (const key of ["name", "message", "stack"]) {
      if (typeof source[key] === "string") safe[key] = source[key].slice(0, key === "stack" ? 8_000 : 2_000);
    }
    ipcRenderer.send("crimson:report-error", safe);
  } catch {
    // Error reporting must not become a second renderer failure.
  }
}

contextBridge.exposeInMainWorld("crimson", {
  reportError,
  run: request => ipcRenderer.invoke("crimson:run", request),
  saveCircuit: circuit => ipcRenderer.invoke("crimson:save-circuit", circuit),
  runPython: code => ipcRenderer.invoke("crimson:python", code),
  getProject: () => ipcRenderer.invoke("crimson:get-project"),
  toggleFullscreen: () => ipcRenderer.invoke("crimson:toggle-fullscreen"),
  chooseProject: () => ipcRenderer.invoke("crimson:choose-project"),
  projectFiles: {
    list: relativeDirectory => ipcRenderer.invoke("crimson:project-files-list", relativeDirectory),
    readText: relativePath => ipcRenderer.invoke("crimson:project-files-read-text", relativePath),
    writeText: (relativePath, contents) => ipcRenderer.invoke("crimson:project-files-write-text", relativePath, contents),
  },
  terminal: {
    start: dimensions => ipcRenderer.invoke("crimson:terminal-start", dimensions),
    write: data => ipcRenderer.invoke("crimson:terminal-input", data),
    resize: dimensions => ipcRenderer.invoke("crimson:terminal-resize", dimensions),
    stop: () => ipcRenderer.invoke("crimson:terminal-stop"),
    onOutput: callback => {
      const listener = (_event, data) => callback(data);
      ipcRenderer.on("crimson:terminal-output", listener);
      return () => ipcRenderer.removeListener("crimson:terminal-output", listener);
    },
    onExit: callback => {
      const listener = (_event, details) => {
        if (details && ((details.exitCode !== null && details.exitCode !== 0) || details.signal != null)) {
          reportError({
            name: "TerminalProcessError",
            message: `Terminal process exited (exitCode=${details.exitCode ?? "unknown"}, signal=${details.signal ?? "none"})`,
          });
        }
        callback(details);
      };
      ipcRenderer.on("crimson:terminal-exit", listener);
      return () => ipcRenderer.removeListener("crimson:terminal-exit", listener);
    },
  },
  onKernelLog: callback => ipcRenderer.on("crimson:kernel-log", (_event, text) => callback(text)),
  onFullscreenChange: callback => {
    const listener = (_event, fullscreen) => callback(fullscreen);
    ipcRenderer.on("crimson:fullscreen", listener);
    return () => ipcRenderer.removeListener("crimson:fullscreen", listener);
  },
});
