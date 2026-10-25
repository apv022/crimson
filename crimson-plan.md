# Crimson: plan

*Living doc. Vision and spec first, then the wireframe network, then the hackathon cut. Edit or answer anything in the scratchpad at the bottom.*

## 1. Vision

**Crimson is a local-first engineering workbench**: one native app where you script, simulate, and visualize physics (1D, 2D, 3D), design circuits, and eventually do CAD and FEM, without living in a browser notebook.

Why it exists:

- One-off Python scripts don't persist state, don't give you a GUI, and don't compose.
- Notebooks are browser-first. Crimson is a desktop app with a persistent workspace, like the MATLAB IDE: editor, console, variable browser, figure window.
- The FOSS engineering tools are excellent but scattered and inconsistent. Crimson gives them one project model and one UI.

## 2. The tool landscape (what engineers use, and the FOSS equivalent)

| Job | Commercial standard | FOSS option | Crimson's relationship |
| --- | --- | --- | --- |
| Numerical scripting | MATLAB / Simulink | Python (NumPy/SciPy), Julia, GNU Octave | Run as swappable kernels |
| 2D/3D CAD | AutoCAD, SolidWorks, Inventor | FreeCAD, OpenSCAD | Wrap, then import geometry |
| Circuit simulation | LTspice, PSpice | ngspice, Qucs-S | Drive ngspice, own the schematic UI |
| PCB design | Altium, Cadence | KiCad | Link to KiCad files, don't rebuild |
| FEA (structures, heat) | Abaqus, Ansys | CalculiX, Code_Aster, Elmer | Generate input, run solver, show results |
| Multiphysics | COMSOL | Elmer, FEniCSx, FreeFEM | Later |
| CFD | Fluent | OpenFOAM | Much later |
| Meshing | built into suites | Gmsh | Shared by all FEM paths |
| Project tracking | Jira, PLM/PDM | Git | Git integration for projects |
| Rocket flight sim | proprietary flight sims | OpenRocket, RocketPy | Learn from, reimplement the core |
| Drone / flight controller testing | MATLAB + Simulink, HIL rigs | PX4 and ArduPilot SITL, Gazebo | Connect to SITL, don't rebuild firmware |
| Rigid-body robotics sim | Adams, Simscape | MuJoCo, Drake, Project Chrono, PyBullet | Reference for joints and contacts |
| System-level / multi-domain modeling | Simulink, Dymola | OpenModelica, FMI/FMU standard | Candidate co-simulation glue |

Octave is both a MATLAB-compatible scripting language and an environment. Julia and Python are general languages with strong numerics. All three can sit behind one interface.

*Source: your Duck.ai research chat plus my own notes. Worth verifying individual feature claims before putting them in a pitch.*

## 3. Integration strategy (important design choice)

"Fork as many FOSS tools as possible" is the part to be careful with. Forking means inheriting each project's codebase, build system, and release cadence, and you'd be rebasing forever. Recommended instead:

1. **Adapters, not forks.** Crimson talks to each tool through a thin adapter: subprocess plus files, or a protocol. Each tool stays upstream and replaceable.
2. **One project model.** A Crimson project is a folder: scripts, scenes, schematics, results, and a manifest. Adapters read and write it.
3. **Kernels.** For Python, Julia, and Octave, Crimson hosts the interpreter and keeps a persistent workspace. The Jupyter kernel protocol is reusable for this even though you dislike the notebook UI: it lets you drive a Python, Julia, or Octave kernel from your own desktop GUI.
4. **Licenses.** KiCad, FreeCAD, Elmer, and CalculiX are GPL/LGPL-family. Calling them as separate processes keeps things simple. Linking them into your binary can make Crimson subject to the same license. Decide early, check each license.

## 4. Final-version spec (concise)

Crimson v1.0 does the following:

1. Opens a **project** with a tree of scripts, scenes, schematics, and results.
2. Provides a **script IDE** with editor, console, and variable browser for Python, Octave, and Julia kernels.
3. Shows **figures and signals** in a plot viewer: zoom, cursors, overlay runs, export.
4. Edits and runs **1D, 2D, and 3D physics scenes**, with swappable integrators, solvers, and collision algorithms.
5. Edits **circuit schematics** and simulates them with ngspice, showing waveforms.
6. Imports **CAD geometry** from FreeCAD and displays parts and assemblies.
7. Sets up **FEM studies**: mesh with Gmsh, solve with CalculiX or Elmer, view stress and temperature fields.
8. Links to **KiCad** boards for PCB work.
9. Runs **parameter sweeps** and compares runs, such as integrator A vs B or mesh density vs error.
10. Keeps a **library** of materials, components, and presets.
11. Exports **reports** (figures plus settings) as PDF or Markdown.
12. Has a **planning canvas** for specs and wireframes, so design lives next to the project.
13. Simulates whole **machines** (rocket, drone, car): assemble parts with joints, materials, and electronics, pick test conditions, and see trajectory, wear, and controller behavior (see section 5b).
14. Includes a **code editor** with syntax highlighting, an LSP client, and extensions for languages, compilers, and toolchains.
15. Includes an **integrated terminal** in the project folder for git, compilers, and tool CLIs.
16. Supports **Arduino and other hardware**: compile, upload, and monitor serial from inside Crimson, and use real boards for hardware-in-the-loop tests.
17. Includes **3D modeling** for building and editing the geometry of machines (see section 9d).

