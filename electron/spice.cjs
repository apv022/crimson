const { spawn } = require("node:child_process");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");

/** Validate and canonicalize the supported two-terminal R/L/C/V graph. */
function normalizeCircuit(input) {
  if (!input || !Array.isArray(input.components) || input.components.length < 2 || input.components.length > 100) {
    throw new Error("Circuit must contain 2-100 supported components");
  }
  const duration = Number(input.duration ?? 0.02);
  const timeStep = Number(input.timeStep ?? 0.0001);
  if (!Number.isFinite(duration) || duration <= 0 || !Number.isFinite(timeStep) || timeStep <= 0 || duration / timeStep > 100000) {
    throw new Error("Transient duration/time step must be positive and at most 100,000 steps");
  }

  const refs = new Set();
  const components = input.components.map((raw, index) => {
    const kind = String(raw.kind ?? "").toUpperCase();
    if (!["R", "L", "C", "V"].includes(kind)) throw new Error(`Component ${index + 1}: only R, L, C, and V are supported`);
    const ref = String(raw.ref ?? `${kind}${index + 1}`).toUpperCase();
    if (!new RegExp(`^${kind}[A-Z0-9_]+$`).test(ref) || refs.has(ref)) throw new Error(`Invalid or duplicate component reference: ${ref}`);
    refs.add(ref);
    const normalizeNode = value => {
      const node = String(value ?? "").trim().toLowerCase();
      if (node === "gnd" || node === "ground") return "0";
      if (node !== "0" && !/^[a-z_][a-z0-9_]*$/.test(node)) throw new Error(`${ref}: invalid node name "${node}"`);
      return node;
    };
    const n1 = normalizeNode(raw.n1);
    const n2 = normalizeNode(raw.n2);
    const value = Number(raw.value);
    if (n1 === n2) throw new Error(`${ref}: its two terminals cannot use the same node`);
    if (!Number.isFinite(value) || (kind !== "V" && value <= 0)) throw new Error(`${ref}: value must be finite${kind === "V" ? "" : " and positive"}`);
    const sourceMode = kind === "V" && raw.sourceMode === "dc" ? "dc" : "step";
    return { ref, kind, n1, n2, value, ...(kind === "V" ? { sourceMode } : {}) };
  });

  if (!components.some(component => component.kind === "V")) throw new Error("Circuit needs at least one independent voltage source");
  const parent = new Map();
  const find = node => {
    if (!parent.has(node)) parent.set(node, node);
    if (parent.get(node) !== node) parent.set(node, find(parent.get(node)));
    return parent.get(node);
  };
  for (const component of components) {
    find(component.n1);
    find(component.n2);
  }
  for (const component of components) parent.set(find(component.n1), find(component.n2));
  if (!parent.has("0")) throw new Error("Circuit must include ground node 0");
  const ground = find("0");
  for (const node of parent.keys()) if (find(node) !== ground) throw new Error(`Node ${node} is not connected to ground`);
  return { components, duration, timeStep };
}

/** Generate a batch-mode transient netlist and ASCII wrdata output command. */
function buildCircuitNetlist(input, outputFile = "results.dat") {
  const circuit = normalizeCircuit(input);
  const nodes = [...new Set(circuit.components.flatMap(component => [component.n1, component.n2]))]
    .filter(node => node !== "0").sort();
  const voltageSources = circuit.components.filter(component => component.kind === "V");
  const vectors = [
    ...nodes.map(node => `v(${node})`),
    ...voltageSources.map(source => `i(${source.ref})`),
  ];
  const lines = ["* Crimson generated SPICE netlist", "* Supported devices: independent V, R, L, C"];
  for (const component of circuit.components) {
    const value = Number(component.value.toPrecision(12)).toString();
    if (component.kind === "V") {
      const source = component.sourceMode === "dc"
        ? `DC ${value}`
        : `PULSE(0 ${value} 0 1n 1n ${circuit.duration} ${circuit.duration * 2})`;
      lines.push(`${component.ref} ${component.n1} ${component.n2} ${source}`);
    } else {
      lines.push(`${component.ref} ${component.n1} ${component.n2} ${value}`);
    }
  }
  lines.push(
    ".control",
    "set wr_singlescale",
    "set wr_vecnames",
    `tran ${circuit.timeStep} ${circuit.duration}`,
    `wrdata ${outputFile} ${vectors.join(" ")}`,
    ".endc",
    ".end",
  );
  return { ...circuit, netlist: `${lines.join("\n")}\n`, nodes, vectors };
}

