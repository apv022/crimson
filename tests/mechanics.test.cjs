const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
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
const python = process.env.CRIMSON_PYTHON || (require("node:fs").existsSync(localPython) ? localPython : (process.platform === "win32" ? "python" : "python3"));
const solver = path.join(projectRoot, "kernels", "mechanics_solver.py");
const scipyCheck = spawnSync(python, ["-c", "import scipy"], { encoding: "utf8" });
const hasScipy = scipyCheck.status === 0;
if (!process.env.CRIMSON_PYTHON) process.env.CRIMSON_PYTHON = python;

function closeTo(actual, expected, tolerance = 1e-7) {
  assert.ok(Math.abs(actual - expected) <= tolerance * Math.max(1, Math.abs(expected)),
    `expected ${actual} to be within ${tolerance} of ${expected}`);
}

async function withService(callback) {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "crimson-mechanics-"));
  await ensureProjectFolders(root);
  const service = createRunService({ getProjectRoot: () => root, getMainWindow: () => null, dialog: {} });
  try {
    return await callback(service, root);
  } finally {
    await fs.rm(root, { recursive: true, force: true });
  }
}

function runRaw(input, interpreter = python) {
  const child = spawnSync(interpreter, [solver], { input: `${input}\n`, encoding: "utf8" });
  assert.ifError(child.error);
  return { status: child.status, result: JSON.parse(child.stdout) };
}

test("mechanics solves free-body translation and rotation and persists normalized signals", { skip: !hasScipy && "Set up the project-local mechanics runtime with ./kernels/setup-mechanics.sh" }, async () => {
  await withService(async (service, root) => {
    const params = {
      x: 1, y: 2, theta: 0.3, vx: 2, vy: -1, omega: 0.5,
      mass: 2, inertia: 4, gravity: 0, torque: 8,
      forces: [{ fx: 4, fy: 0, point_x: 0, point_y: 0 }], duration: 1, dt: 0.3,
    };
    const result = await service.run({ tool: "mechanics", params });
    assert.equal(result.ok, true);
    assert.equal(result.tool_id, "mechanics");
    assert.equal(result.title, "Planar free rigid body");
    assert.match(result.run_id, /^\d+-[a-f0-9]{8}$/);
    assert.deepEqual(result.signals.map(({ label, unit }) => [label, unit]), [
      ["x position", "m"], ["y position", "m"], ["orientation", "rad"],
      ["x velocity", "m/s"], ["y velocity", "m/s"], ["angular velocity", "rad/s"],
    ]);
    const times = result.signals[0].time;
    assert.deepEqual(times, [0, 0.3, 0.6, 0.8999999999999999, 1]);
    assert.equal(times.at(-1), params.duration);
    const [x, y, theta, vx, vy, omega] = result.signals.map(signal => signal.values);
    for (let i = 0; i < times.length; i += 1) {
      const t = times[i];
      closeTo(x[i], params.x + params.vx * t + 0.5 * (4 / params.mass) * t * t);
      closeTo(y[i], params.y + params.vy * t);
      closeTo(theta[i], params.theta + params.omega * t + 0.5 * (params.torque / params.inertia) * t * t);
      closeTo(vx[i], params.vx + (4 / params.mass) * t);
      closeTo(vy[i], params.vy);
      closeTo(omega[i], params.omega + (params.torque / params.inertia) * t);
    }

    const saved = JSON.parse(await fs.readFile(path.join(root, "runs", result.run_id, "run.json"), "utf8"));
    assert.deepEqual(saved, result);

    const rotatedLever = await service.run({ tool: "mechanics", params: {
      mass: 1, inertia: 2, gravity: 0, theta: Math.PI / 2, duration: 0.01, dt: 0.01,
      forces: [{ fx: -3, fy: 0, point_x: 2, point_y: 0 }],
    } });
    assert.ok(rotatedLever.signals[5].values.at(-1) > 0,
      "rotated +x lever arm crossed with -x force must produce positive torque");

    const gravityAndForce = await service.run({ tool: "mechanics", params: {
      x: -2, y: 3, vx: 1, vy: 2, mass: 4, inertia: 1, gravity: 9.81,
      forces: [{ fx: 4, fy: 8, point_x: 0, point_y: 0 }], duration: 1, dt: 0.25,
    } });
    const [gx, gy, , gvx, gvy] = gravityAndForce.signals.map(signal => signal.values);
    for (let i = 0; i < gravityAndForce.signals[0].time.length; i += 1) {
      const t = gravityAndForce.signals[0].time[i];
      closeTo(gx[i], -2 + t + 0.5 * t * t);
      closeTo(gy[i], 3 + 2 * t + 0.5 * (2 - 9.81) * t * t);
      closeTo(gvx[i], 1 + t);
      closeTo(gvy[i], 2 + (2 - 9.81) * t);
    }
  });
});

