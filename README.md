# Crimson

Crimson is an engineering workbench that runs on your own computer. It drives
established open-source solvers, keeps every run with its inputs and solver
versions, and gives people and agents the same commands. Projects are plain
folders. There is no account and no telemetry.

Status: version 0.2.0-dev, in development, Linux only. Nothing has been released.

![A cantilever study: parameters on the left, stress and checks on the right](docs/screenshots/study.png)

## What it covers

76 operations in twelve domains. Each one has typed parameters with units and
documented limits.

| Domain | Solvers |
| --- | --- |
| Mathematics, signals and control, physics, data analysis | Python with NumPy, SciPy and SymPy; Octave, Julia and Maxima |
| Electronics | ngspice; KiCad files |
| CAD | FreeCAD, OpenSCAD |
| Finite elements | Gmsh, CalculiX |
| Fluid dynamics | OpenFOAM |
| Embedded | avr-gcc, simavr, AVRDUDE, Arduino CLI |
| Systems and co-simulation | OpenModelica, FMPy |
| Programming | GCC, Make, CMake, Go, Cargo, pytest |
| Robots and mechanisms: URDF, SDF and MJCF, motors, sensors, controllers | MuJoCo |

The solvers are optional and installed by you. An operation whose tool is
missing says which one it needs. [Capabilities](docs/CAPABILITIES.md) lists
every operation and what is not supported.

## Quick start

Needs [Go](https://go.dev/dl/) 1.27.5 or newer and Make. On Ubuntu 24.04:

```sh
sudo apt install bubblewrap ngspice     # isolation, and the solver of this example
make headless                           # builds dist/crimson
install -Dm755 dist/crimson ~/.local/bin/crimson

crimson new tour --example rlc          # creates ~/Crimson/tour
crimson run step-response -p tour       # runs it and checks the result
```

The run ends with its metrics and checks:

```text
  overshoot          60.4692      %
  ringing_frequency  4969.52      Hz
  ...
  check overshoot: pass (expected within 60.4679 % ± 0.5 %, got 60.47 %)
```

To use the interface, run `crimson serve` and open the link it prints. For a
window of its own, build `make desktop` and run `dist/crimson-desktop app`.

[Install](docs/INSTALL.md) covers the desktop build, servers, Sol, agents and
the other solvers.

## What runs where

One program does all of this, and everything uses the same projects and the same
commands.

| | Command | Use |
| --- | --- | --- |
| Desktop window | `crimson app` | A native window with the system's WebKitGTK. Needs the desktop build |
| Headless server | `crimson serve` | The same interface in a browser, on this computer or over SSH or a VPN |
| [Sol](https://github.com/apv022/sol) app | `crimson sol-install DIR` | The same interface from your own paired devices |
| Command line | `crimson run`, `crimson do ACTION` | Scripts and quick runs, with or without a server |
| Agents | `crimson mcp`, `sol do crimson.*`, or HTTP with a token | Safe operations run at once; running code, hardware and deleting wait for your approval. You set a level, projects and limits for each agent ([what agents can reach](docs/AGENT-ACCESS.md)) |

Solvers always run on the computer that runs Crimson, as separate programs in a
sandbox without network access.

![A bracket strength run with its stress plot](docs/screenshots/run.png)

![A lid-driven cavity at Reynolds number 1000, with its checks](docs/screenshots/cavity.png)

An agent asks before it runs code:

![A request from an agent to run a script, with the script shown](docs/screenshots/approvals.png)

The native window:

![The desktop window with the list of projects](docs/screenshots/window.png)

| Dark mode | Phone |
| --- | --- |
| ![A double pendulum run in dark mode](docs/screenshots/dark.png) | <img src="docs/screenshots/phone.png" alt="An RLC step response on a phone-sized screen" width="260"> |

## Examples

`crimson new NAME --example ID` makes a copy to work in. Every check in them
names its reference: a formula, a published benchmark or a stated design goal.

| ID | Shows | Needs |
| --- | --- | --- |
| [`linear-system`](examples/linear-system) | A loaded spring chain: displacements, frequencies, conditioning | NumPy, SciPy |
| [`oscillator`](examples/oscillator) | Masses and springs, pendulums, a tumbling body | NumPy, SciPy for most studies |
| [`heat-conduction`](examples/heat-conduction) | A slab, and the NAFEMS T4 benchmark | NumPy, SciPy |
| [`curve-fit`](examples/curve-fit) | NIST reference fits and their uncertainty | NumPy, SciPy |
| [`rlc`](examples/rlc) | Step and frequency response of a series RLC circuit | ngspice |
| [`bracket`](examples/bracket) | From dimensions to a checked solid to stress | FreeCAD, Gmsh, CalculiX |
| [`cantilever`](examples/cantilever) | Deflection against beam theory, mesh convergence | Gmsh, CalculiX |
| [`cavity`](examples/cavity) | Lid-driven cavity against published results | OpenFOAM |
| [`serial`](examples/serial) | Sensor firmware on a simulated Arduino Uno | avr-gcc, simavr, GCC |
| [`co-simulation`](examples/co-simulation) | A motor and its warming winding, as one model and as two | OpenModelica, FMPy |
| [`robot-arm`](examples/robot-arm) | Holding torque, motor heat, a block picked up by friction, and a chain from netlist to stress | MuJoCo; ngspice, Gmsh and CalculiX for the chain |
| [`mobile-robot`](examples/mobile-robot) | A rover with odometry, gyro drift, a course with lidar, and the steepest slope | MuJoCo |
| [`quadcopter`](examples/quadcopter) | Hover, steps, wind and a flight on simulated sensors, and where control is lost | MuJoCo |
| [`model-import`](examples/model-import) | One mechanism in three formats, and a model with missing masses | MuJoCo for some studies |

All 88 studies in them ran without a failed check on the development machine
(Ubuntu 24.04, 1 January 2027).

![A rover in its course, with lidar rays](docs/screenshots/lab-rover-dark.png)

## Documentation

- [Install](docs/INSTALL.md)
- [Capabilities](docs/CAPABILITIES.md), and notes per domain in
  [docs/domains](docs/domains)
- [Experiment files](docs/EXPERIMENT-FORMAT.md) and [independent checks of the
  simulation](docs/verification/simulation.md)
- [Security](docs/SECURITY.md): what agents can do, the sandbox, and known gaps
- [Test report](docs/TEST-REPORT.md): what was run and what was not
- [Measurements](docs/BENCHMARKS.md) against the earlier version
- [Project format](docs/PROJECT-FORMAT.md), including projects from earlier
  versions
- [Architecture](docs/ARCHITECTURE.md), [HTTP API](docs/API.md) and
  [adding a solver](docs/ADAPTERS.md)
- [Software bill of materials](docs/SBOM.md) and
  [third-party notices](THIRD-PARTY-NOTICES.md)
- [AGENTS.md](AGENTS.md) and [HANDOFF.md](HANDOFF.md) for anyone continuing the
  work
- [Notes on the earlier prototype](docs/prototype), which describe code that is
  no longer here

## From the earlier prototype

The Electron prototype is in the history at commit `cf604ce`. Its projects open
as they are, and `crimson do migrate` adds studies for old circuits, scenes and
models. Its planning canvas (wireframe designs) was not carried over; those JSON
files stay readable as text.

## License

[AGPL-3.0](LICENSE) (`crimson licenses` prints it with the third-party notices). The solvers have their own licences and are not part of
Crimson.
