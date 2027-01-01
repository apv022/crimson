# Signals and controls

Code: `internal/adapters/signals`. Skill: `skills/signals-controls`. All four
operations are safe and need Python 3 with NumPy and SciPy.

## Operations

| Operation | What it does |
| --- | --- |
| `signals.system` | Transfer function in s or z, or A, B, C, D, with dead time: Bode diagram, poles and zeros, step and impulse response, bandwidth, resonance, all gain and phase margins, closed-loop stability, controllability and observability ranks |
| `signals.pid` | A plant under PID control: setpoint and load steps, dead time, actuator limits with or without anti-windup, sampled controller, margins, overshoot, rise and settling time, IAE |
| `signals.filter` | Butterworth, Chebyshev 1 and 2, elliptic, Bessel and windowed FIR filters, applied to a table column or a formula, once or forwards and backwards |
| `signals.spectrum` | Amplitude spectrum with five windows, interpolated peaks, harmonic distortion, Welch power spectral density |

## How the numbers are made

- Transfer functions are read by the safe expression parser and worked out as
  polynomials. Nothing is evaluated as code.
- Responses use the exact matrix exponential of the system, so they are exact at the output
  points. `signals.pid` without limits, dead time or sampling is exact too;
  otherwise it steps through time and reports how much a doubled step changes
  the result.
- Margins come from the frequency response on a dense grid with refined
  crossings, so dead time is treated exactly.
- Closed-loop stability comes from the poles. Dead time enters there as an 8th
  order Pade approximation. A sampled controller is judged with half a sample
  of extra dead time.
- Filters run as second-order sections.

## Not supported

Root locus, Nyquist and Nichols plots, LQR, observers, automatic PID tuning
(use a study's sweep or optimise instead), MIMO margins, nonlinear plants,
plants with direct feedthrough under PID, adaptive filters, spectrograms.

A narrow resonance between grid points could in principle hide a crossover;
the grid is refined around every pole and zero to avoid it. Transfer
functions of high order (above about 20) lose accuracy; use state space.

## Tested with

Python 3.12, NumPy 1.26.4, SciPy 1.11.4 on Ubuntu 24.04. References: closed
formulas for second-order systems, dead time (method of steps), actuator
limits and Butterworth filters. Margins of a fourth-order loop and the step
response of a two-input state-space model agree with the Octave `control`
package 4.0.1 (SLICOT), an independent implementation: to 1e-6 dB and degrees,
and 1e-7.

Install: `sudo apt install python3-numpy python3-scipy` or
`sudo pacman -S python-numpy python-scipy` (Arch not run). Licence of both:
BSD-3-Clause. Upstream:
[scipy.signal](https://docs.scipy.org/doc/scipy/reference/signal.html).

Crossovers are followed beyond the plotted range, down to weak integrators and
up to high gains. The delay margin is the smallest over all gain crossovers,
which need not be the one with the smallest phase margin. Spectrum peaks between
two lines are read with the shape of the chosen window.
