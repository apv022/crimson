# Experiment Lab

Experiment Lab runs a deterministic, inclusive launch-speed sweep through the
`experiment` request in the dedicated Python/SciPy solver process. It does not
perform random or Monte Carlo sampling. The legacy C++ implementation is kept
as dormant source and is not built or dispatched.

## Sweep and requirement

The sweep evaluates `samples` launch speeds from `speed_min` through
`speed_max`, with uniform spacing and both endpoints included. There must be
between 2 and 100 samples. Speed bounds must be positive, finite numbers, and
the maximum must be strictly greater than the minimum. The first and last
sample are the exact requested bounds.

The optional `angle` defaults to 45 degrees and must be finite in the inclusive
range 0–90 degrees. The optional `minimum_apogee` defaults to 10 metres and
must be a non-negative finite number. A sample passes when its simulated
apogee is greater than or equal to this threshold; equality passes.

Each sampled projectile uses fixed gravity (9.81 m/s²), duration (30 s), and
output cadence (0.02 s), integrated with SciPy `solve_ivp`. The result keeps the existing run contract: tool ID
`experiment-lab`, metadata with sample and pass/fail counts, and two signals
(apogee and threshold) sharing the speed sweep as their `time` values. Each
signal has one value per sample, and passed plus failed always equals the
sample count.

Invalid bounds, sample counts, angles, or thresholds return the solver's normal
JSON error response. The request/result contract is unchanged.
