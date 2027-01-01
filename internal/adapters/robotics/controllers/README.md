# Controllers

A controller is a class `Controller` in `controllers/<type>.py`, with `-`
written as `_` in the file name: `joint-trajectory` loads `joint_trajectory.py`.
`python` loads the experiment's own file instead (only in
`robot.simulate-code`). `base.py` is the code behind this page.

```python
class Controller:
    def __init__(self, ctx):        # raise ValueError for a bad cfg: it becomes the run's error
        self.ctx = ctx
    def update(self, t, obs):       # called at the control rate, first at t = 0
        return {"shoulder": 3.1}    # actuator name: command
    def finish(self, out):          # optional, once after the last step
        out.metric("rms_error", 0.01, "rad", "RMS tracking error")
```

Everything is in SI: rad, m, s, N, N·m, V, A, kg. Quaternions are w, x, y, z.
Arrays are NumPy arrays; copy one before you keep it or change it.

## Order of one step at time t

1. The state at `t` is known. Sensors that are due take a reading of it.
2. On a control step, `update(t, obs)` is called.
3. Commands are clipped and held until the next control step. Electrics, rotor
   lag and motion advance by one time step `ctx.dt`.

## update's return value

A dict (or `None` to change nothing). An actuator that is left out keeps its
last command. Command units: V for `dc-motor`, N·m (N on a slide) for `torque`,
rad/s for `rotor`. Values are clipped to `±limit` (rotor: `0..limit`). `None`
as a command switches the actuator off: a motor coasts with open terminals,
which is not the same as 0 V, which brakes it. All actuators start off. An
unknown name or a value that is not finite stops the run.

## obs

`obs[sensor name]` is the latest reading (held between samples):

| Sensor | Reading |
| --- | --- |
| `encoder` | `float`, position in rad (or m), quantised |
| `imu` | `{"gyro": [3], "accel": [3]}` in the sensor frame (the body's axes); at rest and level `accel` is `[0, 0, +9.81]` |
| `lidar` | ranges, one per angle in `ctx.sensors[name].angles` (rad from the body's +x towards +y). `inf`: no return; `-inf`: closer than `min_range`; `nan`: dropped out |
| `depth` | array `[height, width]`, distance along the optical axis, `inf`: no return. Row 0 is the top, column 0 the left |
| `gps` | `[x, y, z]` in the world |
| `barometer` | `float`, altitude in m |
| `force-torque` | `{"force": [3], "torque": [3]}` that the parent applies to the body, in the body's axes |

The accelerometer and force-torque readings are those of the step that just
ended (one `ctx.dt` old), because the acceleration at `t` depends on the command.

`obs["truth"]` is a `Truth` (below) when the control object says
`"state": "truth"`; the run then lists that as an assumption. Otherwise using it
raises an error.

## ctx

| Member | What it is |
| --- | --- |
| `cfg` | the experiment's `control` object, quantities as SI numbers |
| `dt`, `control_dt` | time step, time between `update` calls (s) |
| `duration` | length of the run (s) |
| `seed`, `rng` | the seed; a seeded `numpy` generator of the controller's own |
| `gravity` | gravity vector `[3]` |
| `actuators` | `{name: Actuator}` |
| `sensors` | `{name: Sensor}` |
| `joints` | `{name: Joint}`: every hinge and slide joint |
| `truth` | the true state, for `finish` and for error plots only. Feeding it to a command without `"state": "truth"` is cheating |
| `model`, `data` | a copy of the MuJoCo model and a scratch `MjData`. Change them freely; the simulation does not see it |
| `markers(name, pos, radius=0.03, rgba=(...))` | adds a marker to the 3-D view |
| `path(name, points, rgba=(...))` | adds a polyline `[[x, y, z], ...]` to the 3-D view |
| `log(name, value, unit="", group="")` | records a controller signal now; signals of one `group` share a plot titled by the group, and all go to the CSV |
| `assume(text)`, `warn(text)` | adds to the run's assumptions or warnings |
| `encoder_of(joint)` | name of the encoder on a joint, or `None` |
| `actuator_of(joint)` | name of the actuator on a joint, or `None` |

`Actuator`: `name`, `type`, `joint`, `body`, `cfg` (fields of
`model.Actuator`, e.g. `cfg["resistance"]`, `cfg["pos"]`, `cfg["spin"]`),
`limit` (largest command), `command` (last applied), and measured by the drive
itself: `current` (A, dc-motor), `speed` (rad/s, rotor).
`voltage_for(torque, speed)` of a dc-motor gives the steady voltage for a joint
torque at a joint speed: `R τ/(f G kT) + kT G ω`, with the resistance at the reference
temperature. `f` is the gear's efficiency `η` when the motor drives the load and `1/η` when
the load drives the motor (`τ ω < 0`), as in the simulated gear. `command_for(torque, speed)` is that for a dc-motor and the torque
itself for a `torque` actuator, so a controller can work in joint torque with both.

`Sensor`: `name`, `type`, `joint`, `body`, `cfg` (fields of `model.Sensor`),
`time` (of the latest sample), `new` (a sample was taken in this control period),
`angles` (lidar).

`Joint`: `name`, `type` (`hinge` or `slide`), `body`, `qpos`, `dof` (addresses),
`range` (`None` or `(low, high)`), `initial` (position at t = 0).

`Truth`: `q(joint)`, `qd(joint)`, and for bodies `pos(body)`, `quat(body)`,
`mat(body)` (3x3, body to world), `vel(body)` (of the body's origin, world
axes), `omega(body)` (body axes), `com(body)`.

### Dynamics on the scratch copy

These use `ctx.model` and `ctx.data` with the joint positions you pass
(estimates from sensors, or a plan). Joints you leave out are at their initial position.

- `ctx.set_state(q, qd=None, bodies=None)`: `{joint: value}` into `ctx.data` and
  forward kinematics. `bodies={name: (pos, quat)}` places free bodies.
- `ctx.inverse_dynamics(q, qd, qdd)`: `{joint: torque}` needed at each joint for
  that motion, with gravity, Coriolis, damping and reflected rotor inertia,
  without contacts and dry friction.
- `ctx.jacobian(body, point=None)`: `(Jp, Jr)`, 3 x nv, at a world point
  (default: the body's origin) for the last `set_state`. Index columns with
  `ctx.joints[j].dof`.
- `ctx.body_mass(body)`: mass of the body and everything attached below it.
- `ctx.inertia(body)`: `(com [3], I 3x3)` of the same, in the body's frame about that com.

## finish(out)

`out.metric(name, value, unit, description)`, `out.plot(title, x, y, series,
y2=None, equal=False)`, `out.warn(text)`, `out.assume(text)`. Series and axes
come from `from crimson_out import line, axis`:
`out.plot("Tracking", axis("Time", "s"), axis("Angle", "rad"), [line("elbow", t, q), line("reference", t, r, "dashed")])`.
Metric names are lower case with underscores.

Helpers that may be imported: `numpy`, `mujoco`, `math`, `crimson_out`, and
`base` (`from base import rpy_to_quat, quat_to_mat, quat_to_rpy, wrap`).
