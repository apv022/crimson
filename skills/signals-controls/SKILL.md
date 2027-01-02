---
name: signals-controls
description: Analyse signals and control loops through Crimson. Use for Bode diagrams, step and impulse responses, poles and zeros, gain and phase margins, state-space models, PID simulation with dead time, actuator limits and sampling, digital filter design and filtering of recorded signals, FFT spectra, harmonic distortion and power spectral density.
license: AGPL-3.0-only
compatibility: Needs Crimson and Python 3 with NumPy and SciPy.
---

# Signals and controls

## Choose an operation

| Question | Operation |
| --- | --- |
| How does G(s), G(z) or A, B, C, D behave; is the loop stable | `signals.system` |
| How does a PID loop respond, with real limits | `signals.pid` |
| Remove noise or a band from a signal | `signals.filter` |
| Which frequencies are in a signal | `signals.spectrum` |

`sol do crimson.capability --operation signals.pid --json` gives the input schema and the metrics.

## Commands

Commands are Sol actions. The MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON`
take the same JSON.

```sh
sol do crimson.project_create --json --args '{"name": "demo"}'
sol do crimson.run --json --args '{"project": "demo", "operation": "signals.system", "wait": 50, "params": {"system": "2/(s*(s+1)*(s+2))"}}'
sol do crimson.run --json --args '{"project": "demo", "operation": "signals.pid", "wait": 50, "params": {
  "plant": "1/s", "kp": 1, "ki": 0, "delay": "1 s", "duration": "40 s"}}'
sol do crimson.run --json --args '{"project": "demo", "operation": "signals.spectrum", "wait": 50, "params": {
  "signal": "3*sin(2*pi*50*t) + 0.3*sin(2*pi*150*t)", "window": "rectangular"}}'
sol do crimson.run --json --args '{"project": "demo", "operation": "signals.filter", "wait": 50, "params": {
  "file": "data/log.csv", "column": "voltage", "cutoff": "80 Hz", "order": 4, "zero_phase": true}}'
```

Signal files need a time column (`t [s]`, `time [ms]`) or a sampling `rate`.
A time column named `t` or `time` is found on its own and wins over `rate`.

## Known answers

| Input | Result |
| --- | --- |
| `2/(s*(s+1)*(s+2))` | `gain_margin_db` 9.5424, `phase_crossover` 0.22508 Hz |
| `1/(s^2 + 0.4*s + 1)` | `overshoot` 52.662 %, `resonance_frequency` 0.152656 Hz |
| Plant `1/s`, Kp 1, dead time 1 s | `overshoot` 50 %, `peak_time` 3 s exactly; the run gives 50.1 and 3.001 from its time step |
| The spectrum above | `peak_amplitude` 3, `thd` 10 % |
| Butterworth at its cutoff | `gain_at_cutoff_db` -3.0103 (twice that with `zero_phase`) |

## Conventions

- Frequencies are in Hz, never rad/s. Phase margin in degrees.
- Margins and `closed_loop_stable` treat the given system as a loop gain with
  unity negative feedback. `stable` is about the system itself.
- `gain_margin_db` is the crossover closest to 0 dB. A loop that is unstable
  without feedback can have a margin below 0 and still be stable: read
  `closed_loop_stable`.
- PID: u = Kp e + Ki integral(e) + Kd de/dt, parallel form, derivative
  filtered with `derivative_filter`. Convert from Ti and Td with Ki = Kp/Ti,
  Kd = Kp Td.
- A disturbance is added to the controller output at the plant input.

## Tuning

Put the loop in a study and sweep or optimise one gain:

```json
{"format": "crimson-study/1", "title": "Tune Ki", "operation": "signals.pid",
 "params": {"plant": "1/((s+1)*(0.2*s+1))", "kp": 4, "ki": 3},
 "optimize": {"param": "ki", "from": 1, "to": 8, "metric": "iae", "goal": "min"},
 "checks": [{"metric": "phase_margin", "op": ">=", "value": "45 deg"}]}
```

A loop that moves a robot or a motor with a gear, current limit and sensors goes
from here to the skill `robotics-simulation`.

## Limits and recovery

- "higher degree": the transfer function is not proper; add the missing pole.
- "enter dead time as the delay": `exp(-s*T)` is not accepted in the formula.
- One input and output at a time; for others set `input` and `output`.
- With dead time, closed-loop stability uses an 8th order Pade approximation;
  time responses use the exact dead time (`signals.pid`).
- With limits, dead time or sampling the PID simulation steps through time:
  read `time_step_change`.
- Uneven sampling is interpolated with a warning, which distorts high
  frequencies. A cutoff must be below half the sampling rate.
- No root locus, LQR, observers, nonlinear plants or MIMO margins.
