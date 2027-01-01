# Handoff

## The current job: the simulation lab

Started 1 January 2027 and **paused, not finished**. The owner changed the
model their agents run on and asked for the job to be run again, so the next
session continues from here. Nothing is released or deployed, and there is no
CI: run the commands in AGENTS.md before pushing.

- `master` holds the parts that build and pass their tests.
- `wip/simulation-engine` holds those and everything unfinished. Continue there
  (it has `master` merged in) and bring each part to `master` as it is finished.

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
  ([docs/BACKENDS.md](docs/BACKENDS.md)). Drake is the candidate for an
  independent second check. Gazebo, Webots, Isaac Lab and ROS 2 are not the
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

### Done, on `master`

| Part | Where | State |
| --- | --- | --- |
| Scene view type, linked input files, live telemetry, chained study stages | `internal/op`, `internal/jobs`, `internal/study`, `internal/actions` | Tested (`internal/jobs/pipeline_test.go`) |
| Experiment compiler and URDF, SDF, MJCF readers | `internal/model` | Builds. One test of its own (a URDF compile) and what the runtime tests use. SDF has no test of its own |
| MuJoCo runtime, `robot.simulate`, `robot.simulate-code`, controllers `none`, `hold`, `python`, `joint-trajectory` | `internal/adapters/robotics` | 18 tests pass, among them pendulum period, double pendulum, free fall, incline, motor step and heating, rotor hover, sensors, determinism, cancel |
| Backend comparison | `docs/BACKENDS.md`, `scripts/backends/bench.py` | Measured on the cloud machine |

The `diff-drive` and `quadrotor` controllers are in the tree and have never been
run. This version of the page cannot draw a `scene` result: it says so, and the
plots and tables work.

`go test ./...` passed on `master` on 1 January 2027 on the test machine below.

### Half done, on `wip/simulation-engine`

- **`examples/robot-arm`**: six studies run. `pick-and-place`, `plain-pid`,
  `payload-sweep` and `link-stress` pass. `holding-torque` and `motor-heating`
  succeed but miss checks by small amounts: shoulder current 1.94 A against
  1.9647 A ± 1 %, wrist force off by 0.107 % and moment by 0.15 % against
  ± 0.1 %, winding temperatures 34.11 against 34.34 °C and 44.58 against
  45.00 °C (± 0.1 K). Find the cause (the hold may not have settled); do not
  widen a tolerance to hide it. No README.
- **`examples/mobile-robot`**: model and three experiments, no studies, never
  run.
- **`examples/quadcopter`**: model and inertia script only.
- **`web/`**: the 3-D view (`js/views/scene*.js`), live telemetry (`js/live.js`),
  a Lab page and run comparison. Loaded in headless Chromium against a made-up
  fixture scene only, never a real run. In that test the header of the plot
  under the 3-D view was cut off. The Lab page calls `model.inspect` and
  `experiment.check`, which do not exist yet.

### Not started

- `model.inspect` and `experiment.check` (`internal/adapters/lab`),
  `docs/EXPERIMENT-FORMAT.md`, `examples/model-import`, fuzz tests of the
  readers.
- Agent skills for the lab, a Raygent run, a Sol job watched from a second node
  and at phone width, a check that a job survives its caller disconnecting.
- Independent verification, screenshots, `docs/domains/robotics.md`, MuJoCo in
  `docs/SBOM.md`, the test report and benchmarks pages.

### Next, most useful first

1. `model.inspect` and `experiment.check`, with tests of the SDF and MJCF
   readers.
2. The two failing arm studies, then the arm README.
3. Mobile robot and quadcopter studies.
4. The 3-D pages against real runs, then to `master`.
5. Skills, Sol two-node and phone-width tests.
6. Independent verification, docs, screenshots.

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
