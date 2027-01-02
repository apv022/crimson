---
name: robotics-simulation
description: Simulate robots and mechanisms with Crimson in MuJoCo and prove the result. Use it to import a URDF, SDF or MJCF model and find missing masses, to write an experiment with motors, sensors and a controller, to check holding torque, current, heat or tracking error against a formula, to sweep a payload or a gain, to pass a joint load on to a stress analysis, to read joint angles, currents and body positions of a run, and to report it. Not for circuits alone, stress alone or fluid flow.
---

# Robotics simulation

A model file says what the robot is. An experiment file adds the world, motors,
sensors, control and settings. A study runs an experiment and holds the checks.
Nothing missing is filled in silently: you get an error that names it.

Every command below is a Sol action, `sol do crimson.ACTION --json --args JSON`. The
MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON` take the same JSON.
Answers are short; `"full": true` gives everything.

## Look up what you need

```sh
sol do crimson.file_format --json --args '{"format": "experiment"}'      # the outline: parts, types, units
sol do crimson.file_format --json --args '{"format": "experiment", "part": "actuators.dc-motor,sensors.encoder,control.joint-trajectory"}'
sol do crimson.capability --json --args '{"operation": "robot.simulate"}'  # input schema and metrics
sol do crimson.actions --json --args '{"name": "run"}'                    # sweep, optimize, checks, then
```

All of them are JSON Schema. The example below needs none of them.

## Steps

1. `project_create`, or find the project with `projects`.
2. Put the model in `models/` with `write_file` (meshes as `base64`). Inspect it:
   operation `model.inspect`.
3. Write `experiments/NAME.json`. Check it: operation `experiment.check`. Repeat
   until `ready = 1`, and read view 1, which says what decides the result.
4. `save_study` with checks. Work out each reference value yourself, and name the
   formula in `source`, before you look at the result.
5. `run` with `wait` (at most 55 s). Still running? `get_run` with `wait`.
6. Read curves with `samples`. Compare with `compare`. Write up with `report`.

## Example: a motor lifts a bar with a load

A bar of 1 kg, 0.5 m long, turns about one end and carries a load at its tip.

```xml
<?xml version="1.0"?>
<robot name="lever">
  <link name="base"/>
  <link name="bar">
    <inertial>
      <origin xyz="0.25 0 0"/><mass value="1"/>
      <inertia ixx="0.0002" iyy="0.0209" izz="0.0209" ixy="0" ixz="0" iyz="0"/>
    </inertial>
    <visual><origin xyz="0.25 0 0"/><geometry><box size="0.5 0.03 0.03"/></geometry></visual>
  </link>
  <link name="load"><visual><geometry><sphere radius="0.03"/></geometry></visual></link>
  <joint name="tip" type="fixed"><parent link="bar"/><child link="load"/><origin xyz="0.5 0 0"/></joint>
  <joint name="pivot" type="revolute">
    <parent link="base"/><child link="bar"/>
    <origin xyz="0 0 1"/><axis xyz="0 -1 0"/>
    <dynamics damping="0.01" friction="0"/>
    <limit lower="-1.6" upper="1.6" effort="30" velocity="10"/>
  </joint>
