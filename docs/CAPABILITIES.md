# Capabilities

Every operation Crimson can run, by domain, with what each domain does not do.
An operation is one typed solver workflow; `crimson capabilities OPERATION`
prints its parameters, metrics and assumptions, and `crimson doctor` says which
tools are installed. Versions, reference values and tolerances are in
[domains/](domains/).

The operation tables come from the program itself. Regenerate them with:

```sh
crimson capabilities --json | go run ./scripts/captable docs/CAPABILITIES.md
```

`go test ./scripts/captable` fails when a table is out of date. The text around
the tables is written by hand.

## Reading the tables

**Risk** decides what happens when an agent asks. The owner is never asked.

| Risk | Meaning | When an agent asks |
| --- | --- | --- |
| safe | Crimson writes the solver's input from checked values. No parameter or project file is executed | Runs at once |
| code | Runs a user's program, or an input format that can contain one | Waits for the owner, unless the owner allowed agents to run code in that project |
| hardware | Touches a physical device | Always waits for the owner |

The solver programs of every risk level run in the same sandbox
([SECURITY.md](SECURITY.md)). A few safe operations, such as the KiCad readers
and `physics.mass-spring`, run inside Crimson and start no program.

**Tools** are the ids that `crimson doctor --json` lists. `none` means that the
operation declares no outside program.

## Common to every operation

- Quantities take a unit (`4.7 kOhm`, `45 deg`) or a plain number in the
  parameter's own unit. Wrong dimensions are refused.
- Any parameter can be swept (up to 500 runs), including nested ones such as
  `components[R1].value`. A sweep over a resolution can also estimate the order
  of convergence, a Richardson extrapolation and the discretization error.
- One parameter can be optimised for a minimum, a maximum or a target value of
  a metric, by golden-section search with 4 to 100 runs. It finds one optimum
  between the bounds.
- Checks compare metrics with reference values or requirements.
- Runs can be cancelled, retried with the current files, or repeated from
  their saved inputs. A run can pause while its solver process is alive.

Not supported in any domain: sweeps over more than one parameter, optimisation
over more than one parameter (except `data.optimise`, which is a solver of its
own), GPU solvers, clusters and remote execution. Crimson is developed and
tested on Linux only. The headless build compiles for macOS, where it was never
run and has no isolation; it does not compile for Windows.

## Mathematics

<!-- ops:math -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `math.eigen` | Eigenvalues. Eigenvalues and vectors of A, or of A v = lambda B v, for example natural frequencies from stiffness and mass matrices. | safe | python with numpy, scipy |
| `math.integrate` | Definite integral. Adaptive quadrature over one, two or three variables, with infinite limits allowed. | safe | python with numpy, scipy |
| `math.leastsq` | Linear least squares. Best fit x of an overdetermined system A x = b, with rank, residuals and standard errors. | safe | python with numpy, scipy |
| `math.linear` | Linear system. Solve A x = b for a square matrix and say how far the answer can be trusted. | safe | python with numpy, scipy |
| `math.ode` | Differential equations. Initial value problems typed as equations such as x'' = -k/m*x - c/m*x'. | safe | python with numpy, scipy |
| `math.roots` | Roots of equations. Every root of one equation in an interval, or one solution of a nonlinear system from starting values. | safe | python with numpy, scipy |
| `math.symbolic` | Symbolic math. Differentiate, integrate, solve, simplify, expand or factor exactly, with a numerical check of the answer. | safe | python with mpmath, numpy, scipy, sympy |
| `script.julia` | Julia script. Run a Julia program in the sandbox and keep its output, metrics, plots and files. | code | julia |
| `script.octave` | Octave script. Run a Octave program in the sandbox and keep its output, metrics, plots and files. | code | octave |
| `script.python` | Python script. Run a Python program in the sandbox and keep its output, metrics, plots and files. | code | python |
<!-- /ops -->

Not supported: sparse and iterative solvers, boundary value problems, delay,
stochastic and partial differential equations, symbolic differential equations
and symbolic matrices. Limits: 5000 unknowns, 3000 by 3000 eigenproblems, 200
states. Maxima is optional and only solves `math.symbolic` a second time.
Details: [numerics.md](domains/numerics.md).

