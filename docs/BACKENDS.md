# Physics backends

Which engine moves the robots in Crimson, why, and what was measured. The
numbers below were made on 1 January 2027 by
[`scripts/backends/bench.py`](../scripts/backends/bench.py).

## Recommendation

**Use MuJoCo as the core, with an elliptic friction cone.** The evidence
supports the choice in [LAB.md](LAB.md), but not MuJoCo's default friction
setting.

- It is the fastest of the three engines that could be measured here: about 1.7
  times PyBullet and 6 times Drake on a 6-joint arm, and 6 to 90 times on a
  stack of ten cubes, depending on the settings.
- It is the smallest install, runs without a GPU or a display, has an
  Apache-2.0 licence and was last released on 16 December 2026.
- It is not the most accurate in every case. Tuned PyBullet and Drake both did
  better on sliding friction, and PyBullet held a block still with less creep.

Settings that follow from the measurements:

1. Set `cone="elliptic"`. The default pyramidal cone gave a sliding block a 36 %
   wrong acceleration when it slid at 45° to its edges. With the elliptic cone
   the error was 0.004 %.
2. For contacts that must be stiff or must hold still, also set `impratio` to
   about 10 and `solref` to two time steps. This cut creep on a slope from 0.98
   to 0.01 mm/s and penetration from 108 to 1 µm. The price was a 0.5 % error in
   one sliding case, so it is not better everywhere.
3. Use RK4, or a shorter step, when energy matters over a long run. At 1 ms the
   single-step integrators of all three engines lost about 15 % of a double
   pendulum's energy in 60 s. RK4 lost 0.0000005 % and took 3 to 4 times as long.
