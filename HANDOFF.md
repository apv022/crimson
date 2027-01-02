# Handoff

## The current job: the simulation lab

Built on 1 January 2027 on `master`. Nothing is released or deployed, and there is
no CI: run the commands in AGENTS.md before pushing. Evidence is in
[docs/TEST-REPORT.md](docs/TEST-REPORT.md#the-simulation-lab) and
[docs/verification/simulation.md](docs/verification/simulation.md).

### The brief, in the owner's order

1. Study Isaac Lab, Gazebo, MuJoCo, Webots and ROS 2, and benchmark open
   backends instead of writing physics.
2. One experiment format linking schematics, CAD assemblies, URDF/SDF/MJCF
   robots, materials, equations, control software and sensors. Validate imports
   and flag missing physical properties. Never claim an incomplete schematic
   determines behaviour.
3. An interactive 3-D workspace: move assemblies, inspect parts, show forces,
   joints, collisions and sensor output, play, pause, step, rewind, graph
   telemetry, compare experiments.
4. Rigid bodies, mechanisms, circuits, fluid, thermal, stress, control and
   co-simulation behind one interface with explicit units and repeatable inputs.
5. Real end-to-end simulations of a robot arm, a mobile robot and a small
   educational quadcopter (no weapons), with sensor and actuator models, plots
   and stated assumptions. No real hardware.
6. Raygent creates studies, imports models, runs sweeps, reads results and
   writes reports through first-party CLI, API and skills. Through Sol the owner
   starts jobs on their Anchor and watches plots and results on their phone.
7. Keep the Go core, the system WebView and optional solvers. CPU first, GPU
   optional. Headless jobs survive disconnects.
8. Numerical benchmarks against analytic answers and established examples:
   accuracy, runtime, memory, determinism, limits. Isolated execution, scoped
   permissions.

The owner asked for specialist subagents (research, import formats, physics,
robotics, visualisation, Sol and Raygent, independent verification), working
features, real test evidence, documentation and screenshots, and no made-up
simulation results. The 72 operations that were there before must keep working.

### The design

[docs/LAB.md](docs/LAB.md) is the contract: experiment file, actuators,
sensors, study stages, operations, the `scene` view, live telemetry and the
controller interface. `internal/model/compiled.go` is the contract between the
Go compiler and the Python runtime, all in SI units.

### Decisions, and why

- **MuJoCo is the core.** Fastest and smallest of what could be measured, no GPU
  ([docs/BACKENDS.md](docs/BACKENDS.md)). Drake is the
  independent second check (`scripts/verify`). Gazebo, Webots, Isaac Lab and ROS 2 are not the
  core; the same page says why.
- **Elliptic friction cone, `impratio` 10** (`internal/model/emit.go`). The
  default pyramidal cone gave a sliding block a 36 % wrong acceleration at 45°.
- **Energy over long runs needs RK4 or a shorter step.** Single-step integrators
  lost about 15 % of a double pendulum's energy in 60 s.
- **Go reads and converts URDF and SDF**, not the engine's importer, so that no
  mass or inertia is filled in silently.
- **Stages are one way.** Two-way coupling of motor, heat and motion happens
  inside `robot.simulate`.
- **Work on `master`**, at the owner's word of 1 January 2027.
- **`sol do crimson.*` is the agents' interface** (the owner, 1 January 2027): typed
  schemas and discovery (`capabilities`, `capability`, `actions`, `file_format`). Keep
  the CLI commands that exist; do not add one per action.
- **The arm's controller observes, it does not difference.** Differenced encoder
  counts kicked the drive, and the chatter lowered the mean current of a motor that
  holds a load through a lossy gear. That was why two arm studies missed.
- **A flag or a `gravcomp` in an MJCF is a warning, not an error.** Some models use
  them on purpose, and the run must say so.

### State

| Part | Where |
| --- | --- |
| Readers, compiler, field table of the experiment file | `internal/model` (`format.go` must list every field; a test compares it with the compiler) |
| `model.inspect`, `experiment.check` | `internal/adapters/lab` |
| MuJoCo runtime, controllers | `internal/adapters/robotics`, [docs/domains/robotics.md](docs/domains/robotics.md) |
| Typed inputs, short answers, `samples`, `file_format` | `internal/actions` |
| Reports with a still of the scene | `internal/report` |
| Lab page, experiment page, 3-D view, comparison, live plots | `web/js/pages`, `web/js/views`, `web/js/live.js` |
| Studies: arm 12, rover 10, quadcopter 11, import 9 | `examples` |
| Skill, tested as written | `skills/robotics-simulation`, `cmd/crimson/skill_test.go` |
| Checks: pages, Sol, Raygent, second engine | `scripts/ui_check.py`, `sol_check.py`, `raygent_check.py`, `scripts/verify` |

### Next, most useful first

1. The owner's own devices: install on the Anchor (needs their yes), then open a
   running job on the Pixel. Then Raygent with a real model.
2. The 3-D view on a real graphics card and in the WebKitGTK window.
3. Flow and circuits inside a motion. Today they join only before or after it, as
   stages of a study.
4. Checks for what one study alone covers: sensor noise, encoder counts, the
   friction cone; and a study for the current limit and the force sensor.
5. An optional GPU backend (MuJoCo Warp, [docs/BACKENDS.md](docs/BACKENDS.md)) for
   many robots at once. Not started.
6. Sol could carry descriptions, number-or-text types and allowed values in its
   action schemas and errors. Crimson writes them into the descriptions until then.

### A test machine

Ubuntu 24.04, 4 cores, no GPU. From apt: `bubblewrap ngspice gmsh
calculix-ccx openfoam openscad octave gnuplot-nox ghostscript
fonts-freefont-otf maxima gcc-avr avr-libc simavr libsimavr-dev avrdude cmake
clangd python3-pytest libgtk-3-dev libwebkit2gtk-4.1-dev`. FreeCAD,
OpenModelica, Julia and OpenFOAM from conda-forge under `/opt/crimson-modules`
(docs/INSTALL.md). MuJoCo 4.2.0 with NumPy, SciPy, SymPy and Matplotlib in a
virtual environment `/opt/crimson-modules/robotics`, and FMPy in
`/opt/crimson-modules/systems`. For page tests, Python Playwright driving the
Chromium from npm's `@sparticuz/chromium` (Playwright's own download was
refused by the network).