## Signals and control

<!-- ops:signals -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `signals.filter` | Filter a signal. Design a digital filter and apply it to a recorded signal or a formula. | safe | python with numpy, scipy |
| `signals.pid` | PID control loop. Simulate a plant under PID control with dead time, actuator limits, sampling and a load disturbance, and report the margins. | safe | python with numpy, scipy |
| `signals.spectrum` | Spectrum. Amplitude spectrum, largest frequencies, harmonic distortion and power spectral density of a signal. | safe | python with numpy, scipy |
| `signals.system` | Linear system analysis. Bode diagram, step and impulse response, poles and zeros, and stability margins of a transfer function or state-space model. | safe | python with numpy, scipy |
<!-- /ops -->

Not supported: root locus, Nyquist and Nichols plots, LQR, observers, automatic
PID tuning, margins of systems with several inputs and outputs, nonlinear
plants, adaptive filters, spectrograms. Details:
[signals.md](domains/signals.md).

## Physics

<!-- ops:physics -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `physics.heat-1d` | Heat conduction in a slab. Steady or transient conduction through a slab, compared with the analytical solution. | safe | python with numpy, scipy |
| `physics.heat-2d` | Heat conduction in a plate. Steady or transient conduction in a rectangle with a condition on each edge. | safe | python with numpy, scipy |
| `physics.linkage` | Points and rods. Point masses joined by rigid rods in a plane: multiple pendulums, chains, four-bar linkages. | safe | python with numpy, scipy |
| `physics.mass-spring` | Masses, springs and dampers. Free or sinusoidally driven motion of masses on a line, with natural frequencies. | safe | none |
| `physics.pendulum` | Pendulum. Simple pendulum at any amplitude, with its exact period. | safe | python with numpy, scipy |
| `physics.planar-bodies` | Planar rigid bodies. Independent free bodies in a plane under gravity, constant forces and torques. | safe | python with numpy, scipy |
| `physics.projectile` | Projectile. Flight of a point mass with optional quadratic air drag. | safe | python with numpy, scipy |
| `physics.rotation-3d` | Rotation in space. Attitude of a rigid body from Euler's equations: precession, tumbling and the intermediate-axis flip. | safe | python with numpy, scipy |
<!-- /ops -->

Not supported: contact, collisions, friction, rigid 3-D mechanisms, heat
conduction in 3-D or in other shapes, properties that depend on temperature,
radiation, phase change. Details: [physics.md](domains/physics.md).

## CAD

<!-- ops:cad -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `cad.assembly` | Assembly. Parts placed by position and rotation: total mass, centre of mass and inertia, and an interference and clearance check of every pair. | safe | freecad |
| `cad.bracket` | Mounting bracket. An L-shaped bracket with a filleted corner and rows of holes, built from its dimensions, measured and exported as STEP, STL and glTF. | safe | freecad |
| `cad.measure` | Measure a STEP file. Bounding box, volume, area, mass, inertia, holes and fillets of a STEP file, with optional conversion to STL and glTF. | safe | freecad |
| `cad.measure_mesh` | Measure an STL file. Bounding box, volume, area, mass, inertia and watertightness of an STL mesh. Needs no external program. | safe | none |
| `cad.openscad` | Render an OpenSCAD program. Runs a .scad program, exports STL and measures the mesh. The program is code: it can read files and use unlimited computing. | code | openscad |
| `cad.part` | Part from primitives. One part made by adding, cutting and intersecting boxes, cylinders, tubes, spheres, cones and STEP files, with an optional edge fillet. | safe | freecad |
<!-- /ops -->

Not supported: sketches and constraints, threads, sheet metal, lofts and sweeps
of profiles, drawings, mates and motion, tolerance stacks, IGES, 3MF and FreeCAD
documents (`.FCStd` files are never opened). Details: [cad.md](domains/cad.md).

## Finite elements