## 5. Wireframe network (the screens to design)

| # | Screen | Connects to |
| --- | --- | --- |
| 1 | Project home | everything |
| 2 | Script IDE (editor, console, variables) | 3, 4, 9 |
| 3 | Plot and signal viewer | 2, 4, 5, 9 |
| 4 | Physics scene editor (2D) | 3, 6, 9 |
| 5 | Physics scene editor (3D) | 3, 6, 9 |
| 6 | Integrator and solver picker | 4, 5, 9 |
| 7 | Circuit schematic editor | 8 |
| 8 | Circuit simulation results | 3 |
| 9 | Parameter sweep and run comparison | 3 |
| 10 | CAD viewer and import | 11 |
| 11 | FEM study setup (mesh, loads, materials) | 12 |
| 12 | FEM results viewer | 3 |
| 13 | Library (materials, components) | 7, 11 |
| 14 | Report export | 3, 9 |
| 15 | Planning canvas | project home |
| 16 | Machine builder (parts, joints, materials, electronics) | 17, 11, 7 |
| 17 | Test scenario panel (conditions, fault toggles, controller selection) | 16, 18 |
| 18 | Flight / drive playback and telemetry | 3, 17 |
| 19 | Code editor (LSP, extensions) | 2, 21 |
| 20 | Integrated terminal | 19 |
| 21 | Hardware and firmware panel (Arduino build, upload, serial monitor, HIL) | 16, 17, 19 |
| 22 | 3D modeler (primitives, parametric parts, mesh import) | 10, 16, 18 |

Next step: turn this table into the wireframe JSON network once we agree on it.

## 5b. Machine simulation (the big feature)

The idea: describe a machine (model rocket, drone, car), assemble it from parts, and see how it behaves in a simulated world. This is usually called a **digital twin** or **system-level simulation**, and testing a flight controller against it is **software-in-the-loop (SITL)**. Hardware-in-the-loop (HIL) is the same idea with a real board connected.

**What a machine model contains**

- **Parts** with mass, inertia, geometry, and materials (from CAD or primitives).
- **Joints**: fixed, revolute (hinge), prismatic (slider), ball, plus limits, springs, and motors.
- **Electronics**: battery, motors and ESCs, sensors (IMU, barometer, GPS), and a controller. Behavior can be a simple model at first and an ngspice-level circuit later.
- **Environment**: gravity, atmosphere, wind, ground, temperature.

**Test toggles** (each is a switch in the scenario panel)

- Wind and gusts, sensor noise, battery sag, motor failure, communication dropout.
- Wear and fatigue tracking on or off.
- Controller: built-in PID, your own script, or an external SITL firmware.

**How it fits the architecture**

- The sim engine gets a **component graph**: parts connected through typed ports (mechanical, electrical, signal). Everything else, including scripts, plots, and the GUI, stays unchanged.
- Different subsystems run at different rates (circuits in microseconds, controllers in milliseconds, flight dynamics in milliseconds to seconds). A **co-simulation scheduler** steps each at its own rate and exchanges signals. The FMI/FMU standard exists for exactly this.
- For flight controllers, connect to existing open firmware (PX4, ArduPilot) through their SITL interfaces rather than writing a controller stack.

**Honest difficulty ranking**

1. Rigid-body flight with thrust and drag: easy to moderate. Great first milestone (OpenRocket and RocketPy show what good looks like).
2. Joints and contacts for a car or arm: moderate. Reference MuJoCo, Drake, or Chrono for design.
3. Controller-in-the-loop: moderate, if you reuse SITL.
4. Electronics coupled to mechanics: moderate to hard (multi-rate, stiff).
5. Wear and fatigue from real loads: hard. It needs FEM-level stress history plus a damage model. Start with simple proxies (cycle counts, load thresholds) and label them as estimates.

All of this stays post-hackathon except a small taste: a model rocket ascent in the 2D sim.

## 6. Decisions

