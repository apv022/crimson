# Finite elements

Tested on Ubuntu 24.04 with Gmsh 4.12.1, CalculiX (ccx) 2.21 and, for the
bracket, FreeCAD 26.3.0.

## Operations

| Operation | Does |
| --- | --- |
| `fem.static` | Linear static stress of a box, cylinder, tube (whole, half, quarter) or STEP part. Forces, pressure, gravity; supports per direction; probes |
| `fem.bracket` | FreeCAD bracket, STEP, Gmsh mesh and CalculiX stress in one run |
| `fem.thermal` | Steady conduction with fixed temperatures, power or flux, convection and internal heating |
| `fem.mesh` | Tetrahedral mesh with quality and a table of faces |
| `fem.gmsh_script` | Meshes a user's .geo file. Risk: code |

Meshes use 10-node tetrahedra (4-node on request). Boxes get a regular mesh, so
halving the size halves every element and convergence studies are clean. Finer
regions (`mesh.refine`) and a number of elements per circle are available.

Faces are chosen by place (side of the bounding box, hole diameter, region,
point), worked out from the mesh, so a study does not depend on face numbers of
the CAD kernel. Loads become exact consistent node forces by integrating over
the curved faces.

A run keeps `model.geo`, `mesh.msh`, `job.inp`, `job.frd` and `job.dat`, so it
can be repeated or opened with Gmsh and cgx.

## Units

The deck is in mm, N, tonne, s and MPa. Heat is in mW, and a conductivity in
W/(m K) keeps its number.

## Trusting a result

- `balance_error` compares the support forces that CalculiX reports with the
  loads. CalculiX's `RF` and `RFL` are the whole force or heat at a node, so the
  part of the load that acts directly on held nodes is taken off.
- Node stresses are extrapolated from inside the elements and averaged.
- Stress at rigid supports, point loads and sharp inside corners has no limit
  as the mesh gets finer. Use `stress_exclusion` or probes.
- `strain_energy` is the best convergence metric. For meshes that are not
  nested, a sweep may not converge evenly and then gives no order.

## Tests

| Test | Reference | Tolerance |
| --- | --- | --- |
| Uniform tension on three kinds of mesh | exact: F/A, FL/EA, Poisson | 5e-5 |
| Cantilever deflection | Euler-Bernoulli; Timoshenko | 2 %; 1 % |
| Cantilever bending stress | M c/I | 1 % |
| Cantilever mesh convergence | Timoshenko energy; order 1 to 5 | 1 % |
| Thick tube under pressure, quarter model | Lamé | 2 to 3 % stress, 0.5 % displacement |
| Hanging bar under its weight | ρgL²/2E | 0.1 % |
| Plate with a hole from a FreeCAD STEP file | Howland's factor as fitted in Peterson | 2 % |
| Bracket wall from FreeCAD to CalculiX | 6M/bt² | 3 % |
| Two bonded solids | uniform tension | 5e-5 |
| Slab with flux and convection; with internal heat | straight line; parabola | 1e-4 |
| Radial heat flow in a tube | 2πkLΔT/ln(ro/ri) | 0.2 % |
| Loose part, wrong selector, damaged STEP, broken deck, too fine a mesh, cancel | an error message | |

## Not supported

Contact, bolt preload, plasticity, large displacement, buckling, vibration,
fatigue, thermal stress, transient heat, radiation, shells, beams, several
materials, loads on part of a face, and user-written CalculiX decks.

Elmer and FEniCSx were left out. CalculiX covers both kinds of study here;
neither has an Ubuntu 24.04 package, and a FEniCSx model is a Python program, so
it would need approval as code on every run.

## Safety

- Crimson writes the Gmsh and CalculiX input itself. It holds only fixed
  keywords, a fixed file name and numbers, never text from a user, so the
  operations are `safe`.
- A .geo file can start programs with `SystemCall`, so `fem.gmsh_script` is code
  and agents need approval.
- STEP files go to Gmsh as data in the sandbox, with a 16 GB memory limit.
- Gmsh can write a mesh after an error, so a non-zero exit or an `Error` line
  fails the run. CalculiX output is searched for `*ERROR`, and results must hold
  a finite value for every node.

## Installing

- Ubuntu: `sudo apt install gmsh calculix-ccx`
- Arch: `sudo pacman -S gmsh`, and `calculix-ccx` from the AUR (not tested there)

Licences: Gmsh GPL-2.0-or-later with an exception, CalculiX GPL-2.0.
Both run as separate programs.

Upstream: [Gmsh manual](https://gmsh.info/doc/texinfo/gmsh.html),
[CalculiX manual](https://www.dhondt.de/ccx_2.22.pdf).
