# Series RLC

A 5 V step source, 10 ohm, 1 mH and 1 uF in series, solved by ngspice in
time and in frequency. Every number has a textbook formula to compare with.

| Quantity | Formula | Value |
| --- | --- | --- |
| Resonance f0 | 1 / (2 pi sqrt(L C)) | 5032.92 Hz |
| Quality factor Q | sqrt(L/C) / R | 3.16228 |
| Damping ratio zeta | R/2 sqrt(C/L) = 1/(2Q) | 0.158114 |
| Ringing frequency | f0 sqrt(1 - zeta^2) | 4969.61 Hz |
| Overshoot | exp(-pi zeta / sqrt(1 - zeta^2)) | 60.468 % |
| Time of the peak | 1 / (2 x ringing frequency) | 100.611 us |
| Bandwidth of the current | R / (2 pi L) | 1591.55 Hz |
| Peak of the capacitor voltage | f0 sqrt(1 - 2 zeta^2) | 4905.48 Hz |
| Its -3 dB point | f0 sqrt(1 - 2 zeta^2 + sqrt((1 - 2 zeta^2)^2 + 1)) | 7681.29 Hz |

The formulas follow from the loop equation L C v'' + R C v' + v = V.

## Studies

- `step-response`: capacitor voltage and loop current after the step.
- `resonance`: loop current against frequency. Its peak is f0.
- `low-pass`: capacitor voltage against frequency. Its peak is a little below
  f0, which is why resonance is read from the current.
- `damping-sweep`: the step response at 5, 10, 20 and 40 ohm. Expected
  overshoot: 77.95, 60.47, 35.09 and 7.69 %.

`circuits/rlc.cir` is the same circuit as a SPICE netlist. Use it as the
`netlist` parameter in place of `components`.

## Known limits

- The parts are ideal. A real 1 mH inductor has winding resistance and
  capacitance that lower Q.
- The damping ratio is measured from the decay of the ringing, so it is
  missing when the response barely rings (40 ohm here).
- Tolerances cover the time step (0.5 us) and the interpolation between 200
  frequencies per decade. They are not tuned to the result.
