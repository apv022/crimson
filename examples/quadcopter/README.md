# Quadcopter

A small educational quadcopter with an X frame, 430 g and 280 mm between opposite
motors, in an empty room. It exists only in the simulation: it takes off, hovers,
visits waypoints and lands. MuJoCo computes the motion; Crimson adds the rotors,
the air, the sensors, the estimator and the controller.

Run any study from the workbench, or `crimson run STUDY -p PROJECT`. Needs Python
with MuJoCo and NumPy. `python3 reference.py` prints every reference value from
formulas alone, and `python3 models/inertia.py` checks the masses and inertias in
`models/quad.xml` against the solids that they come from.

## Studies and what came out

Measured on 1 January 2027 on a 4-core cloud machine with MuJoCo 4.2.0.

| Study | Reference | Simulated | Allowed |
| --- | --- | --- | --- |
| `free-fall` | g t = 9.80665 m/s, g t²/2 = 4.903325 m | the same to 2e-12 % | 1e-6 % |
| `climb` | (4 kT w² - m g)/m = 5.11693 m/s², 4.44537 m/s after 1 s | both within 2e-4 % | 0.001 % |
| `yaw-reaction` | -2 kQ (w1² - w2²)/Izz = -3.03338 rad/s² | within 2e-4 % | 0.001 % |
| `hover` (70 s on sensors) | sqrt(m g/(4 kT)) = 1053.82 rad/s, 4 kQ w³ = 55.894 W | 1053.84 rad/s, 55.898 W | 0.05 %, 0.15 % |
| `attitude-step` | rise 139.2 ms, overshoot 0.06 % | 137.4 ms, 0.08 %; never more than 0.94 % of the step apart | 1.5 % |
| `slow-rotors-step` | the linear design at eight rotor lags | 0.2 to 0.9 % apart | 1.5 % |
| `mission` | the plan | 4.5 cm RMS and 13.1 cm at most from it, lands 4.3 cm off at 0.32 m/s, never saturated | 6 cm, 20 cm, 10 cm |
| `draught` | atan(D/(m g)) = 18.6052 mrad | 18.6052 mrad on the true state | 0.05 % |
| `draught-on-sensors` | the same | 18.50 mrad | 5 % |
| `slow-rotors-flight` | stable up to a lag of 106.2 ms | flies and lands at 30, 60, 90 and 105 ms | |
| `slow-rotors-lost` | unstable above it | tips over at 120, 130 and 150 ms | |

The flights run about nine times faster than real time.

## The numbers of the vehicle

These are typical values for the class of 250 to 300 mm quadcopters with 5 inch
propellers, not the data of one product. A Parrot Bebop, for comparison, weighs
389 g and has rotors of 64 mm radius (Sun, de Visser and Chu, Journal of Aircraft
56(2), 2019, doi 10.2514/1.C035135).

