const assert = require("node:assert/strict");
const { spawnSync } = require("node:child_process");
const path = require("node:path");
const test = require("node:test");

const projectRoot = path.resolve(__dirname, "..");
const localPython = process.platform === "win32"
  ? path.join(projectRoot, ".venv", "Scripts", "python.exe")
  : path.join(projectRoot, ".venv", "bin", "python");
const python = process.env.CRIMSON_PYTHON || (require("node:fs").existsSync(localPython)
  ? localPython
  : (process.platform === "win32" ? "python" : "python3"));
const solver = path.join(projectRoot, "kernels", "mechanics_solver.py");
const scipyCheck = spawnSync(python, ["-c", "import scipy"], { encoding: "utf8" });
const hasScipy = scipyCheck.status === 0;

function runRaw(input) {
  const child = spawnSync(python, [solver], { input: `${input}\n`, encoding: "utf8", maxBuffer: 32 * 1024 * 1024 });
  assert.ifError(child.error);
  return { status: child.status, result: JSON.parse(child.stdout) };
}

function runPhysics(params) {
  return runRaw(JSON.stringify({ tool: "physics2d", params }));
}

function closeTo(actual, expected, tolerance = 1e-8) {
  assert.ok(Math.abs(actual - expected) <= tolerance * Math.max(1, Math.abs(expected)),
    `expected ${actual} to be within ${tolerance} of ${expected}`);
}

test("SciPy projectile solver preserves normalized signals and ballistic motion", { skip: !hasScipy && "Set up SciPy with ./kernels/setup-mechanics.sh" }, () => {
  const params = { speed: 30, angle: 45, gravity: 9.81, duration: 1.23, dt: 0.2 };
  const { status, result } = runPhysics(params);
  assert.equal(status, 0);
  assert.equal(result.ok, true);
  assert.equal(result.tool_id, "physics2d");
  assert.equal(result.title, "2D projectile");
  assert.ok(result.run_id);
  assert.deepEqual(Object.keys(result.metadata), ["speed_m_s", "angle_degrees", "apogee_m"]);
  assert.deepEqual(result.metadata.speed_m_s, params.speed);
  assert.deepEqual(result.metadata.angle_degrees, params.angle);
  assert.ok(result.metadata.apogee_m > 0);
  assert.deepEqual(result.signals.map(({ label, unit }) => [label, unit]), [
    ["x position", "m"], ["y position", "m"], ["x velocity", "m/s"], ["y velocity", "m/s"],
  ]);
  const [x, y, vx, vy] = result.signals;
  for (const signal of result.signals.slice(1)) assert.deepEqual(x.time, signal.time);
  assert.equal(x.time.at(-1), params.duration);
  const radians = params.angle * Math.PI / 180;
  for (let index = 0; index < x.time.length; index += 1) {
    const t = x.time[index];
    closeTo(x.values[index], params.speed * Math.cos(radians) * t);
    closeTo(y.values[index], params.speed * Math.sin(radians) * t - 0.5 * params.gravity * t * t);
    closeTo(vx.values[index], params.speed * Math.cos(radians));
    closeTo(vy.values[index], params.speed * Math.sin(radians) - params.gravity * t);
  }
});

test("projectile cadence includes a final partial interval and legacy ground sample", { skip: !hasScipy && "Set up SciPy with ./kernels/setup-mechanics.sh" }, () => {
  const partial = runPhysics({ speed: 12, angle: 30, gravity: 9.8, duration: 0.1, dt: 2 });
  assert.equal(partial.status, 0);
  assert.deepEqual(partial.result.signals[0].time, [0, 0.1]);

  const params = { speed: 10, angle: 45, gravity: 10, duration: 4, dt: 0.3 };
  const { status, result } = runPhysics(params);
  assert.equal(status, 0);
  const [x, y, vx, vy] = result.signals;
  const impactIndex = x.time.length - 1;
  assert.ok(x.time[impactIndex] > 2 * params.speed * Math.sin(Math.PI / 4) / params.gravity);
  closeTo(y.values[impactIndex], 0);
  closeTo(x.values[impactIndex], params.speed * Math.cos(Math.PI / 4) * x.time[impactIndex]);
  closeTo(vx.values[impactIndex], params.speed * Math.cos(Math.PI / 4));
  closeTo(vy.values[impactIndex], params.speed * Math.sin(Math.PI / 4) - params.gravity * x.time[impactIndex]);
});

test("projectile rejects malformed and non-positive inputs", () => {
  for (const input of [
    "not-json",
    '{"tool":"physics2d","params":null}',
    JSON.stringify({ tool: "physics2d", params: { speed: 0, angle: 45, gravity: 9.81, duration: 1, dt: 0.1 } }),
    JSON.stringify({ tool: "physics2d", params: { speed: 10, angle: "bad", gravity: 9.81, duration: 1, dt: 0.1 } }),
    JSON.stringify({ tool: "physics2d", params: { speed: 10, angle: 45, gravity: 0, duration: 1, dt: 0.1 } }),
    JSON.stringify({ tool: "physics2d", params: { speed: 10, angle: 45, gravity: 9.81, duration: 1, dt: 0 } }),
  ]) {
    const { status, result } = runRaw(input);
    assert.equal(status, 1, input);
    assert.equal(result.ok, false);
    assert.ok(result.error);
  }
});
