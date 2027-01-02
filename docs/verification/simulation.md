# Simulation: independent checks

An independent check of `robot.simulate`, made on 1 January 2027 by someone who
did not write it. Real runs of the real program were compared with a second
physics engine, with equations written again from physics, and with known answers.
MuJoCo and Crimson's own simulation code were not used on the other side.

Machine: cloud virtual machine, 4 cores, no GPU, Ubuntu 24.04, MuJoCo 4.2.0,
Drake 1.60.0, Python 3.13. The scripts are in `scripts/verify`:

```sh
python3 -m venv /opt/bench-backends/drake && /opt/bench-backends/drake/bin/pip install drake scipy
make build
P=/opt/bench-backends/drake/bin/python3
$P scripts/verify/byhand.py          # reference values derived again, 2 min
$P scripts/verify/second_engine.py   # Drake and own integrators, 1 min
$P scripts/verify/bench.py           # accuracy, speed, memory, repeatability, 1 to 2 min
$P scripts/verify/hostile.py         # hostile files, 3 min
python3 scripts/verify/bites.py --tests   # breaks the physics on purpose, 30 min or more
```

`bites.py` works on a copy of the source. The others end with an error if
a difference is above its bound.

## A second engine and own integrators

The model files and the recorded telemetry went in as they are. "Forward" means
that the recorded torques or rotor speeds were fed into the other program and the
motion was compared.

| Case | Compared with | Largest difference |
| --- | --- | --- |
| Arm carries 1 kg for 11.5 s: torque of all four drives, every step | Drake's inverse dynamics of the recorded motion, on the URDF | 5e-13 N·m of 9.2 N·m |
| Arm, fast lift without dry friction, hung from the ceiling, 2 s | Drake, forward | 0.96, 0.48, 0.24 mrad at steps of 1, 0.5, 0.25 ms |
| The same arm standing, started again from the record every 0.1 s | Drake, forward | 0.46, 0.23, 0.12 mrad at the same steps |
| Double pendulum from 100°, 5 s, RK4, from URDF, SDF and MJCF | Drake with the URDF | 6e-7 rad each |
| Quadcopter that tumbles on four unequal rotor speeds, 1 s, leaning up to 159° | Own Newton-Euler integrator | 4.2 mm and 0.7 mrad at 1 ms, half of both at 0.5 ms |
| Quadcopter, 2 s of `mission` from the recorded rotor speeds | The same | 2.9 mm, 0.4 mrad |
| Quadcopter, the first 2 s in a 4 m/s wind | The same, with drag | 0.17 mm |
| IMU without noise, 4 s of `mission` | Differences of the recorded motion | 0.003 rad/s; 0.0011 m/s² RMS |
| Rover, 3 V, 1 m straight; 1.5 and 3 V, 1.6 m on a circle | Own model of two rolling wheels | 0.26 mm; 1.1 mm and 1.8 mrad of 5.45 rad |
| Rover, 6 V straight; 3 and 6 V on a circle (the two studies) | The same | 2.5 mm of 2.0 m; 2.8 mm of 3.3 m |
| Rover with spinning wheels on slopes of 12 to 18° | Balance about the caster | 5e-4 m/s²; steepest slope 15.061°, by formula 15.063° |
| Motor at its 6 A limit, then warming by 26.2 K | Own solution of the four coupled equations | 0.002 K, 16 mA, 1.9 mrad/s, 0.06 mrad at 0.25 ms |
| Block sliding for 1 s on 20°, friction 0.2 | 0.75551 m by formula | Crimson 0.75 mm, Drake 2.6 mm too far |
| Block held on 20°, friction 0.5 | No motion | Crimson 0.17 mm, Drake 0.12 mm of creep in 1 s |

What explains the differences:

- **The time step.** Arm, quadcopter, motor and block differ by about half a time step
  times the speed, and half the step halves it. With actuators the simulation
  is of first order, also with RK4, which holds the actuator forces over a step.
- **An arm that stands up is an inverted pendulum.** Small differences grow about
  e⁸ times in a second at the wrist. Followed freely for 2 s, the two engines end
  1.5 rad apart at 1 ms. That says nothing about either, so the arm was hung up or
  restarted.
- **Soft tyres.** They sink in by 32 µm and roll on a radius that is 16 µm shorter,
  which gives 0.04 % of the way.
- **The rover lifts its caster.** At 6 V from rest it tips back by up to 5.1° for
  about 0.15 s. The own model has no pitch, and most of what the tyres leave of the 2.5 mm comes from there.
  The steady values that the studies check are not affected.
- **The accelerometer reading is one step old** (1 ms). Against the motion one step
  earlier the gap is half as large. The noise in the example is 50 times larger.

Dry friction at rest is not determined by a motion, so arm joints slower than
0.05 rad/s were left out: 17,192 joint steps remain.

## Reference values derived again

