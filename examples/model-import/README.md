# Model import

One small mechanism written three times, as URDF, SDF and MJCF, and measured
against a hand calculation each time. Then a model and a schematic that leave
things out, and what Crimson says about them.

| Study | What it shows |
| --- | --- |
| `inspect-urdf`, `inspect-sdf`, `inspect-mjcf` | Total mass, position of the ball, centre of mass and inertia with the shoulder at 30 and the elbow at 45 degrees |
| `swing-urdf`, `swing-sdf`, `swing-mjcf` | The period of a small swing in MuJoCo |
| `incomplete-model` | The inspection finds exactly what `models/incomplete.urdf` lacks, and suggests a mass |
| `incomplete-experiment` | An experiment with that model and a schematic is refused, with every reason |
| `completed-experiment` | The same with the gaps declared, each with a reason |

Only the swings need MuJoCo.

## The mechanism

Two steel-grey bars hang from a pivot 1 m above the ground. Both hinges turn
about the world's y axis. A ball is fixed to the lower end.

| Part | Mass | Size | Inertia about its centre (kg m²) |
| --- | --- | --- | --- |
| Upper bar | 1.2 kg | 20 x 40 x 400 mm | 0.01616, 0.01604, 0.0002 |
| Lower bar | 0.6 kg | 20 x 40 x 300 mm | 0.00458, 0.00452, 0.0001 |
| Ball | 0.25 kg | radius 30 mm | 0.00009 |

A solid box has Ixx = m/12 (y² + z²) and so on; a solid ball has 2/5 m r².

The files describe the same thing through different frames, because that is
where readers go wrong. The URDF gives one inertia in a turned frame and hangs
the lower bar in a frame turned by 180 degrees, so its axis reads -y. The SDF
places its links in the model, on another link, on a joint's child and on named
frames, and writes the elbow's axis in the model's frame. The MJCF is in
degrees and has its masses on the shapes.

## Reference values

`python3 reference.py` prints them from the dimensions. It uses no library.

**Pose.** A bar that hangs along -z points to (-sin a, 0, -cos a) after a turn
by a about y. The upper bar is at a₁ = 30°, the lower one at a₂ = 30° + 45°.

    elbow   = (-0.4 sin 30°, 0, 1 - 0.4 cos 30°)          = (-0.2, 0, 0.653590)
    ball    = elbow + 0.3 (-sin 75°, 0, -cos 75°)         = (-0.489778, 0, 0.575944)
    centre  = (1.2 p₁ + 0.6 p₂ + 0.25 p₃) / 2.05          = (-0.219209, 0, 0.734146)

**Inertia** about that centre, in world axes, by the parallel axis theorem. For
a part turned by a about y and displaced by (x, z) from the centre:

    Ixx = Ix cos² a + Iz sin² a + m z²        Iyy = Iy + m (x² + z²)
    Izz = Ix sin² a + Iz cos² a + m x²        Ixz = (Iz - Ix) sin a cos a - m x z

    Ixx 0.037768   Iyy 0.090590   Izz 0.053392   Ixz -0.040988 kg m²

**Small swings.** In the absolute angles a₁ and a₂, with L₁ = 0.4 m, L₂ = 0.3 m
and S = m₂ L₂/2 + m₃ L₂:

    M = | Iy₁ + m₁ L₁²/4 + (m₂ + m₃) L₁²    L₁ S                                |
        | L₁ S                              Iy₂ + m₂ L₂²/4 + Iy₃ + m₃ L₂²       |
    K = g diag( m₁ L₁/2 + (m₂ + m₃) L₁ ,  S )

det(K - ω² M) = 0 gives periods of 1.439168 s and 0.555016 s. In the slow swing
a₂/a₁ = 1.490440, so the elbow starts at 0.490440 times the shoulder's angle.
The run starts at half a degree, where the swing is longer than the small-angle
one by about a²/16, 5 parts in a million. Measured with all three files: within
12 parts in a million, where 0.01 % is allowed.

**The suggestion.** The gripper of `incomplete.urdf` is a 60 x 40 x 20 mm block.
At 2700 kg/m³ it would weigh 0.1296 kg, with Izz = m/12 (0.06² + 0.04²) =
5.616e-5 kg m². `model.inspect` lists that as a suggestion. The total mass it
reports stays at 1.8 kg, and the experiment is refused until somebody declares
the value, as `experiments/completed.json` does.

## What is missing on purpose

`models/incomplete.urdf` gives the lower bar a mass and no inertia, and the
gripper nothing at all. It gives no damping or friction for its three joints
and no speed limit for the wrist, and holds a ros_control transmission, which
cannot be applied. That is two errors and eight warnings.

`circuits/shoulder.cir` is the winding of the shoulder's motor: 1.1 ohm and
0.4 mH. A schematic says nothing about the torque constant, so the experiment
has a third error, and the motion is not determined by the two files together.

## Limits

- The bars have no collision shapes, so nothing touches anything.
- No joint has friction or damping. Both are written as 0 in the three files;
  leaving them out would give the same motion and a warning for each.
- The torque constant and the damping in `completed.json` are example values,
  not measurements.
