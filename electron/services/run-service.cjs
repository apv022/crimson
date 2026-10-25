const path = require("node:path");
const fs = require("node:fs/promises");
const { randomUUID } = require("node:crypto");
const { normalizeCircuit, buildCircuitNetlist, runNgspiceCircuit } = require("../spice.cjs");
const { runMechanicsSolver } = require("./mechanics-solver.cjs");

function createRunService({ getProjectRoot, getMainWindow, dialog }) {
  async function persistRun(result) {
    result.run_id = `${Date.now()}-${randomUUID().slice(0, 8)}`;
    const runDirectory = path.join(getProjectRoot(), "runs", result.run_id);
    await fs.mkdir(runDirectory, { recursive: false });
    await fs.writeFile(path.join(runDirectory, "run.json"), `${JSON.stringify(result, null, 2)}\n`, "utf8");
    return result;
  }

  async function run(request) {
    if (!request || !["physics2d", "mechanics", "circuit", "experiment"].includes(request.tool)) {
      throw new Error("Unknown simulation tool");
    }
    let result;
    if (request.tool === "circuit") result = await runNgspiceCircuit(request.params || {});
    else result = await runMechanicsSolver(request, { getProjectRoot });
    return persistRun(result);
  }

  async function saveCircuitFile(request) {
    const circuit = normalizeCircuit(request);
    const format = request.format === "spice" ? "spice" : "json";
    const extension = format === "spice" ? ".cir" : ".crimson-circuit.json";
    const suggested = path.join(getProjectRoot(), "circuits", `untitled${extension}`);
    const { canceled, filePath } = await dialog.showSaveDialog(getMainWindow(), {
      defaultPath: suggested,
      filters: format === "spice"
        ? [{ name: "SPICE netlist", extensions: ["cir", "sp", "spice"] }]
        : [{ name: "Crimson circuit", extensions: ["json"] }],
    });
    if (canceled || !filePath) return null;
    const content = format === "spice"
      ? buildCircuitNetlist(circuit).netlist
      : `${JSON.stringify({ version: 1, components: circuit.components, duration: circuit.duration, timeStep: circuit.timeStep }, null, 2)}\n`;
    await fs.writeFile(filePath, content, "utf8");
    return filePath;
  }

  return { run, saveCircuitFile };
}

module.exports = { createRunService };