</robot>
```

`model.inspect` reports one error: `body load: has a shape and moves with the
model but has no mass`. The experiment declares it, with a reason:

```json
{
  "format": "crimson-experiment/1",
  "title": "Motor lifts a bar",
  "parameters": {"load": "0.5 kg", "radius": "3 cm"},
  "model": {"file": "models/lever.urdf", "fixed_base": true},
  "world": {"gravity": [0, 0, -9.80665]},
  "assume": [{"body": "load", "mass": "= load",
    "inertia": ["= 0.4*load*radius^2", "= 0.4*load*radius^2", "= 0.4*load*radius^2"],
    "reason": "a solid ball of 3 cm radius"}],
  "actuators": [{"name": "motor", "joint": "pivot", "type": "dc-motor", "resistance": "1.1 ohm",
    "torque_constant": "0.068 N*m/A", "gear": 50, "voltage": "24 V", "current_limit": "8 A"}],
  "sensors": [{"name": "encoder", "type": "encoder", "joint": "pivot", "counts_per_rev": 65536}],
  "control": {"type": "joint-trajectory", "rate": "500 Hz", "mode": "computed-torque", "bandwidth": "4 Hz",
    "settle": "1 s", "tool": "load", "equivalent_load": {"joint": "pivot", "lever": "0.5 m"},
    "waypoints": [{"time": "0 s", "joints": {"pivot": "-60 deg"}}, {"time": "1 s", "joints": {"pivot": "0 deg"}}]},
  "initial": {"joints": {"pivot": "-60 deg"}},
  "simulation": {"duration": "3 s", "timestep": "1 ms", "record_rate": "100 Hz", "seed": 1}
}
```

Text that starts with `=` is an expression of the `parameters`. The study:

```json
{
  "format": "crimson-study/1", "title": "Lift the load", "operation": "robot.simulate",
  "params": {"experiment": "experiments/lift.json"},
  "checks": [
    {"name": "Holding torque", "metric": "hold_pivot_torque", "op": "within", "value": "4.9033 N*m",
     "tolerance": "0.2 %", "source": "Statics: g (1 kg * 0.25 m + 0.5 kg * 0.5 m)"},
    {"name": "Holding current", "metric": "final_motor_current", "op": "within", "value": "1.4422 A",
     "tolerance": "0.5 %", "source": "Torque over kT times gear: 4.9033/(0.068*50)"},
    {"name": "On the path", "metric": "tool_error_max", "op": "<=", "value": "2 mm", "source": "Design goal"}
  ]
}
```

With these three in files:

```sh
sol do crimson.project_create --json --args '{"name": "Lever"}'
sol do crimson.write_file --json --project Lever --path models/lever.urdf --text "$(cat lever.urdf)"
sol do crimson.write_file --json --project Lever --path experiments/lift.json --text "$(cat lift.json)"
sol do crimson.run --json --args '{"project": "Lever", "operation": "experiment.check", "params": {"experiment": "experiments/lift.json"}, "wait": 50}'
sol do crimson.save_study --json --project Lever --study lift --definition "$(cat study.json)"
sol do crimson.run --json --args '{"project": "Lever", "study": "lift", "wait": 50}'
```

Expect `hold_pivot_torque` 4.90332 N*m, `final_motor_current` 1.44215 A and
`tool_error_max` below 0.1 mm. It computes in well under a second.

## Sweep

Put the value in `overrides` once, then sweep it by its name:

```sh
sol do crimson.run --json --args '{"project": "Lever", "operation": "robot.simulate", "wait": 50,
  "params": {"experiment": "experiments/lift.json", "overrides": [{"name": "parameters.load", "value": "0.5 kg"}]},
  "sweep": {"param": "overrides[parameters.load].value", "values": ["0.5 kg", "1 kg", "2 kg", "3 kg"]}}'
sol do crimson.get_run --json --args '{"project": "Lever", "run": "RUN", "metrics": "hold_pivot_torque"}'
```

Expect 4.90332, 7.35499, 12.2583 and 17.1616 N*m: g (0.25 m * 1 kg + 0.5 m * load).
The names are paths in the experiment: `control.bandwidth`,
`actuators.motor.resistance`, `simulation.timestep`. The model file, the
controller type and the controller file cannot be overridden.

## Pass a load on to a stress analysis

`then` in a study, or in `run`, runs further operations. `from` copies a metric into a
parameter that already has a nominal value. This study adds to the one above:

```json
"then": [{"id": "stress", "operation": "fem.static",
  "params": {"geometry": {"shape": "box", "length": "500 mm", "width": "30 mm", "height": "30 mm"},
    "material": {"name": "aluminium_6061"}, "supports": [{"on": "side", "side": "x_min"}],
    "loads": [{"name": "tip", "kind": "force", "on": "side", "side": "x_max", "force": [0, 0, "10 N"]}],
    "mesh": {"size": "10 mm"}, "probes": [{"name": "wall", "point": ["100 mm", "15 mm", "30 mm"]}],
    "stress_exclusion": "15 mm"},
  "from": [{"param": "loads[tip].force.2", "stage": "sim", "metric": "equivalent_tip_load"}]}]
