# The simulation lab: design

How experiments, the physics backend, the 3-D workspace and agents fit
together. Code follows this page; change both together.

## Choices

- **Physics backend: MuJoCo 4.x** (Apache-2.0), an optional Python module like
  every other solver. It reads MJCF and URDF, runs on a CPU, handles contacts
  and articulated bodies, and gives the same numbers for the same inputs on the
  same machine. Nothing here needs a GPU. [BACKENDS.md](BACKENDS.md) has the
  comparison with other engines and simulators.
- **One engine is not the whole lab.** Circuits stay with ngspice, stress with
  Gmsh and CalculiX, flow with OpenFOAM, equations with SciPy, FMUs with FMPy.
  Experiments and study stages link them.
- **Nothing physical is guessed.** A value that decides behaviour and is not in
  the files or the experiment is an error, or is listed as an assumption that
  the experiment declares. Defaults of a solver (such as MuJoCo's density of
  1000 kg/m³) are never used silently.

## Experiment files

`experiments/<name>.json`, format `crimson-experiment/1`. It links a model, a
world, materials, actuators, sensors, control software and simulation settings.
File paths are relative to the project folder. Unknown fields are errors.
Quantities are numbers in SI, text with a unit, or equations of the experiment's
`parameters`. [EXPERIMENT-FORMAT.md](EXPERIMENT-FORMAT.md) is the reference of
every field, default and check, and of what is read from URDF, SDF and MJCF.

```json
{
  "format": "crimson-experiment/1",
  "title": "Two-link arm",
  "description": "",
  "model": {"file": "models/arm.urdf", "fixed_base": true},
  "world": {
    "gravity": [0, 0, -9.80665],
    "ground": {"friction": 0.8},
    "objects": [
      {"name": "block", "type": "box", "size": ["4 cm", "4 cm", "4 cm"],
       "pos": ["0.4 m", "0 m", "2 cm"], "mass": "0.1 kg", "friction": 0.8, "color": "#d9534f", "fixed": false}
    ]
  },
  "materials": {"al6061": {"density": "2700 kg/m^3", "youngs_modulus": "68.9 GPa", "poisson": 0.33, "yield_strength": "276 MPa", "source": "handbook value"}},
  "assume": [
    {"body": "tool", "mass": "0.15 kg", "inertia": ["1e-4 kg*m^2", "1e-4 kg*m^2", "1e-4 kg*m^2"], "reason": "not in the CAD export"}
  ],
  "actuators": [],
  "sensors": [],
  "control": {"type": "none"},
  "initial": {"joints": {"shoulder": "30 deg"}, "bodies": {"quad": {"pos": [0, 0, 0.05], "rpy": [0, 0, 0]}}},
  "simulation": {"duration": "5 s", "timestep": "1 ms", "record_rate": "50 Hz", "seed": 1, "integrator": "implicitfast"}
}
```

`model.file` is `.urdf`, `.sdf` or `.xml`/`.mjcf` (MJCF). `fixed_base` welds the
URDF or SDF root link to the world; without it the root floats, unless the file
fixes it. `size` of a box is its full edge lengths; `sphere` takes `radius`;
`cylinder` and `capsule` take `radius` and `length`.
Contacts are soft: one settles in `simulation.contact_time` (MuJoCo's `solref`,
20 ms unless the experiment says otherwise, at least two time steps). A shorter
time holds a gripped or turning body better: one that a gripper swings round at
ω on a radius r slips outwards at about `ω² r` times half of it.

### Air

Without `air` the bodies move in a vacuum, and the run says so. With it, the
bodies that it names feel quadratic drag, and a wind if there is one:

```json
"world": {"air": {"density": "1.225 kg/m^3", "wind": ["4 m/s", 0, 0], "from": "10 s", "until": "20 s",
  "drag": [{"body": "quad", "coefficient": 1, "area": "80 cm^2"}]}}
```

The force is `1/2 ρ C A |u| u` at the body's centre of mass, with `u` the wind
minus the body's velocity. It is the same from every side and has no lift and no
torque. `density` and `drag` are required; `wind` (none), `from` (the start) and
`until` (never ends) are not. Wind acts through this drag only: rotors do not
notice it. A model file with air of its own (MJCF `option density` or `viscosity`) is refused.

### Actuators

```json
{"name": "shoulder", "joint": "shoulder", "type": "dc-motor",
 "resistance": "1.1 ohm", "inductance": "0.4 mH", "torque_constant": "0.068 N*m/A",
 "gear": 100, "efficiency": 0.8, "voltage": "24 V", "current_limit": "10 A",
 "rotor_inertia": "3e-5 kg*m^2", "viscous_friction": "0.3 N*m*s/rad", "coulomb_friction": "0.2 N*m",
 "thermal": {"resistance": "4 K/W", "capacitance": "60 J/K", "ambient": "25 degC", "copper_tempco": 0.00393, "max": "120 degC"},
 "circuit": {"file": "circuits/shoulder.cir", "resistor": "Rw", "inductor": "Lw"}}
```