/** Convert ngspice's wrdata table into normalized renderer SignalSeries objects. */
function parseWrdata(text) {
  const rows = text.trim().split(/\r?\n/).filter(Boolean);
  if (rows.length < 2) throw new Error("ngspice produced no transient samples");
  const header = rows[0].trim().split(/\s+/);
  if (header[0].toLowerCase() !== "time") throw new Error(`Unexpected ngspice data header: ${rows[0]}`);
  const time = [];
  const columns = header.slice(1).map(name => ({ name, values: [] }));
  for (const row of rows.slice(1)) {
    const values = row.trim().split(/\s+/).map(Number);
    if (values.length !== header.length || values.some(value => !Number.isFinite(value))) continue;
    time.push(values[0]);
    columns.forEach((column, index) => column.values.push(values[index + 1]));
  }
  if (!time.length) throw new Error("ngspice output contained no valid numeric rows");
  return columns.map(column => {
    const voltage = /^v\((.+)\)$/i.exec(column.name);
    const current = /^i\((.+)\)$/i.exec(column.name);
    return {
      label: voltage ? `Voltage ${voltage[1]}` : current ? `Current ${current[1]}` : column.name,
      unit: voltage ? "V" : current ? "A" : "",
      time,
      values: column.values,
    };
  });
}

/** Spawn a simulator without a shell, cap collected logs, and enforce a timeout. */
function runChild(command, args, options, timeoutMs = 30000) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, options);
    let stdout = "";
    let stderr = "";
    let timedOut = false;
    const timeout = setTimeout(() => { timedOut = true; child.kill("SIGKILL"); }, timeoutMs);
    child.stdout.setEncoding("utf8").on("data", chunk => { stdout = (stdout + chunk).slice(-1_000_000); });
    child.stderr.setEncoding("utf8").on("data", chunk => { stderr = (stderr + chunk).slice(-1_000_000); });
    child.on("error", error => { clearTimeout(timeout); reject(error); });
    child.on("close", code => {
      clearTimeout(timeout);
      if (timedOut) return reject(new Error(`ngspice timed out after ${timeoutMs / 1000}s`));
      if (code !== 0) return reject(new Error(stderr || stdout || `ngspice exited with code ${code}`));
      resolve({ stdout, stderr });
    });
  });
}

/** Run one transient simulation in a disposable, app-owned temporary directory. */
async function runNgspiceCircuit(input, options = {}) {
  const circuit = buildCircuitNetlist(input);
  const tempRoot = options.tempRoot || process.env.CRIMSON_TMPDIR || "/tmp/opencode";
  await fs.mkdir(tempRoot, { recursive: true });
  const tempDir = await fs.mkdtemp(path.join(tempRoot, "crimson-ngspice-"));
  try {
    await fs.writeFile(path.join(tempDir, "circuit.cir"), circuit.netlist, "utf8");
    await runChild(options.ngspicePath || process.env.NGSPICE_PATH || "ngspice", ["-b", "circuit.cir"], {
      cwd: tempDir,
      stdio: ["ignore", "pipe", "pipe"],
    }, options.timeoutMs || 30000);
    const signals = parseWrdata(await fs.readFile(path.join(tempDir, "results.dat"), "utf8"));
    return {
      ok: true,
      tool_id: "circuit",
      title: "ngspice transient",
      metadata: {
        solver: "ngspice",
        analysis: "transient",
        duration_s: circuit.duration,
        time_step_s: circuit.timeStep,
        components: circuit.components,
        netlist: circuit.netlist,
      },
      signals,
    };
  } finally {
    await fs.rm(tempDir, { recursive: true, force: true });
  }
}

module.exports = { normalizeCircuit, buildCircuitNetlist, parseWrdata, runNgspiceCircuit };
