# Robot arm

A four-joint educational arm with a reach of 0.55 m, geared DC motors, joint
encoders and a wrist force sensor, simulated in MuJoCo. `arm.urdf` carries a
load on its flange; `gripper.urdf` is the same arm with two sliding fingers. Every reference
below comes from `reference.py`, which needs only Python and shares nothing with
the simulation but the masses and lengths in `models/inertia.py`.

| Study | What it shows |
| --- | --- |
| `holding-torque` | The level arm against statics: torque, current, wrist sensor |
| `motor-heating` | The same pose for two minutes against the heat equation |
| `carry` | 1 kg along a path, against Newton and Euler |
| `plain-pid` | The same path without a model, for comparison |
| `payload-sweep` | The same path with 0.5 to 2 kg |
| `link-stress` | Peak torque of a fast lift as the load of a finite element model |
| `pick-and-place` | A loose block is gripped, lifted, moved and set down by friction alone |
| `grip-too-weak` | The same with too little force: the block stays on the floor |
| `contact-softness` | Why the block still slips by 0.3 mm |
| `motor-step` | One voltage step in ngspice, in MuJoCo and on paper |
| `time-step` | The error against the time step |
| `end-to-end` | Netlist, motor, motion, heat and stress in one chain |

Needs Python with MuJoCo, ngspice, Gmsh and CalculiX.

## Reference values

**Holding.** With the arm level, each drive carries `g Σ m (x − x_joint)` over
everything beyond its joint. The current is `i = τ / (η kT G)`.

| Joint | Torque | Current | Simulated torque | Simulated current |
| --- | ---: | ---: | ---: | ---: |
| shoulder | 10.6878 N·m | 1.9647 A | 10.6881 N·m | 1.9642 A |
| elbow | 4.5196 N·m | 1.5693 A | 4.5197 N·m | 1.5690 A |

**Heat.** `C dT/dt = i² R (1 + α (T − 20 °C)) − (T − Ta)/Rth` with a constant
current has the solution `T = T∞ + (Ta − T∞) exp(−k t/C)`, where
`P = i² R`, `k = 1/Rth − α P` and `T∞ = (P (1 − 20 α) + Ta/Rth)/k`. After 120 s:
34.34, 45.00 and 39.83 °C for shoulder, elbow and wrist. Simulated: 34.34, 44.99
and 39.82 °C.

**Motion.** `reference.py` has its own recursive Newton-Euler: accelerations
outwards link by link, forces and moments back inwards (Featherstone, *Rigid Body
Dynamics Algorithms*, 2008, section 5.3). To its torques come the rotor behind
the gear, `Jr G² q̈`, and friction, `b q̇ + Tc sign q̇`. It is used twice:

- For the planned path, it gives the peak and RMS torques that `carry` checks.
- For a recorded run, `python3 reference.py telemetry.csv` compares it with every
  drive torque. With every step recorded the largest difference in the 11.5 s of
  `carry` is 8e-7 N·m of 9.2 N·m. `TestArmAgainstNewtonEuler` repeats this.
  Steps below 0.05 rad/s are left out: near standstill dry friction is anything up to its
  limit, so the motion does not tell it.

**One motor.** Without gravity the stretched arm stays straight while it turns
about its base, so it is a flywheel of J = 0.63529 kg·m². With `k = kT G`:

    J ω' = η k i − b ω        L i' = V − R i − k ω

This has two real poles; 6 V give 0.874551 rad/s and 0.245987 rad after
0.3 s. The same equations are a circuit: R and L in series with
a capacitor `J/(η k²)` and a resistor `η k²/b` in parallel, whose voltage is
`k ω`. That circuit is `circuits/motor.cir`. ngspice and the experiments read R
and L from this one file.

**Time step.** The integrator moves a joint with the speed at the end of each
step, so the angle is off by `dt ω/2`: 0.11 mrad at 0.25 ms. `time-step` finds an
order of 1.000, and its extrapolation agrees with the closed form to 2e-6.

**Grip.** Two fingers with friction µ hold a mass m if `2 µ N ≥ m (g + a)`. For
0.5 kg and µ = 0.8 that is 3.07 N to hold and 3.25 N to lift at 0.6 m/s². The
dry friction of the finger drives adds or takes up to 1 N. `pick-and-place` uses
12 N, `grip-too-weak` 2 N.

**Stress.** The peak shoulder torque becomes a force at the tip of the upper arm
tube (40/32 mm, I = 74192 mm⁴). Beam theory gives `σ = F a r/I` at a distance a
from the tip and `δ = F l³/(3 E I)`.

## What was wrong with the first version

`holding-torque` and `motor-heating` used to miss their references: 1.94 A for
1.9647 A, a wrist force 0.11 % and a moment 0.15 % too high, windings up to 0.42 K too cool.
The references were right. The arm was chattering.

- The controller took the joint speed from the difference of two encoder
  readings. Each count (0.007°) became a kick of about 1 N·m at the shoulder, and the
  integral kept the arm wandering over two counts either way.
- Whenever the arm sank, the load pushed the motor through the gear. The gear's
  friction then helps the motor, which needs less current. Swinging both ways
  averages to the right torque but to too little current, and so to too little heat.
- The wrist sensor was right as well. The arm was moving, so the average over one second was
  not the weight alone.

Three runs separated the causes. With a lossless gear the mean current was right
(1.5721 A for 1.5717 A) although the arm still chattered. With a very fine encoder
everything was right. With realistic dry friction it got worse. Soft joint limits,
contacts, copper's temperature coefficient and the settling time played no part.

The controller now has an observer that predicts position and speed from the
acceleration it asks for and corrects them with the encoder. The spread of the
shoulder torque fell from 0.23 to 0.045 N·m, and `holding-torque` checks it.

## Why the block slips at all

MuJoCo's contact equation uses the relative speed of two surfaces and not the
change of the contact directions. A block that is swung round therefore lacks
the centripetal part `ω² r` until it slips outwards at about `ω² r tc/2`, with the contact
time tc. That is not dry friction. The slip over this path is 0.96, 2.26 and
4.87 mm for 2, 4 and 8 ms: it goes with the contact time, and towards none. With
the default of 20 ms it was 12 mm in the first try. The experiment uses 1 ms with a step of
0.5 ms, and 0.31 mm is left.

## Limits

- Links and joints are rigid and without play. The gear loses the same share at
  every load. At standstill the motor is taken to carry the gear's loss; a real
  gear can hold with less, here down to 1.26 A instead of 1.96 A.
- Motor and gear data are typical for their size, not one product's data sheet.
- The load of the stress check is a steady force at the tip, which gives the
  right moment at the shoulder and too much shear. No vibration, no fatigue.
- The friction of the pads is assumed (0.8).
- The controller knows the geometry and friction exactly, and the masses with an
  error of 5 % where the experiment says so.