54 reference values of 21 studies in `robot-arm`, `mobile-robot`, `quadcopter`
and `model-import` were derived from the numbers in the model files and then
compared, most of them before the examples' `reference.py` and README were read.
**53 agreed. One was wrong:** the wheel speed in `wheel-spin`
expected 27.17 rad/s "by formula". The formula gives 27.04. The run ends at 27.18,
in a chatter of ±0.2 rad/s, with a mean of 27.05. The reference is now 27.04 and the
study still passes. Three limits that the studies only bracket agree as well: the
steepest slope (15.06°) and the rotor lags at which the attitude loop (125 ms) and
the position loop (106.2 ms) lose stability.

The references and the results are not circular: no `reference.py` uses MuJoCo or
the simulation. Three things to know:

- A `reference.py` takes its masses from `models/inertia.py`, like the model files. An
  error in that script would be in both.
- The reference of `wheel-odometry` contains the 0.045 % that the soft tyres take off
  the radius. That number was read from a run of study 2. It matters, since the
  value checked is a difference of 2 %.
- `position_growth` is worked out by the controller from its own gains. It says
  something about the design and nothing about the motion.

Many tolerances are 20 to 100 times wider than the real agreement: for the holding
torques 0.2 % is allowed and 0.003 % is seen. The tightest is the rise time in
`attitude-step`, which uses 85 % of its tolerance.

## Do the checks notice broken physics?

The source was broken on purpose, one thing at a time, in a scratch copy. 41
studies ran on each (all but `end-to-end`), and the Go tests where no study failed.
**All 32 changes were noticed**, 30 of them by a study.

| Change | Studies that fail |
| --- | --- |
| Nothing moves | All that simulate, except `gyro-calibrated` and `grip-too-weak` |
| Gravity upside down | 28 |
| Gravity 0.1 % too strong | The three swings, `climb`, `draught`, `free-fall`, `hover` |
| Every mass 1 % too high | `climb`, `draught`, `hover`, `yaw-reaction`, `carry`, `holding-torque` and others |
| Inertias 10 % too high | The three swings, `yaw-reaction`, `time-step` |
| No gyroscopic terms | `course`, `turning-circle`, `carry` |
| Friction 10 % too low | `slope-climbs`, `wheel-spin` |
| Pyramid instead of elliptic friction cone | `wheel-odometry` only |
| Time step × 20 | Most; the flights stop |
| Gear ratio 2 % too high; torque constant 1 % too low | `straight-line`, `turning-circle`, `holding-torque`, `motor-heating`, `motor-step` and others |
| Gear loss with the wrong sign when driven back | `carry` only |
| No rotor inertia behind the gear | `wheel-spin`, `motor-step`, `time-step` |
| Winding resistance ignores heat; 10 % better cooling | `motor-heating` |
| Rotor reaction torque the wrong way; rotors without lag; half the drag | 8; 5; the two `draught` studies |
| **No sensor noise** | `hover` only |
| No sensor bias | `gyro-drift` only |
| Encoders without counts | `carry` only, by a small margin |
| Lidar 5 cm too long | `course`, `dead-end` |
| **No current limit** | None. The tests `TestCurrentLimitUnderLoad` and `TestMotorHeat` fail |
| **Force sensor with the wrong sign** | None. The tests `TestForceTorque` and `TestForceTorqueTurned` fail |
| URDF inertials never turned; axes without their sign | `inspect-urdf`; most |

`gyro-calibrated` has only upper bounds and `grip-too-weak` expects that nothing
happens, so both pass when nothing moves. No example study uses the depth camera,
a `torque` actuator or a Python controller; Go tests do.

## Numerical benchmarks

Every case ran twice in two processes. **All telemetry files were the same bit for
bit.** Speeds are for the simulation loop with recording, without the start of Python
(about 0.2 s), on a quiet machine.