## The workbench before this job

Merged to `master` on 1 January 2027. The earlier Electron app's last version is
commit `18c84f3`. What was run and what was not is in
[docs/TEST-REPORT.md](docs/TEST-REPORT.md), measurements in
[docs/BENCHMARKS.md](docs/BENCHMARKS.md), operations in
[docs/CAPABILITIES.md](docs/CAPABILITIES.md).

### Things that look odd and are on purpose

- CalculiX runs on one thread. Of 40 runs of the bracket with three threads,
  one returned 169 N for a 200 N load and exited 0; 40 of 40 agreed on one
  thread. A solution whose reactions miss the loads by more than 2 % fails.
- The sandbox runs `/bin/sh` as process one. Without it bubblewrap loses the
  program's CPU time and memory figures.
- No session cookie. A browser sends cookies to every port on 127.0.0.1.
- Agents get a short run result (`RunBrief`). Raygent clips long results.
- OpenFOAM runs in a temporary folder when the project path has spaces.

### Still open from it

1. Try it on a real Linux desktop (GPU, Wayland), on the Pixel through Sol,
   and on a real serial or AVR board. None of these has been tried.
2. Test KiCad ERC and DRC against a real KiCad 8 or newer.
3. Try Arch.
4. Give approved kernel code the files as they were reviewed.
5. Bring over the planning canvas from the prototype, if it is wanted.
6. Limits on processes and disk for jobs; signed run records.
