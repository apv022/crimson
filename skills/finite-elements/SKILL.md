---
name: finite-elements
description: Find stress, deflection and steady temperature in solid parts in Crimson with Gmsh and CalculiX. Use it for beams, tubes, brackets and STEP parts under forces, pressure or gravity, for heat conduction with fixed temperatures, heat input and convection, and for mesh convergence studies and mesh quality.
---

# Finite elements

Units: mm, N, MPa, degC, W. Values may carry units (`"4 kN"`, `"3 bar"`).

| Operation | Use it for | Needs |
| --- | --- | --- |
| `fem.static` | Stress and deflection of a box, cylinder, tube or STEP part | Gmsh, CalculiX |
| `fem.bracket` | FreeCAD bracket to Gmsh to CalculiX in one run | also FreeCAD |
| `fem.thermal` | Steady temperature | Gmsh, CalculiX |
| `fem.mesh` | Mesh only, with quality and a table of faces | Gmsh |
| `fem.gmsh_script` | Mesh a user's .geo file (needs approval: it is code) | Gmsh |

## Commands

```sh
crimson do run --project P --operation fem.static --wait 55 --params '{
  "geometry": {"shape": "box", "length": 100, "width": 10, "height": 10},
  "material": {"name": "steel_s235"},
  "supports": [{"on": "side", "side": "x_min"}],
  "loads": [{"kind": "force", "on": "side", "side": "x_max", "force": [0, 0, "-100 N"]}],
  "mesh": {"size": "2.5 mm"},
  "probes": [{"name": "tip", "point": [100, 5, 5]}]}'
```

The same as the action `run` (over MCP, or as the body of
`POST api/v1/actions/run`):

```json
{"project": "P", "operation": "fem.static", "wait": 55, "params": {"mesh": {"size": "2.5 mm"}, "probes": [{"name": "tip", "point": [100, 5, 5]}]}}
```

## Choosing faces

Supports, loads and thermal conditions pick faces by place, never by number:

- `side`: flat faces at an end of the bounding box (`x_min` ... `z_max`)
- `hole`: round inside faces by `diameter`, optionally only between `from` and `to`
- `box`: every face lying wholly between `from` and `to`
- `face`: the face at `point` (inside it, not on an edge)
- `point`: the nearest node; for supports and single forces only

For an unknown STEP file run `fem.mesh` first; its Faces table lists each
face's kind, diameter, area and centre.

## Doing it right

1. Hold the part so that it cannot move or turn. For symmetry hold one
   direction only: `{"on": "side", "side": "x_min", "x": true, "y": false, "z": false}`.
2. Use element order 2 (the default). Order 1 is far too stiff in bending.
3. Check `balance_error` (below 1e-3) and look at `reaction_x`, `_y`, `_z`.
4. Do not quote `max_von_mises` at a rigid support, point load or sharp inside
   corner: it has no limit as the mesh gets finer. Use a probe or
   `stress_exclusion`, which gives `max_von_mises_away`.
5. Show that the mesh is fine enough: sweep `mesh.size` over three sizes, each
   half the last, with
   `"convergence": {"metric": "strain_energy", "size": "h"}` and check
   `discretization_error`. See `examples/cantilever/studies/mesh-convergence.json`.
6. Compare with a hand formula before trusting a new setup.

## Test cases

| Run | Expect |
| --- | --- |
| the beam above | `tip_uz` −0.19036 mm (theory −0.1905 to −0.1919), `reaction_z` 100 N |
| 50 mm bar, 20 kW/m² in, k = 50, h = 200 to 25 °C | 145 °C and 125 °C |
| tube 40/20 mm, 10 MPa inside, free ends | hoop stress 16.67 MPa at the bore |
| `examples/bracket`, `examples/cantilever` | every check passes |

## Assumptions and limits

Linear, isotropic, small displacements, steady. No contact, bolts, plasticity,
buckling, vibration, fatigue, thermal stress, radiation, shells or beams. One
material per study; several solids in one STEP file need `bonded`. A load
covers whole faces. Material values are nominal, not certified.

A load that comes from a moving mechanism can be taken from a simulation in the
same study: see the stages in the skill `robotics-simulation`.

## When it fails

- "free to slide or turn": add supports or directions.
- "no face matches": the message lists the round faces that exist; or use
  `fem.mesh` to see all faces.
- "more than max_nodes": use a larger `mesh.size`, and `mesh.refine` where it
  matters (`point`, `radius`, `size`).
- "separate solids": set `geometry.bonded`, or export one solid.
- "inverted or flat element": use a smaller size, or `per_circle` 12 to 24 for
  small holes.
- The full solver text is in the run log; `job.inp`, `job.frd` and `job.dat` are
  kept with the run.