- `dc-motor`: on a joint. `resistance` and `inductance` may instead come from
  the named parts of `circuit`; giving both is an error if they differ.
  `torque_constant` is never taken from a netlist. The back-EMF constant equals
  the torque constant. `gear`, `voltage`, `torque_constant` and `resistance` are
  required; the rest are optional and listed as assumptions (ideal) when absent.
- `torque`: `{"name","joint","type":"torque","limit":"5 N*m"}`, an ideal torque
  source with a limit. `limit` is required.
- `rotor`: `{"name","type":"rotor","body","pos":[x,y,z],"axis":[0,0,1],
  "thrust_coefficient":"N*s^2","torque_coefficient":"N*m*s^2","spin":1|-1,
  "max_speed":"rad/s","time_constant":"s"}`: thrust `kT w²` along the axis at
  `pos` in the body frame, reaction torque `-spin kQ w²` about the axis, and a
  first-order lag on the speed.

### Sensors

Every sensor has `name`, `type` and optionally `rate` (default: every control
step). Noise defaults to zero; a sensor without any is listed as an ideal sensor
in the assumptions. Noise is drawn from the seeded generator, so a run repeats.

| type | Fields | Reading |
| --- | --- | --- |
| `encoder` | `joint`, `counts_per_rev` (hinge) or `resolution` | quantised position |
| `imu` | `body`, `pos`, `gyro_noise`, `accel_noise`, `gyro_bias`, `accel_bias` | gyro (rad/s) and specific force (m/s²) in the body frame |
| `lidar` | `body`, `pos`, `rays`, `fov`, `min_range`, `max_range`, `noise`, `dropout` | ranges in the body's x-y plane |
| `depth` | `body`, `pos`, `rpy`, `width`, `height`, `fovy`, `max_range`, `noise` | depth image by ray casting; looks along the sensor's +x, z up |
| `gps` | `body`, `noise`, `vertical_noise` | world position |
| `barometer` | `body`, `noise`, `bias` | altitude |
| `force-torque` | `body`, `noise_force`, `noise_torque` | force and torque that the parent applies to `body` |

### Control

`control` is `{"type": ID, "rate": "200 Hz", ...}`. Built-in types are `none`,
`hold`, `joint-trajectory`, `diff-drive`, `quadrotor` and `python`
(`"file": "control/mine.py"`, which runs user code and so needs
`robot.simulate-code`).

`quadrotor` flies any body with four or more upward rotors: a cascade of
position, velocity, attitude and rate control, a mixer that keeps roll and pitch
when the rotors run out of thrust, and an estimator. `"state": "sensors"` (the
default) gives it only the `imu`, `gps` and `barometer` of the experiment, which
an error-state extended Kalman filter turns into position, velocity, attitude and
sensor biases; `"state": "truth"` is an assumption of the run. Its report has the
error of the estimate against the truth, and the poles of the linear design with
the rotors' lag. `attitude_steps` compares a step with that design. The fields
are described at the top of `controllers/quadrotor.py`, and
`examples/quadcopter/README.md` has the derivations and measured results.

### Stages

A study may chain more work after its own operation:

```json
"then": [
  {"id": "stress", "title": "Upper arm stress", "operation": "fem.static",
   "params": {"geometry": {}}, "from": [{"param": "loads[0].force", "stage": "sim", "metric": "peak_elbow_force"}],
   "checks": []}
]
```

The study's own run is the stage `sim`. Each stage is an ordinary run with its
own record; `from` copies a metric (with its unit) of an earlier stage into a
parameter. This is one-way coupling and says so in the parent run. Two-way
coupling of motor electronics, heat and motion happens inside `robot.simulate`.

## Operations

| ID | Risk | Needs | Does |
| --- | --- | --- | --- |
| `model.inspect` | safe | none | Reads URDF, SDF or MJCF: links, joints, masses, what is missing or impossible, suggested masses, 3-D view |
| `experiment.check` | safe | none | Validates an experiment and everything it links; says what is determined, what is assumed and by whom, and what nobody says |
| `robot.simulate` | safe | Python with mujoco, numpy | Runs an experiment with a built-in controller |
| `robot.simulate-code` | code | the same | The same with the experiment's Python controller |

The first two succeed when they could read the file, also when they found
errors: the findings are the result. `errors`, `ready` and `verdict` are metrics
for checks, problems with a file and line are the run's diagnostics, and tables
list the rest. `model.inspect` takes `file`, and optionally `pose` (a list of
`{"joint", "position"}`), `density` for suggestions and `links` to report
positions of. `experiment.check` takes `experiment` and `overrides`.