```

Expect `equivalent_tip_load` 9.864 N (statics gives 9.807 N, the motion adds the
rest) and `wall_sxx` -0.8768 MPa; the beam formula F*400*15/67500 mm gives 0.8768.
The coupling is one way: the bar stays rigid in the simulation. A study with
stages cannot sweep.

## Read a run

```sh
sol do crimson.samples --json --args '{"project": "Lever", "run": "RUN"}'      # what there is, with extremes
sol do crimson.samples --json --args '{"project": "Lever", "run": "RUN", "channels": "Motor currents/motor, load.z", "points": 20}'
sol do crimson.samples --json --args '{"project": "Lever", "run": "RUN", "channels": "pivot", "from": 0.5, "to": 1}'
sol do crimson.compare --json --args '{"project": "Lever", "runs": ["RUN1", "RUN2"]}'      # metrics that differ
sol do crimson.report --json --args '{"project": "Lever", "title": "Lift", "notes": "What I found", "runs": ["RUN1", "RUN2"]}'
```

- `samples` works while the job runs: it then reads the live telemetry, a preview
  that arrives a few times per second of computing.
- Rows are real samples, evenly spaced. The extremes in `channels` are of all samples.
- The report holds checks with their sources, plots, a still of the last pose,
  poses, parameters, assumptions and input hashes. It is HTML, and Markdown with
  the figures beside it.

## Long jobs

`run` without `wait` returns at once. The job belongs to the Crimson server or
the Sol app and goes on when you, the phone or the connection are gone. If Crimson
itself stops, the run is `interrupted`, never `succeeded`: use `retry`.

## Your own controller

`"control": {"type": "python", "file": "control/mine.py", "rate": "200 Hz"}` needs the
operation `robot.simulate-code`. The owner must approve it:

```json
{"approval": "ap-...", "status": "pending"}
```

Poll `approval` with that id; its `run` is the result. The approval covers the exact
files. Any change to the controller, the model or the experiment voids it, so
finish editing first. The controller has no network and sees only the run's inputs.
Prefer a built-in controller: `hold`, `joint-trajectory`, `diff-drive`, `quadrotor`. Each
says what it takes: `file_format` with the part `control.hold`, and so on.

## Before you trust it

- Checks with a formula pass, and `mechanical_energy_change` fits the work done.
- Halve `simulation.timestep` with an override. What matters must hardly move.
- `motor_at_limit` is 0, or you say that the drive was saturated.
- Read the warnings and the lines `assumes:`, and repeat in your answer the ones that matter.
- The same inputs and seed give the same numbers on the same computer.

## Limits

Rigid bodies and soft contacts. A block that should stick creeps slowly. Gear play,
flexible links and cable forces are not modelled. A sensor without noise values is
ideal, and the run says so. At most a day of simulated time and 50 million steps.

## When it fails

| Message | Do |
| --- | --- |
| has no mass, has a mass but no inertia | add `<inertial>` to the model, or `assume` with a reason you can defend. Do not invent a value: ask |
| `torque_constant: is required` | it is on the motor's data sheet; a schematic never holds it |
| unknown field, unknown parameter, must be one of | the message lists what is known there; `file_format` and `capability` have the schema |
| control has no "x" to replace | the override's path is wrong |
| parameter path ... no item | put the item in `overrides` first |
| more than 50 million steps | shorten `duration` or raise `timestep` |
| can give ... above the joint's effort limit | lower `current_limit`, or accept the warning |
| Python with mujoco, numpy is not available | the owner installs them (the `tools` action says how) |

The stress analysis itself: skill `finite-elements`. A motor's circuit: skill `electronics`.
Control design before the simulation: skill `signals-controls`. Parts: skill `cad`.
