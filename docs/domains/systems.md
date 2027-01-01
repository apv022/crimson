# Systems: Modelica and FMI

Package `internal/adapters/systems`. Example project: `examples/co-simulation`.
Skill: `skills/system-modelling`.

## Operations

| Operation | What it does | Risk |
| --- | --- | --- |
| systems.motor-thermal | DC motor with winding heating, a Modelica model generated from numbers | safe |
| systems.fmu-info | variables, units, interfaces and platforms of an FMU; reads its XML and file names only, in Go | safe |
| systems.modelica | compile and simulate a class of a project `.mo` file, change parameters, plot variables | code |
| systems.export-fmu | compile a class into an FMU, FMI 2.0 or 3.0, co-simulation and/or model exchange | code |
| systems.fmu-simulate | run one FMU with constant inputs through FMPy | code |
| systems.co-simulation | couple FMUs or `.mo` models at a fixed step, Gauss-Seidel or Jacobi | code |

Modelica can call external C, and an FMU is native code, so those operations
need the owner's approval when an agent asks. They run in the sandbox like
every solver.

## Not supported

- The Modelica Standard Library is not bundled and was not tested: the
  library server was out of reach on the test machine. A library kept as a
  folder with `package.mo` in the project can be named in `libraries`; that
  was tested with a small library of our own.
- Runs are offline, so OpenModelica cannot download libraries by itself.
- Co-simulation: real-valued ports only, fixed step, inputs held constant
  within a step (first-order coupling), no step rollback, no FMI 3.0 clocks or
  events, no model exchange FMUs, no FMI 1.0.
- FMUs that only carry sources, or binaries for another platform.
- Simulink models and proprietary Modelica libraries.

## Tested with

| Tool | Version | Licence |
| --- | --- | --- |
| OpenModelica (conda-forge) | 1.28.0 | OSMC-PL |
| FMPy (PyPI) with NumPy 2.6.0, Python 3.12.3 | 0.3.32 | BSD-2-Clause |

FMUs tested are the ones OpenModelica exports: FMI 2.0 co-simulation and model
exchange, FMI 3.0 co-simulation. No FMU from another tool was tested.

## Install

OpenModelica is not in Ubuntu 24.04. With micromamba, on Ubuntu or Arch:

```sh
micromamba create -p ~/.local/share/crimson/modules/omc -c conda-forge openmodelica
python3 -m venv ~/.local/share/crimson/modules/systems
~/.local/share/crimson/modules/systems/bin/pip install fmpy
```

Or set `CRIMSON_OMC` to an existing `omc`. OpenModelica needs a C compiler;
the conda package brings one.

## Upstream documentation

- https://www.openmodelica.org/doc/OpenModelicaUsersGuide/latest/scripting_api.html
- https://fmi-standard.org/docs/3.0
- https://pypi.org/project/FMPy/

## Short pulses

`dassl` (the default for `systems.modelica`) and model-exchange FMUs are held to
steps of a thousandth of the time span, so that they do not pass over a short
pulse. OpenModelica 1.28 ignores that limit for `ida` and `cvode`.