`robot.simulate` parameters: `experiment` (file), `duration`, `timestep`,
`seed` (optional overrides), and `overrides`: a list of
`{"name": "control.kp", "value": 40}` that replaces values in the experiment, so
sweeps and optimisation work on any value: `overrides[control.kp].value`.
Names are dotted paths; list items are picked by their `name`.

Files that an experiment refers to (model, meshes, circuits, controller) are
inputs of the run: copied, hashed and covered by approvals.

## Scene view

Result view type `scene`, a 3-D playback in metres, z up. `op.Scene` in Go.

```json
{"type": "scene", "title": "Motion", "scene": {
  "unit": "m",
  "time": [0.0, 0.02],
  "bodies": [
    {"name": "upper", "parent": "base", "mass": 1.2, "inertia": [0.01, 0.01, 0.002], "com": [0, 0, 0.15],
     "info": {"mass": "declared in models/arm.urdf"},
     "pos": [x,y,z, x,y,z], "quat": [w,x,y,z, w,x,y,z],
     "geoms": [{"type": "box", "size": [hx,hy,hz], "pos": [0,0,0], "quat": [1,0,0,0], "rgba": [0.7,0.2,0.2,1], "role": "visual",
                "mesh": {"positions": [], "triangles": []}}]}
  ],
  "joints": [{"name": "elbow", "type": "hinge", "body": "upper", "anchor": [0,0,0], "axis": [0,1,0],
              "range": [-2.5, 2.5], "q": [0.1, 0.2], "force": [1.0, 1.1], "limit": 20}],
  "contacts": {"index": [0, 0, 1], "points": [x,y,z, fx,fy,fz]},
  "rays": [{"name": "lidar", "index": [0, 90, 180], "segments": [x0,y0,z0, x1,y1,z1], "hit": [1, 0]}],
  "markers": [{"name": "waypoint 1", "pos": [1,0,0], "radius": 0.05, "rgba": [0.2,0.7,0.3,0.8]}],
  "paths": [{"name": "reference", "points": [x,y,z, x,y,z], "rgba": [0.5,0.5,0.5,1]}],
  "images": [{"name": "depth", "width": 64, "height": 48, "times": [0.0, 0.2], "data": [[0..255, width*height values], []], "min": 0, "max": 5, "unit": "m"}]
}}
```

- `size` follows MuJoCo: box half-extents `[x,y,z]`; sphere `[r]`; capsule and
  cylinder `[r, half length]` along the geom's z; ellipsoid `[rx,ry,rz]`; plane
  `[half x, half y]` (0 means large); mesh uses `mesh` in geom coordinates.
- `pos` and `quat` of a body are its world pose, flat, one per time. A body that
  never moves may give one pose only.
- `joints[].anchor` and `axis` are in the child body's frame. Joint types:
  `hinge`, `slide`, `ball`, `free`. `range` is absent when unlimited. `q` is in
  rad or m.
- `contacts.index` has `len(time)+1` entries; frame `k` has points
  `index[k] .. index[k+1]`, six numbers each: position and the force on the
  second body in world axes. `rays[].index` works the same over segments.
- `role` is `visual`, `collision` or `both`. A shape of an MJCF file that collides
  is `both`, except in MuJoCo's hidden groups (above 2). The page draws markers
  see-through, so that they do not hide what has reached them.
- A scene with one time is a static model (an inspection).

## Live telemetry

A solver script may print `@@sample {"t": 1.23, "v": {"joint.elbow": 0.5}}`.
Crimson keeps the samples in the run's `telemetry.jsonl`, sends them to open
pages as `telemetry` events and returns them from the `telemetry` action. The
values are a preview while a run is active; the result's plots are the record.

## Python runtime

`internal/adapters/robotics/` holds the MuJoCo runtime, written next to the
script in the run folder. A controller is a class in
`controllers/<type>.py`:

```python
class Controller:
    def __init__(self, ctx):   # ctx: cfg (the control object), model, data, dt,
        ...                    # actuators {name: Actuator}, rng, markers(), path()
    def update(self, t, obs):  # obs: {sensor name: latest reading}, and "truth"
        return {"shoulder": 3.1}          # per actuator name: a command
    def finish(self, out):     # optional: extra metrics and plots
        ...
```

Commands mean: volts for `dc-motor`, N·m for `torque`, rad/s for `rotor`. The
runtime clips them to the actuator's limits and records both. A controller that
needs the model's dynamics (inverse dynamics, Jacobians) uses `ctx.model` and
`ctx.data` copies, never the truth as a sensor unless its `cfg` says
`"state": "truth"`, which is then an assumption of the run.
