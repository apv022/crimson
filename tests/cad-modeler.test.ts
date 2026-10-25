import { describe, expect, it } from "vitest";
import { cadModelToStl, cadPartTriangles, buildCadSolid } from "../renderer/src/panels/cad/geometry";
import { emptyCadModel, parseCadModel, serializeCadModel, validateCadModel, type CadBox, type CadCylinder } from "../renderer/src/panels/cad/model";
import { geometries } from "@jscad/modeling";

const box: CadBox = {
  id: "box-1", name: "Mounting block", kind: "box",
  dimensions: { width: 12, depth: 8, height: 6 }, position: [10, -3, 4], rotation: [0, 0, 0],
};
const cylinder: CadCylinder = {
  id: "cylinder-1", name: "Pin", kind: "cylinder",
  dimensions: { diameter: 10, height: 14 }, position: [0, 0, 0], rotation: [0, 0, 0],
};

describe("CAD model data", () => {
  it("round-trips explicit mm units, primitive dimensions and transforms as JSON", () => {
    const model = { ...emptyCadModel(), parts: [box, cylinder] };
    const result = parseCadModel(serializeCadModel(model));

    expect(result.errors).toEqual([]);
    expect(result.model).toEqual(model);
    expect(JSON.parse(serializeCadModel(model)).units).toBe("mm");
  });

  it("rejects unsupported versions, duplicate identities, and invalid dimensions", () => {
    const model = { ...emptyCadModel(), parts: [box, { ...cylinder, id: box.id, dimensions: { ...cylinder.dimensions, diameter: 0 } }] };
    const result = validateCadModel(model);

    expect(result.model).toBeUndefined();
    expect(result.errors.join(" ")).toContain("duplicate id");
    expect(result.errors.join(" ")).toContain("diameter must be a finite value");
    expect(validateCadModel({ ...emptyCadModel(), schemaVersion: 9 }).errors).toContain("Unsupported CAD model schema version.");
  });

  it("rejects malformed JSON and dimensions outside the supported millimetre range", () => {
    expect(parseCadModel("{").errors[0]).toContain("Invalid JSON");
    expect(validateCadModel({ ...emptyCadModel(), parts: [{ ...box, dimensions: { ...box.dimensions, width: Number.NaN } }] }).errors[0]).toContain("width must be a finite value");
    expect(validateCadModel({ ...emptyCadModel(), parts: [{ ...box, dimensions: { ...box.dimensions, depth: 100_001 } }] }).errors[0]).toContain("depth must be a finite value");
  });
});

describe("JSCAD primitive geometry", () => {
  it("builds a box whose measured CSG bounds match its exact dimensions and position", () => {
    const vertices = geometries.geom3.toPolygons(buildCadSolid(box)).flatMap(polygon => polygon.vertices);
    const bounds = [0, 1, 2].map(axis => [
      Math.min(...vertices.map(vertex => vertex[axis])),
      Math.max(...vertices.map(vertex => vertex[axis])),
    ]);

    expect(bounds).toEqual([[4, 16], [-7, 1], [1, 7]]);
    expect(cadPartTriangles(box)).toHaveLength(12);
    expect(signedVolume(cadPartTriangles(box))).toBeCloseTo(12 * 8 * 6, 5);
  });

  it("builds an actual cylinder solid and exports triangulated STL facets", () => {
    const cylinderModel = { ...emptyCadModel(), parts: [cylinder] };
    const solidVertices = geometries.geom3.toPolygons(buildCadSolid(cylinder)).flatMap(polygon => polygon.vertices);
    const verticalBounds = [Math.min(...solidVertices.map(vertex => vertex[2])), Math.max(...solidVertices.map(vertex => vertex[2]))];
    const stl = cadModelToStl(cylinderModel);

    expect(verticalBounds).toEqual([-7, 7]);
    expect(cadPartTriangles(cylinder).length).toBeGreaterThan(90);
    expect(stl.startsWith("solid crimson_cad\n")).toBe(true);
    expect((stl.match(/facet normal/g) ?? []).length).toBe(cadPartTriangles(cylinder).length);
    expect(stl.endsWith("endsolid crimson_cad\n")).toBe(true);
  });
});

function signedVolume(triangles: ReturnType<typeof cadPartTriangles>): number {
  return triangles.reduce((volume, [ax, ay, az, bx, by, bz, cx, cy, cz]) => {
    return volume + (ax * (by * cz - bz * cy) + ay * (bz * cx - bx * cz) + az * (bx * cy - by * cx)) / 6;
  }, 0);
}