| # | Decision | Long-term | Hackathon |
| --- | --- | --- | --- |
| 1 | Language and platform | open (Rust or C++ native, or web) | **Python + PySide6 + pyqtgraph** |
| 2 | Scripting | Python, Julia, Octave kernels | Python in-process, Octave via subprocess if time |
| 3 | 2D vs 3D | 2D first | 2D only |
| 4 | Engine boundary | library, separate thread | plain module, QTimer stepping |
| 5 | Integrators | pluggable | Euler, semi-implicit Euler, RK4 |
| 6 | Integration approach | adapters, not forks | n/a |
| 7 | Name and brand | **Crimson** (mark done) |  |

Why Python and Qt for the hackathon: it's native, not a browser, you already know Python, NumPy and SciPy do the math, and pyqtgraph gives live plots in a few lines. The Rust or C++ decision can wait until after the hackathon because the architecture keeps the engine separate from the GUI.

## 7. Hackathon cut (about 5 hours total, about 4 to build)

Build fewer things well. Ship 3 solid features and treat 4 and 5 as stretch.

| Order | Feature | Time | Demo value |
| --- | --- | --- | --- |
| 1 | **App shell**: dock layout with project tree, editor/console, plot area, Crimson mark and theme | 45 min | looks like a real product |
| 2 | **Script console with persistent workspace**: type Python, variables stay, plots appear in the figure panel | 60 min | the MATLAB feel |
| 3 | **2D physics scene**: a model rocket ascent (thrust curve, drag, parachute toggle) or a pendulum, with live plots and an integrator dropdown (Euler vs RK4, drift visible) | 75 min | the headline demo, and a preview of machine simulation |
| 4 | **RLC circuit panel**: sliders for R, L, C, solve the ODE, plot the response | 45 min | proves "more than mechanics" |
| 5 | **Roadmap map**: render the wireframe network as a clickable map of future screens | 30 min | shows the full vision, design-phase deliverable |

Rough clock for a build window of 4 hours: shell 0:00 to 0:45, console to 1:45, sim to 3:00, RLC to 3:45, roadmap map in whatever remains. Reserve the last 60 minutes for the Devpost writeup, screenshots or a screen recording, and the presentation. Record a backup demo video early in case something breaks live.

## 8. Pitch angle

"Engineers juggle five or six disconnected tools. Crimson is one local workbench with a persistent scripting workspace and swappable solvers, built on the best FOSS tools. Today: scripting, a 2D physics lab, and circuit simulation. Roadmap: CAD, FEM, and PCB integration."

## 9. Approved additions

Decided: these are in scope for Crimson, built after the core exists.

- **Code editor**: syntax highlighting, an LSP client (one protocol, many languages), and an extension system for languages, compilers, and toolchains. It also powers the Script IDE.
- **Integrated terminal**: a panel that runs the user's own shell in the project folder, for git, compilers, and tool command lines.
- **Arduino and hardware support**: `arduino-cli` for compile, upload, and serial monitor, boards as parts in the machine builder, and flashing a real board for hardware-in-the-loop tests. More boards and toolchains arrive as extensions.

How they connect: firmware written in the editor is compiled, then run against the simulated machine (SITL) or flashed to a real board (HIL), with serial and telemetry shown in the plot viewer.

## 9b. Footnote: bigger-scope ideas (still undecided, not a yes)

Ideas to revisit after the core exists. None of these are commitments.

- **Crimson Workspace plus Crimson Server**: the desktop app (workspace) syncs projects to a managed server for storage, sharing, and long-running jobs such as big FEM or sweep runs.
- **Office-style suite**: documents, sheets, and slides. The existing report export may already cover most of the need.
- **Full Unix-like OS layer**: the farthest-out idea. The integrated terminal (approved above) covers the practical need.

Open question for later: where does "engineering workbench" end and "general development environment" begin? Each addition should earn its place by serving the simulation and design workflow.

## 9c. Approved ideas

Approved: all of the ideas below are in scope, built after the core exists. They serve the simulate-and-design workflow and are sorted by how much they set Crimson apart.

| Idea | What it does | Effort | Value |
| --- | --- | --- | --- |
| **Units everywhere** | Every number carries a unit; mixing meters and feet, or adding volts to amps, is an error instead of a silent bug | medium | very high |
| **Requirements checks** | Attach pass/fail rules to runs (apogee above 300 m, battery never below 3.0 V, landing under 5 m/s) and get a dashboard | low | very high |
| **Monte Carlo and tolerances** | Run hundreds of sims with varied parameters and show outcome distributions (landing spread, failure probability) | low to medium | very high |
| **Reality overlay and calibration** | Import real logs (flight logs, serial CSV, oscilloscope captures), overlay them on the sim, measure the error, and tune parameters to match | medium | very high |
| **Reproducible runs** | Every run records code version, parameters, seeds, and solver; rerun or diff any two runs; backed by git | medium | high |
| **Synced time scrubber** | One timeline drives the 3D view, plots, serial log, and the controller code line, like a debugger for a machine | medium | high |
| **Assumptions log** | Each model lists its assumptions and valid ranges and warns when a run leaves them (important because sim results are only as good as the model) | low | high |
| **Optimizer and design of experiments** | Auto-tune a parameter (fin size, PID gains) against an objective and see the trade-offs | medium | high |
| **Virtual instruments** | Oscilloscope, logic analyzer, and multimeter panels on simulated circuits, also usable with real serial data | medium | medium |
| **Headless and CI mode** | Run scenarios from the command line so a controller change can be regression-tested on every commit | low | medium |
| **Parts and materials library with sources** | Real motor thrust curves, battery discharge profiles, and material properties, each with a source and license | medium (data work) | medium |
| **Template gallery for coursework** | Starter projects (pendulum, RLC, model rocket, PID cart) that students can copy and modify | low | medium |
| **Project bundles and read-only viewer** | Export a project as one file, share results through a link-style viewer, and sync later through the server idea | medium | medium |

