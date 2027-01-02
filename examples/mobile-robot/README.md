# Mobile robot

A 2.4 kg robot with two driven wheels and a ball caster, in MuJoCo. Wheel
encoders (1440 counts), a gyro (bias 0.01 rad/s, noise 0.005 rad/s) and a 10 Hz
lidar (120 rays, 1 cm noise, 2 % lost) are all it has. Every reference below comes from
`reference.py`, which needs only Python and shares nothing with the simulation
but the masses in `models/inertia.py`.

| Study | What it shows |
| --- | --- |
| `straight-line` | Speed on a constant voltage |
| `turning-circle` | The circle that two different voltages give |
| `gyro-drift` | What an uncorrected gyro bias does to odometry |
| `gyro-calibrated` | The same after measuring the bias, for eight seeds |
| `wheel-odometry` | Heading from the wheels with a wrong track |
| `wheel-spin` | Full power on a slippery floor |
| `slope-climbs`, `slope-slides` | One degree below and above the steepest slope |
| `course` | Four waypoints, an obstacle on every leg |
| `dead-end` | A waypoint it cannot reach |

Needs Python with MuJoCo.

## Reference values

**Steady speed.** `V = R i + k ω` and `η k i = b ω + Tc + τ` with `k = kT G` give

    ω = (V − R (Tc + τ)/(η k)) / (k + R b/(η k))

6 V: 14.8121 rad/s, times the radius 0.59249 m/s. Simulated: 14.8121 rad/s and
0.5922 m/s. The 0.04 % is the tyre's sink in the soft contact, which shortens
the rolling radius by 16 µm.

**Circle.** `v = r (ωl + ωr)/2` and `Ω = r (ωr − ωl)/b`. The centre of mass lies
x = 31.6 mm ahead of the axle and only the wheels push sideways, so they also give the
couple `m v Ω x` and the force `m Ω² x`. These load the motors differently. With
3 V and 6 V: radius 313.46 mm, 1.41905 rad/s. Simulated: 313.41 mm, 1.4184 rad/s.

**Gyro bias.** The robot holds the heading it believes in, so it turns at minus
the bias β. After 20 s the heading is off by `β t` = 0.2 rad and the path by
0.579 m, the integral of `v sin θ` with the lag of the heading loop (1/3 s). The
position error grows with the square of the distance (measured power: 1.97).

**After calibration.** n readings at rest leave an error of `σ/√n` in the bias,
and white noise adds up as a random walk: `σθ² = (σ t/√n)² + σ² t/f`. That is
0.0103 rad after 20 s. The checks allow 3.5 standard deviations. Over the eight
seeds the RMS was 0.0107 rad.

**Grip.** Take moments about the caster's contact, a distance L = 120 mm ahead of the
axle, with the centre of mass x ahead of the axle and h above the floor:

    a_max / g = tan(steepest slope) = µ (L − x) / (L − µ h)

For µ = 0.3 that is 2.639 m/s² or 15.06°. With 12 V the wheels spin and the
robot does 0.6675 m/s after 0.25 s, of which 0.0077 m/s come from the spin-up of
the wheels, which presses the axle down. Simulated: 0.6670 m/s. At 14° it climbs, at
16° it slides back. Above 23.8° it would tip over, whatever the grip.

## What the controller does

Position is dead reckoning: distance from the wheels, heading from 98 % gyro and
2 % wheels. From each lidar scan it takes the direction nearest to the waypoint
whose lane (40 cm wide) is free for 70 cm. It has no memory and no map, so it can
hesitate between two sides of an obstacle, and a dead end traps it. A box of 27 x 17 cm ahead of the
lidar is a bumper: with anything in it the robot does not drive forwards.

On the course it reached all four waypoints with each of 16 seeds, in 31 to 32 s, never
closer than 8.5 cm to anything and with 1 to 4 cm of odometry error after 10 m.

## Found while building it

- Tyres as flat cylinders touch the floor with both rims. In a turn these slip
  against each other, which chattered and made the turning circle 2.6 % too
  wide. The tyres now have a round crown and one point of contact.
- With full wheel spin the contact chatters in MuJoCo: the normal force jumps
  between nothing and several times its mean. Averaged over 0.25 s the acceleration is right to 0.1 % with the
  default contact time and to 1 % with a stiffer one, so `traction.json` keeps
  the default.

## Limits

- The floor is flat and even, the wheels are round and of equal size, and the robot knows its radius,
  track (except in `wheel-odometry`) and starting pose exactly. Real odometry drifts more.
- Rolling resistance and the friction of the caster are left out.
- The lidar sees what its plane crosses, 13 cm above the floor. Nothing lower
  and nothing that moves fast is avoided.
- Motor data are typical for a small gear motor, not one product's data sheet.
