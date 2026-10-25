const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const { existsSync } = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { spawnSync } = require("node:child_process");
const { test } = require("node:test");
const { ensureProjectFolders } = require("../electron/services/projects.cjs");
const { createRunService } = require("../electron/services/run-service.cjs");

const projectRoot = path.resolve(__dirname, "..");
const localPython = process.platform === "win32"
  ? path.join(projectRoot, ".venv", "Scripts", "python.exe")
  : path.join(projectRoot, ".venv", "bin", "python");
const python = process.env.CRIMSON_PYTHON || (existsSync(localPython)
  ? localPython
  : (process.platform === "win32" ? "python" : "python3"));
const scipyCheck = spawnSync(python, ["-c", "import scipy"], { encoding: "utf8" });
const hasScipy = scipyCheck.status === 0;
if (!process.env.CRIMSON_PYTHON) process.env.CRIMSON_PYTHON = python;

async function withService(callback) {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "crimson-run-service-"));
  await ensureProjectFolders(root);
  const service = createRunService({ getProjectRoot: () => root, getMainWindow: () => null, dialog: {} });
  try {
    return await callback(service, root);
  } finally {
    await fs.rm(root, { recursive: true, force: true });
  }
}

test("run service dispatches Python projectile and persists its normalized result", { skip: !hasScipy && "Set up SciPy with ./kernels/setup-mechanics.sh" }, async () => {
  await withService(async (service, root) => {
    const result = await service.run({
      tool: "physics2d",
      params: { speed: 20, angle: 45, gravity: 9.81, duration: 2, dt: 0.2 },
    });
    assert.equal(result.ok, true);
    assert.equal(result.tool_id, "physics2d");
    assert.match(result.run_id, /^\d+-[a-f0-9]{8}$/);
    const saved = JSON.parse(await fs.readFile(path.join(root, "runs", result.run_id, "run.json"), "utf8"));
    assert.equal(saved.tool_id, "physics2d");
    assert.equal(saved.run_id, result.run_id);
    assert.deepEqual(saved.signals.map(signal => signal.unit), ["m", "m", "m/s", "m/s"]);
  });
});

test("run service sends mechanics scenes through the dedicated Python solver", { skip: !hasScipy && "Set up SciPy with ./kernels/setup-mechanics.sh" }, async () => {
  await withService(async (service, root) => {
    const result = await service.run({ tool: "mechanics", params: {
      duration: 1, dt: 0.5,
      bodies: [
        { name: "Dragged", x: 2.5, y: 1.25, theta: 0.4, vx: 0, vy: 0, omega: 0, mass: 1, inertia: 2, gravity: 0, torque: 0, forces: [] },
        { name: "Second", x: -1, y: 0, theta: 0, vx: 0, vy: 0, omega: 0, mass: 2, inertia: 1, gravity: 0, torque: 0, forces: [] },
      ],
    } });
    assert.equal(result.tool_id, "mechanics");
    assert.equal(result.metadata.body_count, 2);
    assert.equal(result.signals.length, 12);
    assert.equal(result.signals[0].label, "Dragged · x position");
    assert.equal(result.signals[0].values[0], 2.5);
    assert.equal(result.signals[1].values[0], 1.25);
    const saved = JSON.parse(await fs.readFile(path.join(root, "runs", result.run_id, "run.json"), "utf8"));
    assert.deepEqual(saved, result);
  });
});

test("run service rejects unknown tools before spawning a solver", async () => {
  const service = createRunService({ getProjectRoot: () => process.cwd(), getMainWindow: () => null, dialog: {} });
  await assert.rejects(service.run({ tool: "unknown", params: {} }), /Unknown simulation tool/);
});
