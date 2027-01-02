# Robotics: motion, motors and sensors

Packages `internal/model` (files and checks), `internal/adapters/lab` (inspection)
and `internal/adapters/robotics` (MuJoCo). Example projects:
`examples/robot-arm`, `examples/mobile-robot`, `examples/quadcopter`,
`examples/model-import`. Skill: `skills/robotics-simulation`. The file format is in
[EXPERIMENT-FORMAT.md](../EXPERIMENT-FORMAT.md), the design in [LAB.md](../LAB.md),
the choice of engine in [BACKENDS.md](../BACKENDS.md), and independent checks in
[verification/simulation.md](../verification/simulation.md).

## Operations

| Operation | Risk | Does |
| --- | --- | --- |
| `model.inspect` | safe | Reads URDF, SDF or MJCF without a solver and lists what is missing or impossible |
| `experiment.check` | safe | The same for an experiment and everything it links, and says who decided each value |
| `robot.simulate` | safe | Runs the experiment in MuJoCo with a built-in controller |
| `robot.simulate-code` | code | The same with a Python controller of the project. Agents need the owner's approval |

## Equations

Rigid bodies, joints and contacts are MuJoCo's. Crimson adds the rest, once per
time step, with the joint speed taken as the mean of both ends of the step:

- **Motor:** `L di/dt = v - R(T) i - kT G w`, torque at the joint `f G kT i`. The
  current is integrated exactly for the step, and the back-EMF is implicit, so a
  step much longer than L/R stays stable. `f` is the gear's efficiency when the
  motor drives the load and one over it when the load drives the motor. At
  standstill the motor carries the full gear loss.
- **Current limit:** the drive lowers its voltage so that the current ends at the
  limit, as long as the supply allows.
- **Heat:** `C dT/dt = R(T) i² - (T - Ta)/Rth`, `R(T) = R (1 + a (T - Tref))`. One node.
- **Rotor:** thrust `kT w²`, reaction torque `-spin kQ w²`, and a first-order lag of
  the speed, integrated exactly.
- **Air:** `1/2 ρ C A |u| u` at the centre of mass of the bodies that are named.
- **Friction of joints:** viscous and dry, in the engine.
- **IMU:** rate, and specific force at the sensor's place, in the body's axes. Noise
  is a standard deviation per reading, drawn from a stream of its own per sensor.
- **Lidar and depth camera:** ray casting against the collision shapes.
- **Energy balance:** change of mechanical energy plus losses minus the work of the
  actuators. What is left is the error of the time steps (`energy_error`). Past 2 %
  of the largest kinetic energy the run warns. It is not worked out with RK4,
  rotors or air.

## Controllers

`none`, `hold` (fixed commands), `joint-trajectory` (computed torque, gravity with
PD, or PID; encoders only; can grip), `diff-drive` (odometry with a gyro, waypoints,
lidar) and `quadrotor` (cascade, mixer, error-state Kalman filter). Their fields are
described at the top of each file in `internal/adapters/robotics/controllers` and by
the action `file_format`. Any other control needs `python`.

## Not supported

Flexible links, gear play, cable forces, soft bodies, MuJoCo plugins,
propeller inflow and ground effect, tyre models beyond friction, GPU runs, many
robots in parallel for training, and a ROS 2 bridge. Camera pictures in colour are
not made; the depth camera is. Coupling to stress, circuits and flow is one way,
through the stages of a study. Coupling in both directions within a step
exists only for motor, heat and motion.

## Know before you trust a result

- The default integrator is of first order. A free double pendulum lost 12 % of its
  energy in a minute at 1 ms; RK4 lost 5e-7 %. Halve the step and compare.
- Contacts are soft. What should stick creeps (about 0.2 mm/s on a 20° slope), and a
  gripped part slips a little when it is swung.
- The parameters in the examples are typical values with their sources in the
  READMEs. No example was compared with a real machine.

## Tested with

MuJoCo 4.2.0 (Apache-2.0), NumPy 2.6.0 (BSD-3-Clause), Python 3.13 on Ubuntu 24.04,
x86-64, no GPU. Both are in the core pack (docs/PACKS.md). Without it, install them in a
module of their own:

```sh
python3 -m venv /opt/crimson-modules/robotics
/opt/crimson-modules/robotics/bin/pip install mujoco==4.2.0 numpy
```