<!-- ops:fem -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `fem.bracket` | Bracket strength. Builds the mounting bracket in FreeCAD, meshes its STEP file with Gmsh and finds stress and deflection with CalculiX. The base is bolted down and the load acts in the wall holes. | safe | freecad, gmsh, calculix |
| `fem.gmsh_script` | Run a Gmsh script. Meshes a .geo file. The Gmsh language can start programs (SystemCall), so this runs user code. | code | gmsh |
| `fem.mesh` | Mesh a part. Makes a tetrahedral mesh of a box, cylinder, tube or STEP part and reports its quality. | safe | gmsh |
| `fem.static` | Stress and deflection. Linear static stress in a box, cylinder, tube or STEP part, with supports and loads placed by geometry. | safe | gmsh, calculix |
| `fem.thermal` | Steady temperature. Steady heat conduction in a box, cylinder, tube or STEP part with fixed temperatures, heat input, convection and internal heating. | safe | gmsh, calculix |
<!-- /ops -->

Not supported: contact, bolt preload, plasticity, large displacement, buckling,
vibration, fatigue, thermal stress, transient heat, radiation, shells, beams,
several materials, and CalculiX decks written by the user. Details:
[fem.md](domains/fem.md).

## Fluid dynamics

<!-- ops:cfd -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `cfd.case` | Run an OpenFOAM case. Runs a case folder from the project on one processor: mesh, mesh check, solver, residuals, boundary view and VTK. The case can contain code, so agents need approval. | code | openfoam |
| `cfd.cavity` | Lid-driven cavity. Laminar flow in a square box whose lid slides, solved with OpenFOAM and compared with Ghia, Ghia and Shin (1982) at Re 100, 400 and 1000. | safe | openfoam |
| `cfd.channel` | Flow between parallel plates. Laminar flow in a plane channel (Poiseuille flow), solved with OpenFOAM and compared with the exact profile and pressure drop. | safe | openfoam |
<!-- /ops -->

Typed operations cover laminar incompressible flow in a cavity and a channel
only. Turbulence, heat transfer, compressible and multiphase flow run through
`cfd.case`, where setup and validation are the user's work. Not supported:
parallel runs, `Allrun` scripts and solvers compiled in the case. Ubuntu's
OpenFOAM 1912 package fails on cases that use some function objects. Details:
[cfd.md](domains/cfd.md).

## Electronics

<!-- ops:electronics -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `circuit.ac` | Frequency response. Small-signal gain and phase over frequency, with the peak and the -3 dB points. | safe | ngspice |
| `circuit.dc` | DC sweep. Steps a voltage or current source and solves the operating point at each value: transfer curves and I-V curves. | safe | ngspice |
| `circuit.deck` | Run a complete SPICE deck. Runs a user's own ngspice deck, control block included, and plots what it saved. A deck can run shell commands, so this needs approval. | code | ngspice |
| `circuit.import` | Read a netlist. Reads a SPICE netlist with the supported subset and lists its components, without running anything. Writes components.json for use in a study. | safe | none |
| `circuit.op` | Operating point. DC voltages, currents and power of a circuit. Capacitors are open and inductors are shorts. | safe | ngspice |
| `circuit.tran` | Transient. Voltages and currents over time, with step-response measurements when one source steps. | safe | ngspice |
| `kicad.board` | Inspect a KiCad board. Reads a .kicad_pcb file: outline, layers, footprints, nets, tracks and vias, with a picture per copper layer. KiCad is not needed. | safe | none |
| `kicad.drc` | Design rule check. Runs KiCad's design rule check on a board and lists the findings. | safe | kicad-cli |
| `kicad.erc` | Electrical rule check. Runs KiCad's electrical rule check on a schematic and lists the findings. | safe | kicad-cli |
| `kicad.schematic` | Inspect a KiCad schematic. Reads one .kicad_sch sheet: components, nets traced from wires, pins and labels, and sub-sheets. KiCad is not needed. | safe | none |
<!-- /ops -->

`kicad.drc` and `kicad.erc` are untested with a real KiCad 8 or newer; Ubuntu
24.04 packages version 7, which they refuse. Not supported: subcircuits and
behavioural sources in the safe analyses (`circuit.deck` runs them as written),
noise and Monte Carlo analysis, and editing KiCad files. Details:
[electronics.md](domains/electronics.md).