4. Never let the engine fill in a mass. See [Missing inertia](#missing-inertia).

Drake is the best candidate for a second engine, as an independent check of
results without contact and of sliding. PyBullet measured well once its damping
was off, but its newest release is from January 2025 and has no wheel for Python
3.12 or later.

## Measurements

Machine: cloud virtual machine (KVM), Intel Xeon at 2.10 GHz, 4 cores, no GPU,
15 GB of memory, Ubuntu 24.04 (glibc 2.39). MuJoCo and Drake ran on Python
3.13.18, PyBullet on 3.11.18. One thread each.

Every engine got the same URDF text and a 1 ms step. An error is the difference
from the exact answer.

| Case | mujoco default | mujoco implicitfast | mujoco elliptic | mujoco tuned | pybullet default | pybullet tuned | drake default | drake tuned |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Pendulum period error (120° release), % | +3.1e-05 | +3.1e-05 | +3.1e-05 | -7.6e-10 | -23 | +3.1e-05 | +3.1e-05 | -5.4e-06 |
| Pendulum amplitude left after 10 periods, % | 100.000 | 100.000 | 100.000 | 100.000 | 24.786 | 100.000 | 100.000 | 100.000 |
| Double pendulum, largest energy error in 60 s, % | 15 | 15 | 15 | 5.2e-07 | 50 | 16 | 16 | 0.00015 |
| Double pendulum, mean energy error of the last 5 s, % | -15 | -15 | -15 | -4.6e-07 | -50 | -16 | -15 | -0.00014 |
| Sliding block acceleration error, % | -0.001 | -0.001 | -0.004 | +0.538 | -13.454 | -0.000 | -96.402 | +0.000 |
| The same, downhill at 45° to the cube's edges, % | +35.720 | +35.725 | +0.004 | -0.085 | -13.447 | -0.000 | -70.903 | +0.000 |
| Rolling sphere acceleration error, % | -0.059 | -0.059 | -0.100 | -0.001 | -41.151 | -0.000 | -0.005 | -13.212 |
| Creep of a block that should hold, mm/s | 1.7996 | 1.7996 | 0.9767 | 0.0100 | -0.0034 | -0.0034 | 1.1214 | 0.1062 |
| Resting cube penetration, µm | 17.07 | 17.07 | 107.76 | 1.09 | 10.58 | 10.58 | 19.62 | 4.91 |
| Ten-cube stack stands for 10 s | yes | yes | yes | yes | yes | yes | no | yes |
| Stack: largest sideways drift, mm | 0.000 | 0.000 | 0.000 | 0.000 | 0.640 | 0.302 | 11.516 | 0.002 |
| Stack: sink of the top cube, mm | 1.618 | 1.618 | 6.101 | 0.109 | 0.177 | 0.106 | 502.426 | 0.491 |
| Stack: steps per second | 49,545 | 28,842 | 32,063 | 36,107 | 5,029 | 1,707 | 784 | 554 |
| 6-joint arm: steps per second, loop in Python | 324,641 | 336,034 | 321,551 | 97,535 | 199,820 | 198,773 | 55,985 | 26,935 |
| 6-joint arm: steps per second, loop in the engine | 362,372 | 370,946 | 363,536 | 101,453 | n/a | n/a | 58,809 | 32,697 |
| Peak memory of the arm run, MB | 57 | 57 | 57 | 57 | 65 | 64 | 105 | 104 |
| Cases bit-identical in a second process | 9 of 9 | 9 of 9 | 9 of 9 | 9 of 9 | 9 of 9 | 9 of 9 | 9 of 9 | 9 of 9 |

What the cases are:

| Case | Exact answer |
| --- | --- |
| Pendulum: a 1 m uniform rod released at 120° | T = 2π √(2L/3g) / agm(1, cos 60°) = 2.24870 s |
| Double pendulum: two 1 m, 1 kg rods released level | Energy is constant. Errors are relative to 39.24 J, the energy between hanging and upright |
| Sliding block: 20° slope, μ = 0.2 | a = g (sin θ − μ cos θ) = 1.5115 m/s² |
| Rolling sphere: 20° slope, μ = 0.8 | a = 5/7 g sin θ = 2.3966 m/s² |
| Block that should hold: 20° slope, μ = 0.5 | No motion, as μ > tan 20° = 0.364 |
| Resting cube: 1 kg, 0.1 m | No penetration for rigid bodies |
| Stack: ten such cubes for 10 s | No motion |
| Arm: six hinges, 1 kg links, no contact | None; speed only |

### Settings

| Engine and setup | Settings |
| --- | --- |
| mujoco default | Euler (semi-implicit), Newton solver, pyramidal cone |
| mujoco implicitfast | The implicitfast integrator |
| mujoco elliptic | implicitfast and the elliptic cone |
| mujoco tuned | RK4 for pendulums and arm. For contacts: implicitfast, elliptic cone, `impratio` 10, `solref` 0.002 s |
| pybullet default | 50 solver iterations, linear and angular damping 0.04 |
| pybullet tuned | Damping 0, 200 solver iterations |
| drake default | Discrete plant, lagged approximation, point contact |
| drake tuned | Continuous plant with fixed-step RK3 for pendulums and arm. For contacts: discrete, hydroelastic contact, rigid ground and compliant solids |

Needed to compare the same physics, in every setup:

- PyBullet: inertia is read from the file (by default it is recomputed from the
  collision shape), and the joint motors that are on by default are off.
- Drake: friction is written into the URDF as `drake:proximity_properties`.
  Without it, Drake used 1.0 for the body without a warning.
- Engines combine the friction of two surfaces differently: MuJoCo takes the
  larger, PyBullet the product, Drake 2ab/(a+b). The script sets the surfaces so
  that the pair gets the stated μ.

### Reading the table

- **PyBullet default** is wrong in the motion cases because of its damping, which
  acts on every body unless switched off. It is not a solver error.
- **Drake default** fails the block and stack cases. Its point contact reports
  one contact per pair of bodies, and its
  [documentation](https://drake.mit.edu/doxygen_cxx/group__compliant__contact.html)
  says that this suits a box on a flat face badly. Hydroelastic contact fixes
  those cases. It then makes the sphere 13 % slow. A
  separate run with a finer mesh of the sphere (`resolution_hint` 0.005) still
  gave 11 %, so the mesh is not the main cause, which was not found.
- **MuJoCo's contacts are soft by design**, so a small penetration and a slow
  creep remain at any setting. The elliptic cone alone raises penetration, as
  the default contact time constant of 20 ms is kept.
- **Pendulum at 90°.** At exactly this release angle the leading period error of
  semi-implicit Euler cancels and every engine looks perfect. The script uses
  120° for that reason.
- **Repeatability.** Every case gave the same bits in two separate processes. This
  says nothing about other CPUs, versions, compilers or threads.

### Size, formats and missing inertia

| Engine | Version | Installed with its requirements, MB | URDF | SDF | MJCF | URDF link without inertia |
| --- | --- | ---: | --- | --- | --- | --- |
| mujoco | 4.2.0 | 150 | loads | no | loads | accepted, mass 1 kg |
| pybullet | 3.2.7 | 294 | loads | loads | loads | accepted, mass 1 kg |
| drake | 1.60.0 | 336 | loads | loads | loads | accepted, mass 0 kg |

Sizes are the files of the package and everything it requires, without Python.
PyBullet does not require NumPy; with it, add about 75 MB. Peak memory of a
Python process with only NumPy was 32 MB. The format test loads one small file
with two links and a hinge and checks the mass. It does not show that every
feature of a format works. Drake's documentation calls its MJCF support basic.

<a id="missing-inertia"></a>
**Missing inertia.** A moving link with a 0.1 m cube as its collision shape and
no `<inertial>` was accepted by all three. MuJoCo made it 1 kg from the volume
and its default density of 1000 kg/m³. PyBullet uses 1 kg whatever
the shape, with a warning on its output. Drake gave it 0 kg. This is why
`model.inspect` and `experiment.check` must find missing masses before an engine
sees the file.

### Limits of these measurements

- One virtual machine on shared hardware, with other work running on it. The two
  runs of each speed test differed by up to 14 %. Treat speed ratios as rough.
- "Tuned" is one documented setup per engine, not the best one possible. MuJoCo
  has two extra setups because it is the candidate; no other engine got them.
- Only primitive shapes, one step size and small models. No meshes, closed
  loops, tendons, grasping, soft bodies, or many robots at once.
- The stack and block start perfectly aligned. A perfect stack is easier than a
  disturbed one.
- PyBullet's speed includes one Python call per step, as its module has no call
  for many steps. Compare it with the "loop in Python" row.
- No GPU engine was run. Gazebo, Webots, Isaac Lab and ROS 2 were not installed;
  the next section is from their documentation.

## Simulators that are not the core

Checked on 1 January 2027. Some pages were read from stored copies from October
to December 2026.

| | Version | Licence | Needs | Formats | Headless |
| --- | --- | --- | --- | --- | --- |
| [Isaac Lab](https://isaac-sim.github.io/IsaacLab/main/source/isaaclab/installation.html) | 3.1.0 package; 3.0.0 was the last release seen on GitHub | [BSD-3-Clause](https://isaac-sim.github.io/IsaacLab/main/source/refs/license.html), one part Apache-2.0 | An NVIDIA GPU, Turing or newer. Isaac Sim is optional since 3.0. With it: [RTX 4080, 16 GB VRAM, 32 GB RAM, 50 GB disk](https://docs.isaacsim.omniverse.nvidia.com/latest/installation/requirements.html) at minimum | USD; others not checked | Yes |
| [Gazebo](https://gazebosim.org/docs/latest/release_notes) | Jetty (long-term support to May 2031), sensors library 10.2.0 | Apache-2.0 | A CPU. A GPU is [recommended for camera and lidar](https://gazebosim.org/api/sim/9/headless_rendering.html); without one rendering is slow | SDF; MJCF and USD by [converters](https://sdformat.org/tutorials/developers/interoperability_formats/) | Yes, with EGL for sensors |
| [Webots](https://github.com/cyberbotics/webots) | R2025a | Apache-2.0 | OpenGL 3.3 | Its own worlds; imports URDF | [Through Xvfb](https://github.com/cyberbotics/webots/blob/master/docs/guide/installation-procedure.md), a virtual display |
| [ROS 2](https://discourse.openrobotics.org/t/ros-2-lyrical-luth-released/55021) | Lyrical Luth, May 2026 (to May 2031) | Not checked; docs.ros.org refused the automated reader, so this row is from the release announcement | Ubuntu 26.04 or Windows 11 as first-tier systems; Ubuntu 24.04 is third tier | URDF | Not a simulator |

**Isaac Lab** is for training robot policies in thousands of parallel worlds,
with photo-like rendering through optional parts. Its default engine is now
Newton, which includes a MuJoCo solver for the GPU. Its installation page asks
for an NVIDIA GPU and describes no CPU-only setup, although its scripts accept
`--device cpu`. That rules it out for ordinary laptops. Isaac Sim's licence is
unclear from what was read: Isaac Lab's documentation says Apache-2.0, and the
package on PyPI says NVIDIA proprietary. Check before shipping anything with it.

**Gazebo** would add the widest set of
[sensors](https://gazebosim.org/libs/sensors/): cameras, depth, GPU lidar, IMU,
GPS, magnetometer, air pressure and speed, force-torque, Doppler
velocity log and more. Its [physics library](https://gazebosim.org/libs/physics) loads
engines as plugins, with DART as the reference and Bullet as an alternative. It
is a set of libraries, a server and a rendering engine, which is more than a
solver that Crimson starts for one run. Its list of sensors is a good guide for
Crimson's own.

**Webots** would add a large library of ready robots and sensors and an editor.
Its physics is a fork of ODE. Its documentation says that
[more than one thread can make runs differ](https://github.com/cyberbotics/webots/blob/master/docs/reference/worldinfo.md).
It is a complete application, so it would compete with Crimson's workspace.

**ROS 2** is middleware that connects programs on a robot. It would matter for
running the same control software on real hardware. It computes no physics.

## Exchange with other tools

- URDF is the common ground: all three measured engines load it. MJCF also loads
  in all three, and SDF in Drake and PyBullet but not in MuJoCo, so Crimson's SDF
  support depends on its own conversion.
- A run folder holds the original model, so the file can be opened in another
  tool. Friction, contact stiffness, damping and actuators are not carried the
  same way by every engine. Expect to set them again.
- **No ROS 2 bridge is built.** Nothing in Crimson reads or writes ROS topics or
  bags.
- For a GPU option later, [MuJoCo Warp](https://mujoco.readthedocs.io/en/latest/mjwarp/)
  is the closest fit: a separate package that takes the same models, with some
  features missing. It is made for many worlds at once. MuJoCo's documentation
  says that the CPU version has the lower delay for a single one. GPU runs are
  not repeatable unless its `deterministic` option is set. None of this was
  tested here.

## Running it again

The engines go into their own environments. PyBullet has wheels up to Python
3.11; building it from source for a newer one was not tried.

```sh
python3 -m venv /opt/bench-backends/drake
/opt/bench-backends/drake/bin/pip install drake
python3.11 -m venv /opt/bench-backends/pybullet
/opt/bench-backends/pybullet/bin/pip install pybullet numpy

python3 scripts/backends/bench.py --json out.json --markdown out.md
```

It takes about 3 minutes, skips engines that are missing and says so. Use
`--engine mujoco=/path/to/python3` for another interpreter and `--only stack` for
one case.
