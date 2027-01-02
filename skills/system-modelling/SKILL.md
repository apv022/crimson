---
name: system-modelling
description: Simulate systems of coupled components with Crimson using Modelica (OpenModelica) and FMI. Use to simulate a .mo model, change its parameters, inspect or run an FMU, export a model as an FMU, or couple a mechanical, electrical and thermal model in a co-simulation; also for a ready-made DC motor with winding heating. Not for Simulink files or 3-D geometry.
---

# System modelling

## Pick an operation

| Task | Operation | Approval |
| --- | --- | --- |
| DC motor speed, current and winding temperature | `systems.motor-thermal` | no |
| What is in this FMU? | `systems.fmu-info` | no |
| Simulate a Modelica class | `systems.modelica` | yes |
| Make an FMU | `systems.export-fmu` | yes |
| Run one FMU | `systems.fmu-simulate` | yes |
| Couple several components | `systems.co-simulation` | yes |

A Modelica file can call C and an FMU is native code. When an agent asks, the
answer is `"status": "pending"` with an approval id: tell the owner what will
run, then poll the `approval` action. Look at an FMU you did not make with
`systems.fmu-info` first. That reads its XML only; it does not show that the
FMU is harmless.

## Run

`sol do crimson.capability --operation systems.co-simulation --json` gives the input schema and the metrics.
Commands are Sol actions. The MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON`
take the same JSON.

```sh
sol do crimson.project_create --json --args '{"name": "Cosim", "example": "co-simulation"}'
sol do crimson.run --json --args '{"project": "Cosim", "study": "one-model", "wait": 50}'
sol do crimson.run --json --args '{"project": "Cosim", "study": "coupled", "wait": 50}'
sol do crimson.run --json --args '{"project": "Cosim", "operation": "systems.motor-thermal", "wait": 50, "params": {
  "load": "0.1 N*m", "duration": "3000 s"}}'
sol do crimson.run --json --args '{"project": "Cosim", "operation": "systems.export-fmu", "wait": 50, "params": {
  "file": "models/oscillator.mo", "model": "Oscillator"}}'
sol do crimson.run --json --args '{"project": "Cosim", "operation": "systems.co-simulation", "wait": 50, "params": {
  "components": [{"name": "motor", "file": "models/motor.mo", "model": "Motor"},
                 {"name": "winding", "file": "models/winding.mo", "model": "Winding"}],
  "connections": [{"from": "motor.loss", "to": "winding.loss"},
                  {"from": "winding.temperature", "to": "motor.temperature"}],
  "stop": "1500 s", "step": "1 s"}}'
```

`file` may be a `.mo` (exported on the way, a few seconds each) or a `.fmu`.
Change parameters with `"set": [{"name": "V", "value": 24}]`, in the unit the
model declares. Connect outputs to inputs only.

## Outputs

`final_`, `min_` and `max_` metrics per variable (dots become underscores:
`final_winding_temperature`), one plot per unit, and `result.csv`.
Compiler errors come back as diagnostics with file and line.

## Before trusting a co-simulation

1. Start well below the fastest time constant. Inputs are held during a step,
   so a short burst inside one step is missed.
2. Halve `step`. The change should halve too; if not, the step is too long.
3. Where you can, compare with one model of the whole system, or a steady
   balance worked out by hand.
4. Read the warnings: a connection between different units is reported, not
   converted.

## Known answers

| Study in `examples/co-simulation` | Expected |
| --- | --- |
| one-model | `final_temperature` 36.6824 degC, `final_speed` 197.838 rad/s |
| coupled | `final_winding_temperature` 36.6824 degC within 0.001 K |
| oscillator | `final_x` as in the closed form, within 0.001 mm |
| coupling-step | `convergence_order` about 0.92 (theory: 1) |

## Limits

The Modelica Standard Library is not included and was not tested. Put library
folders in the project and list them in `libraries`. Co-simulation is fixed
step, real values only, FMI 2.0 and 3.0.

## When it fails

| Message | Do |
| --- | --- |
| OpenModelica is not available | see `docs/domains/systems.md` |
| Class ... not found in scope | check the full class name, and `libraries` |
| the model has no variable or parameter called | the name in `set` is misspelled or final |
| is local, not an output | declare the variable as an output in the model |
| has no binary for this platform | get an FMU built for this system |