## Embedded

<!-- ops:embedded -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `arduino.build` | Compile an Arduino sketch. Compiles a sketch with Arduino CLI, offline, using a core that is already installed. Crimson never downloads cores or libraries. | code | arduino-cli |
| `avr.build` | Compile AVR firmware. Compiles the C and C++ files of a folder with avr-gcc into firmware (ELF and Intel HEX), and reports how much flash and RAM it needs. | code | avr-gcc |
| `avr.flash` | Write firmware to a board. Replaces the program on a real board through its serial bootloader with AVRDUDE, then reads it back to verify. The program that was there is lost. Fuses, lock bits and the bootloader are never touched. | hardware | avrdude |
| `avr.simulate` | Run firmware on a simulated board. Runs AVR firmware in simavr for a given simulated time, with voltages on its analog pins and text on its serial port. What the firmware prints is recorded with exact simulated times and plotted; name=value pairs become signals and metrics. | code | avr-gcc, simavr, avr-board |
| `serial.monitor` | Record a serial port. Listens to a real device on a serial port for a given time and plots the numbers it prints. It can send one line first. Opening the port restarts many Arduino boards. | hardware | none |
<!-- /ops -->

No real device was used in development: `serial.monitor` was tested with a
pseudo-terminal and `avr.flash` with a simulated bootloader. Not supported:
processors other than AVR for compiling and simulating with `avr.*`, simulated
peripherals outside the chip, and downloading Arduino cores or libraries.
Details: [embedded.md](domains/embedded.md).

## Systems and co-simulation

<!-- ops:systems -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `systems.co-simulation` | Co-simulation. Couple FMUs (or Modelica models, exported on the way) and step them together at a fixed communication step. | code | python with fmpy |
| `systems.export-fmu` | Export an FMU. Compile a Modelica model into a Functional Mock-up Unit for this platform. | code | omc |
| `systems.fmu-info` | Inspect an FMU. List the variables, units and platforms of a Functional Mock-up Unit without running it. | safe | none |
| `systems.fmu-simulate` | Simulate an FMU. Run one FMU (co-simulation or model exchange) with FMPy, with constant inputs. | code | python with fmpy |
| `systems.modelica` | Modelica simulation. Compile a Modelica model with OpenModelica, simulate it and plot its variables. | code | omc |
| `systems.motor-thermal` | DC motor with winding heating. Speed, current and winding temperature of a brushed DC motor whose resistance rises as it warms. | safe | omc |
<!-- /ops -->

Not supported: Simulink models, FMI 1.0, model exchange FMUs in
`systems.co-simulation`, step rollback, FMUs without a binary for this platform.
The Modelica Standard Library is not bundled and was not tested. Details:
[systems.md](domains/systems.md).

## Programming

