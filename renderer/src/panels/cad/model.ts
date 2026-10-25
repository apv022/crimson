export type CadVector3 = [number, number, number];

type CadPartBase = {
  id: string;
  name: string;
  position: CadVector3;
  rotation: CadVector3;
};

export type CadBox = CadPartBase & {
  kind: "box";
  dimensions: { width: number; depth: number; height: number };
};

export type CadCylinder = CadPartBase & {
  kind: "cylinder";
  dimensions: { diameter: number; height: number };
};

export type CadPart = CadBox | CadCylinder;
export type CadModel = { schemaVersion: 1; units: "mm"; parts: CadPart[] };

export const MAX_CAD_PARTS = 100;
export const MIN_DIMENSION_MM = 0.1;
export const MAX_DIMENSION_MM = 100_000;
const MAX_POSITION_MM = 1_000_000;

export function emptyCadModel(): CadModel {
  return { schemaVersion: 1, units: "mm", parts: [] };
}

export function nextPartId(kind: CadPart["kind"], parts: CadPart[]): string {
  const prefix = kind === "box" ? "box" : "cylinder";
  let number = 1;
  while (parts.some(part => part.id === `${prefix}-${number}`)) number += 1;
  return `${prefix}-${number}`;
}

export function createCadPart(kind: CadPart["kind"], parts: CadPart[]): CadPart {
  const id = nextPartId(kind, parts);
  const partNumber = parts.length + 1;
  const common = {
    id,
    name: `${kind === "box" ? "Box" : "Cylinder"} ${partNumber}`,
    position: [((parts.length % 4) - 1.5) * 30, 0, 0] as CadVector3,
    rotation: [0, 0, 0] as CadVector3,
  };
  return kind === "box"
    ? { ...common, kind, dimensions: { width: 20, depth: 20, height: 20 } }
    : { ...common, kind, dimensions: { diameter: 20, height: 20 } };
}

export function serializeCadModel(model: CadModel): string {
  const result = validateCadModel(model);
  if (!result.model) throw new Error(result.errors.join(" "));
  return JSON.stringify(result.model, null, 2);
}

export function parseCadModel(text: string): { model?: CadModel; errors: string[] } {
  try {
    return validateCadModel(JSON.parse(text) as unknown);
  } catch (error) {
    return { errors: [`Invalid JSON: ${error instanceof Error ? error.message : String(error)}`] };
  }
}

export function validateCadModel(input: unknown): { model?: CadModel; errors: string[] } {
  const errors: string[] = [];
  if (!isRecord(input)) return { errors: ["Model must be a JSON object."] };
  if (input.schemaVersion !== 1) errors.push("Unsupported CAD model schema version.");
  if (input.units !== "mm") errors.push("Model units must be millimetres (mm).");
  if (!Array.isArray(input.parts)) errors.push("Parts must be an array.");
  if (!Array.isArray(input.parts)) return { errors };
  if (input.parts.length > MAX_CAD_PARTS) errors.push(`A model may contain at most ${MAX_CAD_PARTS} parts.`);

  const parts: CadPart[] = [];
  const ids = new Set<string>();
  input.parts.forEach((candidate: unknown, index: number) => {
    const candidateId = isRecord(candidate) && typeof candidate.id === "string" ? candidate.id : "";
    if (candidateId && /^[a-z0-9][a-z0-9_-]{0,63}$/i.test(candidateId)) {
      if (ids.has(candidateId)) errors.push(`Part ${index + 1} has duplicate id "${candidateId}".`);
      ids.add(candidateId);
    }
    const partErrors = validatePart(candidate, index);
    errors.push(...partErrors.errors);
    if (!partErrors.part) return;
    parts.push(partErrors.part);
  });

  if (errors.length > 0) return { errors };
  return { model: { schemaVersion: 1, units: "mm", parts }, errors: [] };
}

function validatePart(input: unknown, index: number): { part?: CadPart; errors: string[] } {
  const errors: string[] = [];
  const label = `Part ${index + 1}`;
  if (!isRecord(input)) return { errors: [`${label} must be an object.`] };
  if (typeof input.id !== "string" || !/^[a-z0-9][a-z0-9_-]{0,63}$/i.test(input.id)) errors.push(`${label} has an invalid id.`);
  if (typeof input.name !== "string" || input.name.trim().length === 0 || input.name.length > 80) errors.push(`${label} name must contain 1–80 characters.`);
  if (input.kind !== "box" && input.kind !== "cylinder") errors.push(`${label} has an unsupported primitive kind.`);
  const position = readVector(input.position, `${label} position`, errors, MAX_POSITION_MM);
  const rotation = readVector(input.rotation, `${label} rotation`, errors, Number.MAX_SAFE_INTEGER);
  if (!isRecord(input.dimensions)) {
    errors.push(`${label} dimensions must be an object.`);
    return { errors };
  }

  let dimensions: CadBox["dimensions"] | CadCylinder["dimensions"] | undefined;
  if (input.kind === "box") {
    const width = readDimension(input.dimensions.width, `${label} width`, errors);
    const depth = readDimension(input.dimensions.depth, `${label} depth`, errors);
    const height = readDimension(input.dimensions.height, `${label} height`, errors);
    if (width !== undefined && depth !== undefined && height !== undefined) dimensions = { width, depth, height };
  } else if (input.kind === "cylinder") {
    const diameter = readDimension(input.dimensions.diameter, `${label} diameter`, errors);
    const height = readDimension(input.dimensions.height, `${label} height`, errors);
    if (diameter !== undefined && height !== undefined) dimensions = { diameter, height };
  }

  if (errors.length > 0 || !position || !rotation || !dimensions || (input.kind !== "box" && input.kind !== "cylinder")) return { errors };
  const common = { id: input.id as string, name: (input.name as string).trim(), position, rotation };
  return {
    part: input.kind === "box"
      ? { ...common, kind: "box", dimensions: dimensions as CadBox["dimensions"] }
      : { ...common, kind: "cylinder", dimensions: dimensions as CadCylinder["dimensions"] },
    errors,
  };
}

function readDimension(value: unknown, label: string, errors: string[]): number | undefined {
  if (typeof value !== "number" || !Number.isFinite(value) || value < MIN_DIMENSION_MM || value > MAX_DIMENSION_MM) {
    errors.push(`${label} must be a finite value from ${MIN_DIMENSION_MM} to ${MAX_DIMENSION_MM} mm.`);
    return undefined;
  }
  return value;
}

function readVector(value: unknown, label: string, errors: string[], absoluteLimit: number): CadVector3 | undefined {
  if (!Array.isArray(value) || value.length !== 3 || !value.every(item => typeof item === "number" && Number.isFinite(item) && Math.abs(item) <= absoluteLimit)) {
    errors.push(`${label} must contain three finite values${absoluteLimit === MAX_POSITION_MM ? ` within ±${MAX_POSITION_MM} mm` : ""}.`);
    return undefined;
  }
  return [value[0], value[1], value[2]];
}

function isRecord(value: unknown): value is Record<string, any> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
