export type PlanningBox = { id: number; x: number; y: number; note: string };
export type PlanningLink = { from: number; to: number };
export type PlanningDesign = { name: string; boxes: PlanningBox[]; links: PlanningLink[] };

const DESIGN_NAME = /^[A-Za-z0-9_-]{1,64}$/;

export function validateDesign(raw: unknown, fileName: string): { design?: PlanningDesign; errors: string[] } {
  const errors: string[] = [];
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return { errors: ["top level must be a JSON object"] };
  }

  const value = raw as Record<string, unknown>;
  const base = fileName.replace(/\.json$/i, "");
  const name = value.name ?? base;
  if (typeof name !== "string" || !DESIGN_NAME.test(name)) errors.push("name must use letters, digits, - and _ (max 64)");
  if (name !== base) errors.push(`name "${String(name)}" must match file name "${base}"`);
  if (!Array.isArray(value.boxes)) errors.push("boxes must be an array");
  const rawBoxes = Array.isArray(value.boxes) ? value.boxes : [];
  if (rawBoxes.length > 200) errors.push("max 200 boxes");

  const ids = new Set<number>();
  const boxes: PlanningBox[] = [];
  rawBoxes.forEach((candidate, index) => {
    if (!candidate || typeof candidate !== "object" || Array.isArray(candidate)) {
      errors.push(`box ${index}: not an object`);
      return;
    }
    const box = candidate as Record<string, unknown>;
    if (!Number.isInteger(box.id) || (box.id as number) < 1) {
      errors.push(`box ${index}: id must be an integer of 1 or more`);
      return;
    }
    const id = box.id as number;
    if (ids.has(id)) {
      errors.push(`duplicate box id ${id}`);
      return;
    }
    ids.add(id);
    for (const key of ["x", "y"] as const) {
      if (!Number.isInteger(box[key]) || (box[key] as number) < 0 || (box[key] as number) > 4000) {
        errors.push(`box ${id}: ${key} must be an integer from 0 to 4000`);
      }
    }
    const note = box.note ?? "";
    if (typeof note !== "string" || note.length > 2000) {
      errors.push(`box ${id}: note must be text, max 2000 characters`);
    }
    boxes.push({ id, x: box.x as number, y: box.y as number, note: typeof note === "string" ? note : "" });
  });

  const rawLinks = value.links ?? [];
  if (!Array.isArray(rawLinks)) errors.push("links must be an array");
  const links: PlanningLink[] = [];
  (Array.isArray(rawLinks) ? rawLinks : []).forEach((candidate, index) => {
    if (!candidate || typeof candidate !== "object" || Array.isArray(candidate)) {
      errors.push(`link ${index}: not an object`);
      return;
    }
    const link = candidate as Record<string, unknown>;
    if (!ids.has(link.from as number) || !ids.has(link.to as number)) {
      errors.push(`link ${index}: from and to must be ids of existing boxes`);
      return;
    }
    if (link.from === link.to) {
      errors.push(`link ${index}: from and to must differ`);
      return;
    }
    links.push({ from: link.from as number, to: link.to as number });
  });

  if (errors.length) return { errors };
  return { errors, design: { name: name as string, boxes, links } };
}

export function safeDesignName(name: string): boolean {
  return DESIGN_NAME.test(name);
}

export function nextBoxId(boxes: PlanningBox[]): number {
  return boxes.reduce((max, box) => Math.max(max, box.id), 0) + 1;
}