| Case | Known answer | Step | Error | Order | Computing time | Times real time | Memory |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Simple pendulum from level, 10 s, RK4 | Elliptic functions, period 2.36784 s | 1 ms | 2e-11 m | 3.9 | 0.17 s | 59 | 66 MB |
| The same, `implicitfast` | | 1 ms | 2.2 mm | 1.0 | 0.16 s | 61 | 66 MB |
| Double pendulum let go level, 60 s, RK4 | Energy constant | 1 ms | 5e-7 % | 5.2 | 0.97 s | 62 | 70 MB |
| The same, `implicitfast` (the default) | | 1 ms | **12 %** | 0.6 | 0.85 s | 71 | 70 MB |
| Free fall, 1 s, RK4 | g t²/2 | 1 ms | 6e-14 m | | 0.03 s | 32 | 64 MB |
| The same, `implicitfast` | | 1 ms | 4.9 mm | 1.0 | 0.02 s | 40 | 64 MB |
| Climb with the rotors' lag, 1 s, RK4 | 4.44538 m/s | 1 ms | 3e-15 m/s | | 0.03 s | 30 | 64 MB |
| Block sliding on 20°, 1 s | g (sin θ − µ cos θ) t²/2 | 1 ms | 0.10 % | 1.0 | 0.01 s | 77 | 64 MB |
| Block held on 20°, 1 s | No motion | 1 ms | 0.16 mm | 0.1 | 0.01 s | 76 | 64 MB |
| Ball rolling down 20°, 1 s | 5/7 g sin θ t²/2 | 1 ms | 0.005 % | | 0.01 s | 86 | 64 MB |
| Stack of ten cubes, 10 s: sink of the top one | No motion | 1 ms | 6.1 mm of 1 m | | 0.43 s | 23 | 80 MB |
| Motor on a voltage step, angle after 0.3 s | Closed form, 0.245987 rad | 1 ms | 0.44 mrad | 1.0 | 0.01 s | 23 | 65 MB |
| Winding after two minutes | Heat equation, 44.997 °C | 1 ms | 0.005 K | | 9.3 s | 13 | 189 MB |
| Arm carries 1 kg along a path: shoulder torque | Newton and Euler for the plan | 1 ms | 2.3 % RMS | | 1.1 s | 11 | 99 MB |
| Rover on a circle: radius | 313.458 mm | 1 ms | 0.014 % | | 0.34 s | 23 | 74 MB |
| Rover round the course, 120 lidar rays: energy balance | 0 of about 15 J | 1 ms | 0.2 mJ | | 2.3 s | 17 | 102 MB |
| Quadcopter mission on sensors | None; 4.5 cm RMS from its plan | 1 ms | | | 3.9 s | 10 | 162 MB |

The order comes from halving the step. Where it is blank, the error was at the level
of rounding, changed sign or was measured at one step only. The ball is such a case:
its error is 0.005 % at 1 ms and 0.045 % at 0.5 ms, so the small number is luck. The
creep of the held block does not depend on the step; it belongs to the soft contact.
The 2.3 % of the arm are the controller's corrections for its wrong masses and dry friction at rest.
The dynamics behind them agree with Drake to 5e-13 N·m.

Sources of the answers: the simple pendulum is the "planar simple pendulum" of the
[IFToMM benchmark library](https://www.iftomm-multibody.org/benchmark/problem/Planar_simple_pendulum/)
(1 kg, 1 m, 9.81 m/s², let go level, 10 s, as
[Exudyn documents it](https://exudyn.readthedocs.io/en/latest/docs/RST/Examples/pendulumIftommBenchmark.html)).
It was compared with the exact solution, not with the library's own result files,
which could not be downloaded here. The double pendulum is the case of
[BACKENDS.md](../BACKENDS.md), which measured the same 5e-7 % with MuJoCo alone. The
rest are textbook formulas.

## Hostile files

91 experiments and models were given to the real program.

- **Files outside the project: all 23 refused.** Absolute paths, `..`, symbolic links,
  `package://` and `file://`, `meshdir`, nested models, includes, entities and overrides.
  No run folder held their content.
- **Code: none ran.** Plugins, plugin sensors, a Python controller in `robot.simulate`
  and a switch to one by override were refused. Tags in an object's name were escaped.
- **Long runs are bounded.** More than 50 million steps or a day is refused. What is
  allowed can still take long: the limit is two hours. A day at 2 ms, a solver
  with 2 billion iterations and 500 depth cameras were cancelled within 0.2 s.
- **NaN and infinity** in experiments and NaN in model files were all refused.

## Found here and fixed

1. **A model file could take most of the memory.** A 120-byte MJCF with a texture of
   50,000 x 50,000, a height field of 30,000 x 30,000 or a user sensor of a billion
   numbers used 7.4, 10.6 and 7.9 GB before it failed. The reader now refuses a model
   that asks for more than 32 million numbers this way.
2. **An MJCF could switch off contacts without the run saying so.** With
   `<flag contact="disable"/>` a box fell through the floor while the run's assumptions
   described contacts. With `gravcomp="1"` it hung in the air. Both, and the other
   flags that remove physics, now give a warning in the check and in the run.
3. **`solref="nan 1"` was accepted** and ended in a run that looked normal. Now refused.
4. **Lost energy gave no warning.** A run now warns when its time steps lose or add
   more than 2 % of the largest kinetic energy. Runs with RK4, rotors or air have no
   balance and no such warning.
5. **One wrong reference value**, in `wheel-spin`, above.

All 91 cases of `hostile.py` passed after the fixes.

## What was not checked

- Nothing here was compared with a real robot, motor or vehicle.
- The gripper's contacts (`pick-and-place`) were not repeated in Drake.
- Not checked independently: lidar and depth images, the state estimator's equations, and the finite
  element stages except for two beam formulas.
- Repeatability holds for one computer and one version. Another processor or
  MuJoCo version may give other last digits.