Strong hackathon candidates, each about 15 to 30 minutes on top of the rocket demo: a requirements check (apogee target pass/fail) and a Monte Carlo run with a histogram of landing spread.

## 9d. 3D modeling

**Approved:** Crimson includes 3D modeling so machines can be built inside the app. **Undecided:** whether Blender is embedded.

Three kinds of 3D work need different tools:

| Need | Best fit | Notes |
| --- | --- | --- |
| Viewing scenes and playback | Crimson's own native 3D viewport | Needed anyway for simulation |
| Dimensioned, parametric parts (a fin of exact size, a motor mount) | FreeCAD, or code-based CAD such as CadQuery and build123d | Engineering CAD: sketches, constraints, exact dimensions |
| Freeform meshes and presentation renders | Blender | Artistic mesh modeling and rendering, not parametric CAD |

**Recommendation on Blender:** don't embed it. It's a large GPL application, not a component, so embedding means fighting its windowing, UI, and release cycle. Instead:

- Launch Blender as a separate program for mesh work and cinematic renders of a flight or drive.
- Exchange geometry through open formats (glTF, STL, OBJ).
- Optionally use Blender's Python module for headless jobs, such as rendering a playback video.

For design work, Crimson's own modeler should start with primitives and simple extrusions, then add parametric parts through FreeCAD or CadQuery. Blender stays an optional bridge.

## 9e. Wireframe structure

The value proposition is **free and open-source engineering tools in one uniform, intuitive interface**, so design is the product. Wireframes are organized like a repo: one root map with a child map per app.

### Levels

| Level | File name | Shows | Boxes are |
| --- | --- | --- | --- |
| A. Workflow map | `crimson-overview` | The whole workflow: inputs, core, apps, outputs | one box per input, per app, per output |
| B. App map | `crimson-app-<name>` | One app's panels, functions, and data in and out | panels, functions, inputs, outputs |
| C. Shared design | `crimson-shared-<name>` | Pieces every app reuses: shell, plot viewer, units field, command palette | components |
| D. Backend map (optional) | `crimson-backend-<name>` | Libraries, adapters, and interfaces behind an app | libraries, adapters, interfaces |

### Conventions (the wireframe format only has id, x, y, note, and unlabeled links)

- The **first line of every note is `TYPE: Title`**, with types INPUT, CORE, APP, OUTPUT, UI, FN, LIB, IFACE.
- Following lines use `In:`, `Out:`, `Uses:`, and `See:` (for example `See: crimson-app-physics2d`).
- **A link means data flows from one box to the next**, so direction always matters.
- Layout follows the spec grid: flow runs left to right starting top left, inputs on the left, apps in the middle, outputs on the right.
- Keep the `designs/` folder in the project's git repo so wireframes are versioned like code.

### Level A contents

- **Inputs:** CAD files, KiCad boards, firmware source, real logs, scripts, material and part libraries.
- **Core:** project model, command bus, data store.
- **Apps:** one box each for the 22 screens in section 5 plus the editor, terminal, and hardware panel.
- **Outputs:** plots, reports, playback video, flashed firmware, project bundles.

### Shared shell (the main design artifact)

Every app lives in the same five regions, so learning one app teaches all of them:

1. **Left:** project tree.
2. **Center:** the app's canvas (scene, schematic, editor, plot).
3. **Right:** inspector for the selected object, with unit-aware fields.
4. **Bottom:** console, timeline, and run log.
5. **Top:** command palette plus the same Run, Step, Stop, and Undo controls everywhere.

Design rules: one crimson accent on a dark theme, every action available as a searchable command, consistent keyboard shortcuts, every value shows its unit, and every result opens in the same plot viewer.

### Hackathon subset

`crimson-overview`, `crimson-shared-shell`, and level B maps for the apps we build: script IDE, physics 2D, circuit (RLC), and the plot viewer. The remaining app maps stay as roadmap boxes in the overview.

## 10. Scratchpad

-