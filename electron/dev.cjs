const { spawn } = require("node:child_process");
const http = require("node:http");
const path = require("node:path");

const root = path.resolve(__dirname, "..");
const viteScript = path.join(root, "node_modules/vite/bin/vite.js");
let vite;
let electron;
let stopping = false;
let startingVite = false;

function stop(signal) {
  if (stopping) return;
  stopping = true;
  electron?.kill(signal);
  vite?.kill(signal);
}

process.on("SIGINT", () => stop("SIGINT"));
process.on("SIGTERM", () => stop("SIGTERM"));

function launchElectron() {
  if (stopping) return;
  console.log("[dev] Vite is ready; launching Electron on X11.");
  electron = spawn(process.execPath, [path.join(__dirname, "launch.cjs"), "--dev"], {
    cwd: root,
    stdio: "inherit",
    env: process.env,
  });
  electron.on("exit", code => {
    if (!stopping) console.log(`[dev] Electron exited (${code}); Vite remains available. Reopen with npm run app:dev.`);
  });
}

function waitForVite() {
  if (stopping) return;
  const request = http.get("http://127.0.0.1:5173", response => {
    response.resume();
    launchElectron();
  });
  request.on("error", () => setTimeout(waitForVite, 250));
}

function startVite() {
  if (stopping || startingVite) return;
  startingVite = true;
  vite = spawn(process.execPath, [viteScript, "--host", "127.0.0.1"], {
    cwd: root,
    stdio: "inherit",
    env: process.env,
  });
  vite.on("exit", code => {
    if (!stopping) {
      console.error(`[dev] Vite exited (${code}); stopping Electron.`);
      stop("SIGTERM");
      process.exitCode = code || 1;
    }
  });
  waitForVite();
}

const existing = http.get("http://127.0.0.1:5173", response => {
  response.resume();
  console.log("[dev] Reusing existing Vite server on :5173.");
  launchElectron();
});
existing.on("error", startVite);
