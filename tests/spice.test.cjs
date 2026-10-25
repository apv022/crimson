const assert = require("node:assert/strict");
const { spawnSync } = require("node:child_process");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { normalizeCircuit, buildCircuitNetlist, parseWrdata, runNgspiceCircuit } = require("../electron/spice.cjs");

const defaultCircuit = {
  duration: 0.02,
  timeStep: 0.0001,
  components: [
    { ref: "V1", kind: "V", n1: "vin", n2: "0", value: 5, sourceMode: "step" },
    { ref: "R1", kind: "R", n1: "vin", n2: "n1", value: 10 },
    { ref: "L1", kind: "L", n1: "n1", n2: "n2", value: 0.1 },
    { ref: "C1", kind: "C", n1: "n2", n2: "0", value: 0.001 },
  ],
};

test("normalizes a connected circuit and writes a transient SPICE netlist", () => {
  const circuit = normalizeCircuit(defaultCircuit);
  const netlist = buildCircuitNetlist(circuit).netlist;
  assert.equal(circuit.components.length, 4);
  assert.match(netlist, /V1 vin 0 PULSE\(0 5/);
  assert.match(netlist, /R1 vin n1 10/);
  assert.match(netlist, /tran 0\.0001 0\.02/);
  assert.match(netlist, /wrdata results\.dat/);
});

test("rejects disconnected nodes and duplicate refs", () => {
  assert.throws(() => normalizeCircuit({
    components: [
      { ref: "V1", kind: "V", n1: "vin", n2: "0", value: 5 },
      { ref: "R1", kind: "R", n1: "floating", n2: "other", value: 10 },
    ],
  }), /not connected to ground/);
  assert.throws(() => normalizeCircuit({
    components: [
      { ref: "V1", kind: "V", n1: "vin", n2: "0", value: 5 },
      { ref: "V1", kind: "V", n1: "n1", n2: "0", value: 2 },
    ],
  }), /duplicate component/);
});

test("parses wrdata columns into normalized signal series", () => {
  const signals = parseWrdata("time v(out) i(V1)\n0 0 0\n0.1 2.5 -0.25\n");
  assert.equal(signals.length, 2);
  assert.equal(signals[0].label, "Voltage out");
  assert.equal(signals[0].unit, "V");
  assert.deepEqual(signals[1].values, [0, -0.25]);
});

const ngspiceAvailable = spawnSync("ngspice", ["--version"], { stdio: "ignore" }).status === 0;
test("ngspice integration produces transient samples", { skip: !ngspiceAvailable }, async () => {
  const tempRoot = await fs.mkdtemp(path.join(os.tmpdir(), "crimson-spice-test-"));
  try {
    const result = await runNgspiceCircuit(defaultCircuit, { tempRoot });
    assert.equal(result.ok, true);
    assert.ok(result.signals.length >= 2);
    assert.ok(result.signals[0].time.length > 2);
    assert.ok(result.signals[0].values.some(value => Math.abs(value) > 1e-6));
  } finally {
    await fs.rm(tempRoot, { recursive: true, force: true });
  }
});
