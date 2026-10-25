const { createProjectFilesService } = require("./services/project-files.cjs");

function pythonErrorType(value) {
  const lastLine = String(value).trim().split(/\r?\n/).at(-1) || "";
  const match = /^([A-Za-z_][A-Za-z0-9_.]{0,79}):/.exec(lastLine);
  return match ? match[1] : "PythonError";
}

function wrapIpcHandler(channel, handler, logger) {
  return async (...args) => {
    try {
      const result = await handler(...args);
      if (channel === "crimson:python" && result && result.error) {
        logger?.error(`Python cell execution failed (${pythonErrorType(result.error)})`, {
          source: "python-cell",
          channel,
        });
      } else if (channel === "crimson:run" && result && result.ok === false) {
        logger?.error("Simulation process returned a failure result", {
          source: "ipc-result",
          channel,
        });
      }
      return result;
    } catch (error) {
      // Run errors may include child stderr/tracebacks; Python cell source and
      // terminal input are never part of an error record.
      const report = channel === "crimson:python"
        ? "Python kernel request failed"
        : channel === "crimson:run"
          ? "Simulation request failed"
          : error;
      logger?.error(report, { source: "ipc", channel });
      throw error;
    }
  };
}

function registerIpcHandlers({
  ipcMain,
  dialog,
  getMainWindow,
  getProjectRoot,
  setProjectRoot,
  ensureProjectFolders,
  runService,
  pythonKernel,
  terminalService,
  errorLogger,
}) {
  const projectFiles = createProjectFilesService({ getProjectRoot });
  const handle = (channel, callback) => ipcMain.handle(channel, wrapIpcHandler(channel, callback, errorLogger));
  handle("crimson:run", (_event, request) => runService.run(request));
  handle("crimson:save-circuit", (_event, request) => runService.saveCircuitFile(request));
  handle("crimson:get-project", () => getProjectRoot());
  handle("crimson:toggle-fullscreen", () => {
    const mainWindow = getMainWindow();
    if (!mainWindow) return false;
    const next = !mainWindow.isFullScreen();
    mainWindow.setFullScreen(next);
    return next;
  });
  handle("crimson:python", (_event, code) => pythonKernel.execute(code));
  handle("crimson:terminal-start", (_event, dimensions) => terminalService.start(dimensions));
  handle("crimson:terminal-input", (_event, data) => terminalService.write(data));
  handle("crimson:terminal-resize", (_event, dimensions) => terminalService.resize(dimensions));
  handle("crimson:terminal-stop", () => terminalService.stop());
  handle("crimson:project-files-list", (_event, relativeDirectory) => projectFiles.list(relativeDirectory));
  handle("crimson:project-files-read-text", (_event, relativePath) => projectFiles.readText(relativePath));
  handle("crimson:project-files-write-text", (_event, relativePath, contents) => projectFiles.writeText(relativePath, contents));
  handle("crimson:choose-project", async () => {
    const result = await dialog.showOpenDialog(getMainWindow(), { properties: ["openDirectory"] });
    if (result.canceled) return null;
    const projectRoot = result.filePaths[0];
    if (!projectRoot) return null;
    terminalService.restart();
    setProjectRoot(projectRoot);
    await ensureProjectFolders(projectRoot);
    pythonKernel.restart();
    return projectRoot;
  });
}

module.exports = { registerIpcHandlers, wrapIpcHandler };
