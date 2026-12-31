# Computational fluid dynamics (OpenFOAM)

Package `internal/adapters/cfd`. Example project `examples/cavity`, agent skill
`skills/fluid-dynamics`.

## Operations

| Operation | Risk | What it does |
| --- | --- | --- |
| `cfd.cavity` | safe | Laminar lid-driven square cavity, Re 1 to 5000, 8 to 256 uniform cells per side. Steady (`simpleFoam`, SIMPLEC) or from rest (`icoFoam`, PISO, implicit Euler). Compared with Ghia et al. (1982) and Marchi et al. (2009) at Re 100, 400 and 1000 |
| `cfd.channel` | safe | Laminar flow between parallel plates with a uniform or developed inlet. Compared with the exact solution |
| `cfd.case` | code | Runs a case folder from the project: `blockMesh` if needed, `checkMesh`, optional preparation programs, the solver, `foamToVTK` |

`crimson capabilities cfd.cavity` prints every parameter and metric.

The safe operations write each dictionary themselves from numbers and fixed
strings; no text from a parameter or a file reaches OpenFOAM. No function
objects or libraries are loaded.

### How a run ends

- Steady: `residualControl` stops the solver when the initial residuals of U
  and p are below `tolerance`.
- Transient: `icoFoam` runs one time unit L/U per call and continues from its
  own files. It stops when no velocity changed by more than `tolerance` x lid
  speed in that unit, or at `end_time`.
- Either way `converged` is 1 or 0, and 0 comes with a warning. A run that
  only ran out of iterations still succeeds, so check `converged`.
- A floating point exception or a residual that is not a number fails the run
  as diverged.

### Numbers

- Velocity profiles use cubic interpolation of cell values and the wall values.
- The streamfunction is the sum of the solver's face fluxes from the bottom
  wall, so it needs no numerical integration.
- `continuity_error` is computed from the same fluxes, not taken from the log.
- `convergence` in a study sweeps `cells` with `"size": "n"`. Use a tolerance
  of 1e-8 there, so that iteration error stays below the grid error.

## Running your own case

- The folder needs `system/controlDict` and `system`, `constant` and `0` or
  `0.orig` (copied to `0` when `0` is missing).
- The solver is the `application` in `controlDict`, or the `solver` parameter.
  It must be a program of the installed OpenFOAM, checked by its link to
  `libOpenFOAM.so`.
- `prepare` lists programs to run before the solver, without arguments, such as
  `setFields`.
- A case can contain code: `#codeStream`, `#calc`, coded function objects,
  `systemCall` and `libs`. So the operation has the risk `code`, agents need
  approval, and the case runs in the sandbox without network. By default
  Crimson also sets OpenFOAM's `allowSystemOperations` to 0 for the run. That
  is a second lock, not the boundary. Turning it back on with
  `allow_dynamic_code` has not been tested; it also needs a compiler and
  OpenFOAM's `wmake`, and OpenFOAM refuses it for root.
- Cancel, pause and resume act on the running program.
- Errors name the file and line OpenFOAM reported.
- The surface view colours each boundary face with the speed, p and T of the
  cell next to it. In a two-dimensional case the front and back show the flow.

Not supported: parallel runs (`decomposePar`, MPI), `Allrun` scripts, mesh
converters that need arguments, solvers compiled in the case, pictures of
binary or compressed fields and of moving meshes (the VTK files still hold
them), and a boundary of more than 150000 triangles.

There are no turbulence, heat transfer, compressible or multiphase operations
with typed parameters. Such cases run through `cfd.case`, where setup and
validation are the user's work.

## Versions

| OpenFOAM | State |
| --- | --- |
| 1912 (Ubuntu 24.04 package `openfoam`) | Tested: all operations. **This build stops with an `IOstream "sha1"` error in function objects**, so many cases do not run on it. Of the tutorials tried, `pitzDaily` and `damBreak` fail that way; `icoFoam/cavity` and `forwardStep` run |
| v2412 (openfoam.com, conda-forge package `openfoam`) | Tested: all operations, and the tutorials `icoFoam/cavity`, `pitzDaily`, `damBreak` with `setFields`, and `forwardStep`. The recommended choice |
| Newer openfoam.com releases (v2506 to v2606) | Not tested. Runs carry a warning |
| openfoam.org (Foundation) 13, 14 | **Not tested.** Crimson finds an install, uses `foamRun -solver incompressibleFluid` where `simpleFoam` is gone, and writes `physicalProperties` and `momentumTransport` beside the older names. Runs carry a warning. The transient cavity is refused |

An install is found on `PATH`, in a module folder, or in
`/usr/lib/openfoam/openfoam*`, `/opt/openfoam*` and `~/OpenFOAM`, whose
`etc/bashrc` is sourced for its environment. The `etc/bashrc` route was tested
with a stand-in folder, not with a real upstream package. `CRIMSON_OPENFOAM`
can name the `blockMesh` program of the install to use.

## Install

Crimson never installs a solver.

```sh
sudo apt install openfoam                                  # Ubuntu: 1912, see above
micromamba create -n openfoam -c conda-forge openfoam      # any Linux: v2412
```

For the second, put the environment in a Crimson module folder
(`~/.local/share/crimson/modules/openfoam`) or set `CRIMSON_OPENFOAM`. On Arch,
OpenFOAM is in the AUR (`openfoam-com`, `openfoam-org`); those were not tried.

OpenFOAM is GPL-3.0-or-later. Crimson runs its programs as separate processes
and links to none of it.

## Sources

- Ghia, Ghia and Shin, J. Comput. Phys. 48 (1982) 387-411, and Marchi, Suero
  and Araki, J. Braz. Soc. Mech. Sci. Eng. 31 (2009) 186-198. Links and notes
  on three entries of Ghia's Table II are in `examples/cavity/README.md`.
- [OpenFOAM lid-driven cavity tutorial](https://www.openfoam.com/documentation/tutorial-guide/2-incompressible-flow/2.1-lid-driven-cavity-flow).
  Its stock case has Re 10, which has no benchmark data.
- [The sha1 fault upstream](https://develop.openfoam.com/Development/openfoam/-/issues/2481)
- [Modular solvers of openfoam.org](https://cfd.direct/openfoam/free-software/modular-solvers/)
