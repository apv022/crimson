---
name: cad
description: Build, assemble, check and convert mechanical parts in Crimson with FreeCAD and OpenSCAD. Use it to make a parametric bracket or a part from boxes, cylinders, tubes, spheres and cones, to export STEP, STL or glTF, to measure the volume, mass, inertia, holes and fillets of a STEP or STL file, to check an assembly for overlaps and clearance, or to render a .scad program.
---

# CAD

All lengths are mm, densities kg/m³. Values may carry units, as in `"2 in"`.
A bare number is in the unit the capability shows.

| Operation | Use it for | Needs |
| --- | --- | --- |
| `cad.bracket` | L bracket with fillet and two rows of holes | FreeCAD |
| `cad.part` | One part from added, cut and intersected primitives | FreeCAD |
| `cad.assembly` | Placed parts: mass properties, overlaps, clearance | FreeCAD |
| `cad.measure` | Measure a STEP file, convert it to STL and glTF | FreeCAD |
| `cad.measure_mesh` | Measure an STL file | nothing |
| `cad.openscad` | Render a .scad program (needs approval) | OpenSCAD |

`crimson capabilities cad.part` prints every parameter.

## Commands

```sh
crimson do run --project P --operation cad.part --wait 55 --params '{
  "features": [
    {"kind": "box", "width": 40, "depth": 30, "height": 10},
    {"operation": "cut", "kind": "cylinder", "diameter": 12, "height": 20}],
  "fillet_radius": 4}'
```

The same as the action `run` (over MCP, or as the body of
`POST api/v1/actions/run`):

```json
{"project": "P", "operation": "cad.part", "wait": 55, "params": {"features": [{"kind": "sphere", "diameter": 10}]}}
```

Placing: `anchor` is the point of a primitive that goes to `position`:
`center` (default), `base` (middle of the bottom) or `corner` (lowest x, y, z).
`rotation` turns about the fixed x, then y, then z axis, around the anchor.
Cut through a part with a cutter that sticks out at both ends.

To pass a part on, read it with the `artifact` action from the run
(`part.step`, `bracket.step`, `assembly.step`, `converted.stl`) and write it
into the project, for example `models/part.step`. Then `cad.measure`,
`cad.assembly` (`"kind": "step"`) or `fem.static` can use it.

## Dimension checks

Use metrics in a study's `checks`; they are measured on the finished solid, not
copied from the parameters: `size_x`, `volume`, `mass`, `holes`,
`hole_diameter_min`, `hole_pitch_min`, `fillet_radius_min`,
`edge_distance_ratio` (bracket), `interferences`, `clearance_min` (assembly).

## Test cases

| Run | Expect |
| --- | --- |
| `cad.bracket` with defaults | volume 25952.04 mm³, mass 0.203724 kg, 4 holes |
| the `cad.part` above | volume 10731.68 mm³, 1 hole |
| two 10 mm cubes at x = 0 and 8 | 1 interference of 200 mm³ |
| `examples/bracket`, all studies | every check passes |

## Invariants

- `volume_error` of the bracket compares the solid with a hand formula and the
  run fails above 1e-6.
- `valid` must be 1. If it is not, do not trust the volume.
- An STL is measured only when `watertight` is 1.
- The mass, centre of mass and inertia measured here go into the `<inertial>` of a
  robot model; see the skill `robotics-simulation`.

## Limits

No sketches, constraints, threads, sheet-metal bends, drawings or motion. No
.FCStd files: opening one can run code. Assemblies are parts at fixed places.
STL holds no unit, so give `unit` when it is not mm. A curved STL measures
slightly small.

## When it fails

- "does not fit these edges": the fillet radius is too large for the part.
- "nothing is left": a cut or intersect removed everything; check positions.
- "holds surfaces but no closed solid": the STEP file has only faces. Export it
  as a solid from the source program.
- "FreeCAD is not available": see `crimson doctor` for how to install it.
- OpenSCAD errors come back as diagnostics with the line number.
