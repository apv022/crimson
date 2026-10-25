const { app, BrowserWindow, dialog, ipcMain, screen } = require("electron");
const path = require("node:path");
const fs = require("node:fs/promises");
const { ensureProjectFolders } = require("./services/projects.cjs");
const { createRunService } = require("./services/run-service.cjs");
const { createPythonKernel } = require("./services/python-kernel.cjs");
const { createTerminalService } = require("./services/terminal.cjs");
const { registerIpcHandlers } = require("./register-ipc.cjs");
const { createErrorLogger, resolveErrorLogDirectory, sanitizeText } = require("./services/error-logger.cjs");

const isDev = Boolean(process.env.VITE_DEV_SERVER_URL);
let mainWindow;
let projectRoot = process.env.CRIMSON_PROJECT || process.cwd();
const errorLogger = createErrorLogger({
  logDirectory: resolveErrorLogDirectory({ userDataPath: app.getPath("userData") }),
});
const errorLoggerReady = errorLogger.initialize();

process.on("uncaughtException", error => {
  void errorLogger.error(error, { source: "process", event: "uncaughtException" })
    .finally(() => app.exit(1));
});
process.on("unhandledRejection", reason => {
  errorLogger.error(reason, { source: "process", event: "unhandledRejection" });
});

function diagnostic(message) {
  const safeMessage = sanitizeText(message, 2_000);
  const line = `${new Date().toISOString()} ${safeMessage}\n`;
  console.error(`[crimson] ${safeMessage}`);
  const logPath = path.join(projectRoot, "logs", "electron.log");
  void fs.mkdir(path.dirname(logPath), { recursive: true })
    .then(() => fs.appendFile(logPath, line, "utf8"))
    .catch(error => console.error(`[crimson] Could not persist diagnostic log: ${error.message}`));
}

function createWindow() {
  const area = screen.getPrimaryDisplay().workAreaSize;
  const width = Math.max(800, Math.min(1500, area.width - 80));
  const height = Math.max(600, Math.min(940, area.height - 80));
  mainWindow = new BrowserWindow({
    width,
    height,
    minWidth: Math.min(1050, width),
    minHeight: Math.min(680, height),
    fullscreen: false,
    fullscreenable: true,
    maximizable: true,
    backgroundColor: "#111318",
    title: "Crimson — Engineering Workbench",
    webPreferences: {
      preload: path.join(__dirname, "preload.cjs"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });

  mainWindow.on("unresponsive", () => {
    diagnostic("BrowserWindow renderer became unresponsive");
    errorLogger.error("BrowserWindow renderer became unresponsive", { source: "browser-window", event: "unresponsive" });
  });
  mainWindow.on("responsive", () => diagnostic("BrowserWindow renderer recovered"));
  mainWindow.on("closed", () => {
    terminal.stop();
    diagnostic("Electron window closed normally");
    mainWindow = undefined;
  });
  mainWindow.on("enter-full-screen", () => {
    diagnostic("Entered fullscreen");
    mainWindow?.webContents.send("crimson:fullscreen", true);
  });
  mainWindow.on("leave-full-screen", () => {
    diagnostic("Exited fullscreen");
    mainWindow?.webContents.send("crimson:fullscreen", false);
  });
  mainWindow.webContents.on("before-input-event", (event, input) => {
    if (input.type !== "keyDown") return;
    if (input.key === "F11") {
      event.preventDefault();
      diagnostic("F11 fullscreen toggle requested");
      mainWindow?.setFullScreen(!mainWindow.isFullScreen());
    } else if (input.key === "Escape" && mainWindow?.isFullScreen()) {
      event.preventDefault();
      diagnostic("Escape fullscreen exit requested");
      mainWindow.setFullScreen(false);
    }
  });
  mainWindow.webContents.on("render-process-gone", (_event, details) => {
    terminal.stop();
    const reason = sanitizeText(details?.reason || "unknown", 120);
    const exitCode = Number.isFinite(details?.exitCode) ? details.exitCode : "unknown";
    const message = `Renderer process exited (reason=${reason}, exitCode=${exitCode})`;
    diagnostic(message);
    errorLogger.error(message, { source: "browser-window", event: "render-process-gone" });
  });
  mainWindow.webContents.on("console-message", (_event, details) => {
    if (details.level >= 2) {
      const message = sanitizeText(details.message, 2_000);
      diagnostic(`Renderer console error: ${message} (${details.sourceId}:${details.lineNumber})`);
      errorLogger.error(message, { source: "renderer-console", event: "console-error" });
    }
  });

  diagnostic(`Window created; X11 DISPLAY=${process.env.DISPLAY || "unset"}; bounds=${JSON.stringify(mainWindow.getBounds())}`);
  if (isDev) mainWindow.loadURL(process.env.VITE_DEV_SERVER_URL);
  else mainWindow.loadFile(path.join(__dirname, "../dist/index.html"));
}

const runService = createRunService({
  getProjectRoot: () => projectRoot,
  getMainWindow: () => mainWindow,
  dialog,
});
const pythonKernel = createPythonKernel({
  getProjectRoot: () => projectRoot,
  getMainWindow: () => mainWindow,
});
const terminal = createTerminalService({
  pty: require("node-pty"),
  getProjectRoot: () => projectRoot,
  getMainWindow: () => mainWindow,
});

registerIpcHandlers({
  ipcMain,
  dialog,
  getMainWindow: () => mainWindow,
  getProjectRoot: () => projectRoot,
  setProjectRoot: root => { projectRoot = root; },
  ensureProjectFolders,
  runService,
  pythonKernel,
  terminalService: terminal,
  errorLogger,
});

ipcMain.on("crimson:report-error", (_event, report) => {
  const safeReport = report && typeof report === "object" ? report : {};
  const name = typeof safeReport.name === "string" ? safeReport.name : "RendererError";
  const message = typeof safeReport.message === "string" ? safeReport.message : "Renderer reported an error";
  const stack = typeof safeReport.stack === "string" ? safeReport.stack : undefined;
  errorLogger.error({ name, message, stack }, { source: "renderer", event: "reported-error" });
});

app.whenReady().then(async () => {
  await errorLoggerReady;
  await ensureProjectFolders(projectRoot);
  createWindow();
  app.on("activate", () => { if (BrowserWindow.getAllWindows().length === 0) createWindow(); });
}).catch(async error => {
  await errorLogger.error(error, { source: "startup", event: "app.whenReady" });
  await errorLogger.flush();
  app.exit(1);
});

let quitAfterLogFlush = false;
app.on("before-quit", event => {
  pythonKernel.stop();
  terminal.stop();
  if (quitAfterLogFlush) return;
  event.preventDefault();
  quitAfterLogFlush = true;
  setImmediate(() => {
    void errorLogger.flush().finally(() => app.exit(0));
  });
});
app.on("window-all-closed", () => { if (process.platform !== "darwin") app.quit(); });