| Value | Where it comes from |
| --- | --- |
| Mass 429.6 g, inertia 1.72, 1.78, 3.32 g m² | Simple solids with stated densities, `models/inertia.py` |
| kT = 9.485e-7 N s², kQ = 1.194e-8 N m s² | Static coefficients CT = 0.1175, CP = 0.0732 of a 5 x 3.75 inch propeller (DA4052) at 7937 rpm in the [UIUC propeller database](https://m-selig.ae.illinois.edu/props/volume-2/propDB-volume-2.html), with kT = CT ρ D⁴/(4π²) and kQ = CP ρ D⁵/(8π³). Hover is at 10063 rpm, a little above the measured range; the coefficients were flat up to there |
| Largest speed 1800 rad/s | Assumed: 2.9 times the weight, usual for such vehicles |
| Rotor lag 30 ms | Assumed, typical for brushless motors of this size. Studies 6, 10 and 11 vary it |
| Gyro 0.08 °/s, accelerometer 0.06 m/s² of noise | [MPU-6050 data sheet](https://alliance.seas.upenn.edu/~medesign/wiki/uploads/Guides/MPU6050_datasheet.pdf): 0.005 °/s/√Hz and 400 µg/√Hz over 250 Hz |
| Bias 1 °/s and 0.1 m/s² | Assumed: what is left after a factory calibration. Uncalibrated the sheet allows 20 °/s and 50 mg |
| Position 5 cm, vertical 10 cm, 20 Hz | Assumed for an ultra-wideband system indoors; Bitcraze states [about 10 cm](https://www.bitcraze.io/documentation/system/positioning/loco-positioning-system/) for theirs. Real errors are not white: near walls they stay wrong in one direction |
| Barometer 10 cm, 50 cm bias | Assumed, about 1 Pa, with the propellers' wind in mind |
| Drag area 80 cm², coefficient 1 | The silhouettes of the model's solids from the front add up to 75 cm²; a blunt body has a coefficient near 1. Rotors in a side wind add more drag than that in reality, which the model leaves out |

## Rotors

Each rotor gives the thrust kT w² along its axis and the reaction torque kQ w²
against its spin, and its speed follows the command with a first-order lag T. From
standstill the speed is w (1 - exp(-t/T)), so after t seconds the thrust has done
as much as full thrust would in

    integral of (1 - exp(-s/T))² ds = t - 2T (1 - exp(-t/T)) + T/2 (1 - exp(-2t/T))

seconds. That times the acceleration gives the speeds in studies 2 and 3.

## Estimator

The vehicle sees only its IMU, the position sensor and the barometer. An
error-state extended Kalman filter with 16 states (position, velocity, attitude,
gyro bias, accelerometer bias, barometer offset) integrates the IMU at 500 Hz and
corrects with the other two when they read something new. It knows the noise in
the data sheets and where the sensors sit, but not their biases. Two seconds of
standing still give it the gyro's bias and its first roll and pitch.

What the telemetry of 70 s of hover says:

- The estimated position is 2.1 cm RMS from the truth (all three axes together),
  where one reading is off by 5, 5 and 10 cm. Flown for 600 s the error does not
  grow: 0.9 to 1.3 cm per axis in every 100 s.
- The filter is consistent: its surprises are 1.001 times as large as it expects
  (mean square, 1 is right).
- The heading drifts, as nothing measures it. The gyro's noise alone explains a
  standard deviation of 3.0 mrad after 68 s; it was 4.3 mrad off. After 600 s it
  had been up to 20.7 mrad off, where 26 mrad is one standard deviation. Real gyro biases
  wander, so a real vehicle would drift more and carry a compass.
- The estimated tilt is wrong by 7 mrad RMS. In steady hover a tilt cannot be told
  from an accelerometer bias of g times that angle, and 0.1 m/s² on two axes is
  14 mrad. The integral of the position loop flies the vehicle level all the same:
  its mean tilt is 0.07 mrad.
- The rotors stay calm: 1.2 rad/s of ripple on 1054, without a cycle.

With `"state": "truth"` the controller reads the simulated state instead, and the
run lists that as an assumption. Studies 5, 6 and 8 do so because they test
something else against an exact answer.

## Controller and its linear design

    a = a_ref + wp² (p_ref - p) + 2 wp (v_ref - v) + integral of ki wp² (p_ref - p)
    force = m (a - g)            thrust, and the direction that z must take
    rate = -wa (attitude error)  torque = J wr (rate - w) + w x J w

with wp = 1.8, wa = 8, wr = 22 and ki = 0.5 rad/s, at 500 Hz. Yaw has 0.4 times wa
and wr. The mixer turns thrust and torques into rotor speeds within 0 and the
largest speed; what does not fit is dropped in the order yaw, thrust, roll and pitch.

Near hover the thrust of a rotor follows its command with the same lag T as its
speed. So roll and pitch obey

    T s³ + s² + wr s + wr wa = 0

By Routh's criterion this is stable while wr > T wr wa, which is T < 1/wa = 125 ms,
whatever wr is. With the position loop around it, where x'' = g θ,

    s³ (T s³ + s² + wr s + wr wa) + wr wa (2 wp s² + wp² s + ki wp²) = 0

and the limit falls to 106.2 ms (`reference.py` finds the roots). That is the
lesson of studies 6, 10 and 11: the loop that lies inside still looks fine with
slow rotors, and the vehicle already swings itself over.

| Rotor lag | Growth of a swing, linear | Simulated | Frequency, linear | Simulated |
| --- | --- | --- | --- | --- |
| 90 ms | -0.743 1/s | -0.724 | 13.92 rad/s | 13.94 |
| 100 ms | -0.254 | -0.237 | 13.42 | 13.44 |
| 107 ms | 0.030 | 0.044 | 13.11 | 13.12 |
| 110 ms | 0.140 | 0.146 | 12.98 | 12.99 |

Measured from the pitch between 14 and 20 s, long after a 1 cm move, at 2 kHz on the
true state. The simulated growth is about
0.01 to 0.02 1/s higher, as commands 0.25 ms old explain. The tests repeat 100 and
110 ms. Past the limit the swing grows until the tilt limit and the
rotors' limits cut it, and that ends in a tumble. Between 106 and about 115 ms that can take
longer than the flight, so the studies leave that range out.

Why `attitude-step` allows 1.5 %: the design is continuous, the controller runs at
500 Hz. The difference goes from 0.94 % to 0.10 % when the controller runs at 4 kHz
with a step of 0.25 ms, so it comes from sampling and not from a wrong model.

## Air

Study 8 puts the vehicle into a stream of 4 m/s. The drag is D = ρ C A v²/2 =
0.0784 N. In equilibrium the horizontal part of the thrust equals D and the
vertical part m g, so the vehicle leans by atan(D/(m g)) and the rotors turn at
sqrt(sqrt((m g)² + D²)/(4 kT)).

## Limits

- Static thrust only: no inflow, ground effect, blade flapping or drag of the
  rotors in forward flight. Above a few m/s real thrust and drag differ clearly.
- The blades have no angular momentum: no gyroscopic torque, and no extra yaw kick
  when a rotor speeds up.
- No vibration reaches the IMU. On a real frame it is often larger than the
  sensor's own noise.
- No battery: full thrust is always there. The power is what the propellers give
  to the air; the battery gives more.
- The controller knows the inertia and the rotor coefficients exactly. In `mission`
  it believes the vehicle is 5 % too heavy, which costs 13 cm at take-off.
- Position readings have white noise and never drop out.
