# CAD

Tested on Ubuntu 24.04 with FreeCAD 26.3.0 (conda-forge), its OpenCASCADE 8.0
kernel, and OpenSCAD 2021.01.

## Operations

| Operation | Does | Writes |
| --- | --- | --- |
| `cad.bracket` | L bracket: base, wall, inside fillet, one row of holes in each | `bracket.step`, `.stl`, `.glb` |
| `cad.part` | Adds, cuts and intersects box, cylinder, tube, sphere, cone and STEP shapes in order; fillets vertical or all edges | `part.step`, `.stl`, `.glb` |
| `cad.assembly` | Places parts, each with its density; total mass, centre and inertia; overlap and gap of every pair | `assembly.step`, `.stl`, `.glb` |
| `cad.measure` | Measures a STEP file and optionally converts it | `converted.stl`, `.glb` |
| `cad.measure_mesh` | Measures an STL file in Go, no other program | |
| `cad.openscad` | Renders a .scad program and measures the mesh. Risk: code | `model.stl` |

Every operation reports the bounding box, area, volume, mass, centre of mass and
the inertia matrix about the centre of mass. `ixy`, `ixz` and `iyz` are matrix
elements (minus the product of inertia). Holes, hole pitch and fillet radii are
measured on the finished solid from its cylindrical faces. glTF files are in
metres with y up, as the format requires; STEP and STL are in mm.

Old models from the first prototype (`cad/*.json`, boxes and cylinders in mm)
become `cad.assembly` studies with the `migrate` action. The placement was
checked against the prototype's own library, @jscad/modeling 2.13.0.

## Not supported

Sketches and constraints, threads, sheet metal, lofts and sweeps, drawings,
mates and motion, tolerance stacks, IGES, 3MF, OpenSCAD's other output formats,
and FreeCAD documents.

## Safety

- FreeCAD runs Crimson's own script. Parameters arrive as JSON data and are
  never evaluated. `.FCStd` files are never opened: several 2026 vulnerabilities
  let one run code.
- STEP and STL files are data, but the readers are large C++ programs, so they
  run in the sandbox with a 12 GB memory limit, no network, and only the run
  folder writable.
- Input files must have the right extension and may not lie in a hidden folder,
  where FreeCAD would look for start-up scripts.
- freecadcmd exits 0 when a script fails. A run succeeds only when the script
  wrote its result file. The glTF writer silently writes an empty file for a
  shape without triangles, so shapes are triangulated first and the size is
  checked. The STEP file is read back and its volume compared.
- `cad.openscad` is marked as code, although the language cannot start
  programs. A .scad file is a program: `include`, `import` and `surface` read
  any file the process can see into the model, and it can use unlimited
  computing. Agents therefore need the owner's approval.

## Tests

| Test | Reference | Tolerance |
| --- | --- | --- |
| Bracket volume and mass | hand formula | 1e-3 mm³ |
| STL and glTF of the bracket | volume by an independent reader; bounds | 0.2 %; 1 µm |
| Primitives: volume and area | closed formulas | 1e-6 |
| Inertia of rotated and offset boxes, and of a tetrahedron | closed formulas | 1e-9 |
| Overlap of cubes, a ball inside a cube | closed formulas | 1e-6 mm³ |
| STEP round trip, part names | the original | 1e-3 mm³ |
| Impossible shapes, damaged files, cancel | an error message | |

## Installing

- Ubuntu 24.04: `sudo apt install openscad`. There is no FreeCAD package; put
  conda-forge's `freecad` in `~/.local/share/crimson/modules/freecad` or point
  `CRIMSON_FREECADCMD` at an existing `freecadcmd`.
- Arch: `sudo pacman -S freecad openscad` (not tested there).

Licences: FreeCAD LGPL-2.1-or-later, OpenSCAD GPL-2.0-or-later with a CGAL
exception. Both run as separate
programs.

Upstream: [FreeCAD](https://www.freecad.org/),
[OpenSCAD on the command line](https://files.openscad.org/documentation/manual/Using_OpenSCAD_in_a_command_line_environment.html).
