export type CircuitKind = "R" | "L" | "C" | "V";

export type CircuitPart = {
  ref: string;
  kind: CircuitKind;
  n1: string;
  n2: string;
  value: number;
  sourceMode?: "dc" | "step";
};

export type CircuitDesign = {
  components: CircuitPart[];
  duration: number;
  timeStep: number;
};

export const DEFAULT_CIRCUIT: CircuitDesign = {
  duration: 0.02,
  timeStep: 0.0001,
  components: [
    { ref: "V1", kind: "V", n1: "vin", n2: "0", value: 5, sourceMode: "step" },
    { ref: "R1", kind: "R", n1: "vin", n2: "n1", value: 10 },
    { ref: "L1", kind: "L", n1: "n1", n2: "n2", value: 0.1 },
    { ref: "C1", kind: "C", n1: "n2", n2: "0", value: 0.001 },
  ],
};

const SUFFIXES: Record<string, number> = {
  t: 1e12, g: 1e9, meg: 1e6, k: 1e3, m: 1e-3,
  u: 1e-6, n: 1e-9, p: 1e-12, f: 1e-15,
};

/** Parse SPICE scalar suffixes (e.g. 10k, 4.7u, 2meg) into SI numbers. */
export function parseSpiceNumber(source: string): number {
  const match = /^([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?)(meg|[tgkmunpf])?[a-z]*$/i.exec(source.trim());
  if (!match) throw new Error(`Unsupported SPICE number: ${source}`);
  const value = Number(match[1]);
  const suffix = (match[2] || "").toLowerCase();
  const result = value * (SUFFIXES[suffix] || 1);
  if (!Number.isFinite(result)) throw new Error(`SPICE number is not finite: ${source}`);
  return result;
}

function normalizeJsonDesign(raw: Record<string, unknown>): CircuitDesign {
  if (!Array.isArray(raw.components)) throw new Error("Circuit JSON needs a components array");
  const components = raw.components.map((entry, index) => {
    if (!entry || typeof entry !== "object") throw new Error(`Component ${index + 1} is malformed`);
    const part = entry as Record<string, unknown>;
    const kind = String(part.kind ?? "").toUpperCase() as CircuitKind;
    if (!["R", "L", "C", "V"].includes(kind)) throw new Error(`Component ${index + 1} has unsupported kind`);
    return {
      ref: String(part.ref ?? `${kind}${index + 1}`),
      kind,
      n1: String(part.n1 ?? ""),
      n2: String(part.n2 ?? ""),
      value: Number(part.value),
      ...(kind === "V" ? { sourceMode: part.sourceMode === "dc" ? "dc" as const : "step" as const } : {}),
    };
  });
  return {
    components,
    duration: Number(raw.duration ?? DEFAULT_CIRCUIT.duration),
    timeStep: Number(raw.timeStep ?? DEFAULT_CIRCUIT.timeStep),
  };
}

/** Import the supported R/L/C/V subset from native JSON or a simple .cir netlist. */
export function importCircuitText(text: string, filename: string): CircuitDesign {
  if (filename.toLowerCase().endsWith(".json") || text.trimStart().startsWith("{")) {
    return normalizeJsonDesign(JSON.parse(text) as Record<string, unknown>);
  }

  const components: CircuitPart[] = [];
  let duration = DEFAULT_CIRCUIT.duration;
  let timeStep = DEFAULT_CIRCUIT.timeStep;
  let sawNetlistContent = false;
  let insideControl = false;
  for (const [index, rawLine] of text.split(/\r?\n/).entries()) {
    const line = rawLine.trim();
    if (!line || line.startsWith("*") || line.startsWith("$") || line.startsWith(";")) continue;
    const fields = line.split(/\s+/);
    if (/^\.control\b/i.test(line)) { insideControl = true; continue; }
    if (/^\.endc\b/i.test(line)) { insideControl = false; continue; }
    if (/^(?:\.tran|tran)$/i.test(fields[0])) {
      if (fields.length < 3) throw new Error(`Line ${index + 1}: .tran needs a step and stop time`);
      timeStep = parseSpiceNumber(fields[1]);
      duration = parseSpiceNumber(fields[2]);
      sawNetlistContent = true;
      continue;
    }
    if (insideControl) continue;
    if (line.startsWith(".")) continue;

    const ref = fields[0].toUpperCase();
    const kind = ref[0] as CircuitKind;
    if (!["R", "L", "C", "V"].includes(kind) || fields.length < 4) {
      if (!sawNetlistContent && !/^[A-Z]+\d/i.test(fields[0])) { sawNetlistContent = true; continue; }
      throw new Error(`Line ${index + 1}: only two-terminal R/L/C/V elements are supported`);
    }
    sawNetlistContent = true;
    const sourceText = fields.slice(3).join(" ");
    let value: number;
    let sourceMode: "dc" | "step" | undefined;
    if (kind === "V") {
      const dc = /\bDC\s+([^\s]+)/i.exec(sourceText);
      const pulse = /\bPULSE\s*\(\s*[^\s()]+\s+([^\s()]+)/i.exec(sourceText);
      if (dc) { value = parseSpiceNumber(dc[1]); sourceMode = "dc"; }
      else if (pulse) { value = parseSpiceNumber(pulse[1]); sourceMode = "step"; }
      else { value = parseSpiceNumber(fields[3]); sourceMode = "dc"; }
    } else {
      value = parseSpiceNumber(fields[3]);
    }
    components.push({
      ref,
      kind,
      n1: fields[1],
      n2: fields[2],
      value,
      ...(kind === "V" ? { sourceMode } : {}),
    });
  }

  if (components.length < 2) throw new Error("No supported R/L/C/V components were found in the netlist");
  return { components, duration, timeStep };
}