test("mechanics scene solves each independently configured body and names its signals", { skip: !hasScipy && "Set up the project-local mechanics runtime with ./kernels/setup-mechanics.sh" }, () => {
  const { status, result } = runRaw(JSON.stringify({ tool: "mechanics", params: {
    duration: 1, dt: 0.5,
    bodies: [
      { name: "Dragged", x: 2.5, y: 1.25, theta: 0, vx: 1, vy: 0, omega: 0, mass: 1, inertia: 2, gravity: 0, torque: 0, forces: [] },
      { name: "Second", x: -1, y: 0, theta: 0, vx: 0, vy: 0, omega: 0, mass: 2, inertia: 1, gravity: 0, torque: 0, forces: [{ fx: 4, fy: 0, point_x: 0, point_y: 0 }] },
    ],
  } }));
  assert.equal(status, 0);
  assert.equal(result.metadata.body_count, 2);
  assert.equal(result.signals.length, 12);
  assert.equal(result.signals[0].label, "Dragged · x position");
  assert.equal(result.signals[0].values[0], 2.5);
  closeTo(result.signals[0].values.at(-1), 3.5);
  assert.equal(result.signals[6].label, "Second · x position");
  closeTo(result.signals[6].values.at(-1), 0);
});

test("mechanics rejects malformed, non-finite, and non-positive physical inputs", () => {
  const invalidRequests = [
    "not-json",
    '{"tool":"mechanics","params":null}',
    '{"tool":"mechanics","params":{"mass":0,"inertia":1,"duration":1,"dt":0.1}}',
    '{"tool":"mechanics","params":{"mass":1,"inertia":-1,"duration":1,"dt":0.1}}',
    '{"tool":"mechanics","params":{"mass":1,"inertia":1,"duration":1,"dt":0.1,"x":1e309}}',
    '{"tool":"mechanics","params":{"mass":1,"inertia":1,"duration":1,"dt":0.1,"forces":"not-an-array"}}',
  ];
  for (const input of invalidRequests) {
    const { status, result } = runRaw(input);
    assert.equal(status, 1, input);
    assert.equal(result.ok, false);
    assert.ok(result.error);
  }
});

test("mechanics reports an actionable missing-SciPy setup error", { skip: process.platform === "win32" }, async () => {
  if (process.platform === "win32") return;
  const temporary = await fs.mkdtemp(path.join(os.tmpdir(), "crimson-no-scipy-"));
  const wrapper = path.join(temporary, "python-no-site-packages");
  const oldPython = process.env.CRIMSON_PYTHON;
  try {
    await fs.writeFile(wrapper, `#!/bin/sh\nexec ${JSON.stringify(python)} -S "$@"\n`, { mode: 0o755 });
    process.env.CRIMSON_PYTHON = wrapper;
    await withService(async service => {
      await assert.rejects(service.run({ tool: "mechanics", params: {
        mass: 1, inertia: 1, duration: 1, dt: 0.1,
      } }), /SciPy is not installed.*setup-mechanics\.sh/);
    });
  } finally {
    if (oldPython === undefined) delete process.env.CRIMSON_PYTHON;
    else process.env.CRIMSON_PYTHON = oldPython;
    await fs.rm(temporary, { recursive: true, force: true });
  }
});

test("mechanics reports an actionable configured-interpreter launch failure", async () => {
  const oldPython = process.env.CRIMSON_PYTHON;
  try {
    process.env.CRIMSON_PYTHON = path.join(os.tmpdir(), "missing-crimson-python-interpreter");
    await withService(async service => {
      await assert.rejects(service.run({ tool: "mechanics", params: {} }), /Python simulation solver unavailable.*setup-mechanics\.sh/);
    });
  } finally {
    if (oldPython === undefined) delete process.env.CRIMSON_PYTHON;
    else process.env.CRIMSON_PYTHON = oldPython;
  }
});
