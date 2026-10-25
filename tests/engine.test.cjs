const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");

const root = path.resolve(__dirname, "..");

test("active physics paths do not build or launch a C++ simulation engine", () => {
  const packageJson = JSON.parse(fs.readFileSync(path.join(root, "package.json"), "utf8"));
  for (const scriptName of ["dev", "build", "test"]) {
    assert.doesNotMatch(packageJson.scripts[scriptName], /engine:build|g\+\+|crimson-engine/);
  }
  assert.equal(Object.hasOwn(packageJson.scripts, "engine:build"), false);

  const runService = fs.readFileSync(path.join(root, "electron/services/run-service.cjs"), "utf8");
  const pythonService = fs.readFileSync(path.join(root, "electron/services/mechanics-solver.cjs"), "utf8");
  assert.doesNotMatch(runService, /runCppEngine|crimson-engine|engine\/build/);
  assert.match(runService, /runMechanicsSolver/);
  assert.match(pythonService, /mechanics_solver\.py/);

  assert.equal(fs.existsSync(path.join(root, "engine/main.cpp")), false);
  assert.equal(fs.existsSync(path.join(root, "engine/physics.cpp")), false);
  assert.equal(fs.existsSync(path.join(root, "engine/experiment.cpp")), true,
    "the legacy Experiment implementation remains as dormant source");
});