<!-- ops:programming -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `cargo.build` | Build a Rust package. Compiles a Cargo package offline. Its build scripts and macros run. | code | cargo, rustc, gcc |
| `cargo.test` | Test a Rust package. Runs the unit, integration and documentation tests of a Cargo package offline. | code | cargo, rustc, gcc |
| `cc.build` | Build a C or C++ program. Compiles the C and C++ files of a folder with GCC into one program, and can run it. Lines the program prints as "@@metric name value unit" become metrics. | code | gcc |
| `cmake.build` | Build with CMake. Configures and builds a CMake project in a separate folder, and can run its tests with CTest. | code | cmake, make |
| `code.reproducible` | Check that a build is reproducible. Builds the same source twice from scratch, in two folders with separate caches, and compares the outputs byte by byte. The compiler versions are part of the run's record. | code | none |
| `go.build` | Build Go programs. Compiles a Go module with -trimpath. The programs, their sizes and hashes are the result; compile errors point at the source. | code | go |
| `go.test` | Test Go packages. Runs go vet's checks and the tests of a Go module, with statement coverage. | code | go |
| `make.build` | Run Make. Runs a target of a Makefile (use the project's test target to run its tests). | code | make |
| `python.test` | Test Python code. Runs a folder's tests with pytest or the standard library's unittest. The folder is on the import path. | code | python |
<!-- /ops -->

`code.reproducible` lists no tool because it depends on the project: it needs
the build system that it finds in the folder. Builds run offline, so
dependencies have to be vendored (Go may use the machine's module cache). Not
supported: debuggers, Meson, Bazel, Ninja, choosing Clang, cross compilers other
than Go's and AVR. Details: [programming.md](domains/programming.md).

## Data analysis

<!-- ops:analysis -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `data.describe` | Describe a table. Load a CSV or JSON table and report counts, means, spread, missing values, correlations and plots. | safe | python with numpy, scipy |
| `data.fit` | Curve fit. Fit a nonlinear model you type, such as a*exp(-x/tau) + c, with standard uncertainties and a confidence band. | safe | python with numpy, scipy |
| `data.histogram` | Histogram. Distribution of one column with a normal curve, a normality test and the standard error of the mean. | safe | python with numpy, scipy |
| `data.optimise` | Optimise a formula. Minimise or maximise a formula within ranges and constraints. | safe | python with numpy, scipy |
| `data.regression` | Linear regression. Fit a line, a polynomial or a plane, with standard uncertainties, confidence band and residuals. | safe | python with numpy, scipy |
| `data.uncertainty` | Uncertainty propagation. Combine measurement uncertainties through a formula with units, by the GUM formula and by Monte Carlo. | safe | python with numpy, scipy |
<!-- /ops -->

Not supported: errors in x, robust regression, time series models, hypothesis
tests other than normality, spreadsheets and databases (export CSV), integer
variables in `data.optimise`. Details: [analysis.md](domains/analysis.md).

## Robotics

<!-- ops:robotics -->
| Operation | What it does | Risk | Tools |
| --- | --- | --- | --- |
| `experiment.check` | Check an experiment. Read an experiment and its model, circuits, controller and materials, and say what is wrong, what is determined, what is assumed and by whom, and what nobody says. Runs nothing. | safe | none |
| `model.inspect` | Inspect a robot model. Read a URDF, SDF or MJCF file: links, joints, masses, what is missing or impossible, and a 3-D view. Runs nothing. | safe | none |
| `robot.simulate` | Simulate an experiment. Run a robot or mechanism experiment in MuJoCo with motors, sensors and a built-in controller, and play it back in 3-D. | safe | python with mujoco, numpy |
| `robot.simulate-code` | Simulate with your own controller. Run an experiment whose controller is a Python file of the project. | code | python with mujoco, numpy |
<!-- /ops -->

Needs MuJoCo, an optional Python module. An experiment file links the model,
actuators, sensors and controller ([LAB.md](LAB.md)). The built-in controllers
`diff-drive` and `quadrotor` have not been run in any study yet, and there is no
3-D view of the `scene` result in this version of the page.

## Interactive tools

These are not operations: they keep no run record.

| Tool | What it does | Who may use it | Needs |
| --- | --- | --- | --- |
| Notebook kernels | Python, Octave and Julia sessions whose variables stay between cells | The owner; agents with approval (risk: code) | The language |
| Terminal | A shell in the project folder | The owner only | Working isolation |
| Language servers | C, C++, Go, Python and Rust in the editor | The owner only | Working isolation; clangd, gopls, pylsp or rust-analyzer |
| Git | Status, diff, log, init and commit | The owner and agents | Git |

Not supported: Jupyter kernels and notebook files, and pushing to or pulling
from a Git remote.

## Result views

Plots, tables, 3-D surface meshes with colour fields and displacement, fields
on a regular grid with arrows, 2-D animation, images and text. There are no
volume or slice views of 3-D results; solver files stay with the run, so they
can be opened in ParaView, Gmsh or another program.

## From the earlier prototype

The prototype's planning canvas (wireframe designs of boxes and links) was not
carried over. Its files, `wireframe/*.json`, stay in the project and open as
text. [PROJECT-FORMAT.md](PROJECT-FORMAT.md#earlier-projects) lists what
`migrate` converts.
