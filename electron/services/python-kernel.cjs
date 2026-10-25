const { spawn } = require("node:child_process");
const path = require("node:path");

function createPythonKernel({ getProjectRoot, getMainWindow }) {
  let processHandle;
  let pending = [];
  let queue = Promise.resolve();

  function rejectPendingFor(child, error) {
    const retained = [];
    for (const entry of pending) {
      if (entry.child === child) entry.reject(error);
      else retained.push(entry);
    }
    pending = retained;
  }

  function start() {
    if (processHandle && processHandle.exitCode === null) return processHandle;

    const child = spawn("python3", [path.join(__dirname, "../../kernels/python_kernel.py")], {
      cwd: getProjectRoot(),
      env: { ...process.env, CRIMSON_PROJECT: getProjectRoot() },
      stdio: ["pipe", "pipe", "pipe"],
    });
    processHandle = child;

    let buffer = "";
    child.stdout.setEncoding("utf8").on("data", chunk => {
      buffer += chunk;
      const lines = buffer.split("\n");
      buffer = lines.pop() || "";
      for (const line of lines) {
        const index = pending.findIndex(entry => entry.child === child);
        if (index < 0) continue;
        const [entry] = pending.splice(index, 1);
        try { entry.resolve(JSON.parse(line)); }
        catch { entry.reject(new Error("Python kernel returned invalid protocol data")); }
      }
    });
    child.stderr.setEncoding("utf8").on("data", text => {
      if (text.trim()) getMainWindow()?.webContents.send("crimson:kernel-log", text.trim());
    });
    child.on("error", error => {
      if (processHandle === child) processHandle = undefined;
      rejectPendingFor(child, new Error(`Python kernel failed: ${error.message}`));
    });
    child.on("exit", code => {
      if (processHandle === child) processHandle = undefined;
      rejectPendingFor(child, new Error(`Python kernel stopped (${code ?? "unknown status"})`));
    });
    return child;
  }

  function executeOne(code) {
    const child = start();
    return new Promise((resolve, reject) => {
      const entry = { child, resolve, reject };
      pending.push(entry);
      try {
        child.stdin.write(`${JSON.stringify({ code })}\n`, error => {
          if (!error) return;
          pending = pending.filter(candidate => candidate !== entry);
          reject(error);
        });
      } catch (error) {
        pending = pending.filter(candidate => candidate !== entry);
        reject(error);
      }
    });
  }

  function execute(code) {
    const response = queue.catch(() => {}).then(() => executeOne(String(code)));
    queue = response.catch(() => {});
    return response;
  }

  function restart() {
    const child = processHandle;
    processHandle = undefined;
    if (!child) return;
    rejectPendingFor(child, new Error("Project changed; Python kernel restarted"));
    child.kill();
  }

  function stop() {
    const child = processHandle;
    processHandle = undefined;
    if (!child) return;
    rejectPendingFor(child, new Error("Python kernel stopped"));
    child.kill();
  }

  return { execute, restart, stop };
}

module.exports = { createPythonKernel };
