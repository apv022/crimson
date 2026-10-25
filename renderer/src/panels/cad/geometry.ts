import { geometries, primitives, transforms } from "@jscad/modeling";
import type { CadModel, CadPart } from "./model";

export type CadTriangle = [number, number, number, number, number, number, number, number, number];

/** Build a real JSCAD CSG solid from the editable primitive dimensions and transform. */
export function buildCadSolid(part: CadPart) {
  const primitive = part.kind === "box"
    ? primitives.cuboid({ size: [part.dimensions.width, part.dimensions.depth, part.dimensions.height] })
    : primitives.cylinder({ radius: part.dimensions.diameter / 2, height: part.dimensions.height, segments: 48 });
  const rotated = transforms.rotate(part.rotation.map(degrees => degrees * Math.PI / 180) as [number, number, number], primitive);
  return transforms.translate(part.position, rotated);
}

/** Triangulate the kernel's planar faces. CAD uses Z-up; the Three.js viewport uses Y-up. */
export function cadPartTriangles(part: CadPart, swapUpAxis = false): CadTriangle[] {
  const polygons = geometries.geom3.toPolygons(buildCadSolid(part));
  const triangles: CadTriangle[] = [];
  for (const polygon of polygons) {
    const [first, ...rest] = polygon.vertices;
    if (!first || rest.length < 2) continue;
    for (let index = 0; index < rest.length - 1; index += 1) {
      const second = rest[index];
      const third = rest[index + 1];
      const vertices = swapUpAxis
        ? [toViewport(first), toViewport(third), toViewport(second)]
        : [first, second, third];
      triangles.push([
        vertices[0][0], vertices[0][1], vertices[0][2],
        vertices[1][0], vertices[1][1], vertices[1][2],
        vertices[2][0], vertices[2][1], vertices[2][2],
      ]);
    }
  }
  return triangles;
}

export function cadModelToStl(model: CadModel): string {
  const lines = ["solid crimson_cad"];
  for (const part of model.parts) {
    for (const [ax, ay, az, bx, by, bz, cx, cy, cz] of cadPartTriangles(part)) {
      const ux = bx - ax; const uy = by - ay; const uz = bz - az;
      const vx = cx - ax; const vy = cy - ay; const vz = cz - az;
      const nx = uy * vz - uz * vy;
      const ny = uz * vx - ux * vz;
      const nz = ux * vy - uy * vx;
      const length = Math.hypot(nx, ny, nz) || 1;
      lines.push(`  facet normal ${nx / length} ${ny / length} ${nz / length}`, "    outer loop",
        `      vertex ${ax} ${ay} ${az}`, `      vertex ${bx} ${by} ${bz}`, `      vertex ${cx} ${cy} ${cz}`,
        "    endloop", "  endfacet");
    }
  }
  lines.push("endsolid crimson_cad");
  return `${lines.join("\n")}\n`;
}

function toViewport(vertex: [number, number, number]): [number, number, number] {
  // Swap Y/Z and reverse triangle winding because the axis swap is a reflection.
  return [vertex[0], vertex[2], vertex[1]];
}
