const { spawn } = require("node:child_process");
const path = require("node:path");
const { existsSync } = require("node:fs");

function projectVenvPython(root) {
  return process.platform === "win32"
    ? path.join(root, ".venv", "Scripts", "python.exe")
    : path.join(root, ".venv", "bin", "python");
}

function resolvePython(projectRoot) {
  if (process.env.CRIMSON_PYTHON) return process.env.CRIMSON_PYTHON;
  const projectPython = projectVenvPython(projectRoot);
  const appPython = projectVenvPython(path.join(__dirname, "../.."));
  if (existsSync(projectPython)) return projectPython;
  if (existsSync(appPython)) return appPython;
  return process.platform === "win32" ? "python" : "python3";
}

/** Run one simulation in its own SciPy process, separate from the Script IDE kernel. */
function runMechanicsSolver(request, { getProjectRoot }) {
  return new Promise((resolve, reject) => {
    const projectRoot = getProjectRoot();
    const python = resolvePython(projectRoot);
    const solver = path.join(__dirname, "../../kernels/mechanics_solver.py");
    const child = spawn(python, [solver], { cwd: projectRoot, stdio: ["pipe", "pipe", "pipe"] });
    let stdout = "";
    let stderr = "";
    let settled = false;
    const fail = error => {
      if (settled) return;
      settled = true;
      reject(error);
    };

    child.stdout.setEncoding("utf8").on("data", chunk => { stdout += chunk; });
    child.stderr.setEncoding("utf8").on("data", chunk => { stderr += chunk; });
    child.on("error", error => {
      const setup = "Set CRIMSON_PYTHON to a Python interpreter with SciPy, or run ./kernels/setup-mechanics.sh to create the project-local .venv.";
      fail(new Error(`Python simulation solver unavailable (${python}): ${error.message}. ${setup}`));
    });
    child.on("close", code => {
      if (settled) return;
      try {
        const result = JSON.parse(stdout);
        if (code !== 0 || !result.ok) {
          return fail(new Error(result.error || stderr || `Python simulation solver exited with ${code}`));
        }
        settled = true;
        resolve(result);
      } catch (error) {
        fail(new Error(`Python simulation solver returned invalid output${stderr ? `: ${stderr.trim()}` : ""}${error instanceof Error ? ` (${error.message})` : ""}`));
      }
    });
    child.stdin.end(`${JSON.stringify(request)}\n`);
  });
}

module.exports = { runMechanicsSolver, resolvePython };
