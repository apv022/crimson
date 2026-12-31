# Motor heating co-simulation

A 12 V brushed DC motor warms its winding; the warmer copper has more
resistance, which changes the current and so the heat. The loop runs both ways.

- `one-model`: everything in one Modelica model that Crimson writes from
  numbers. Safe to run.
- `coupled`: `models/motor.mo` and `models/winding.mo` are exported as FMUs and
  stepped together every second.
- `coupling-step`: the same pair for the first 10 s at 40, 20 and 10 ms. The
  error is first order in the step (observed order 0.92).
- `oscillator`: `models/oscillator.mo` against the closed form.

The last three compile and run code from the project's model files, so an agent
needs the owner's approval for them.

Reference for the steady state: R i^2 = (T - 20) / Rth with
R = R0 (1 + alpha (T - 20)) and i = b V / (b R + K^2). Solving for T gives
36.68242 degC, and the speed (V - R i) / K is 197.8382 rad/s. Both approaches
must land within 0.001 K and 0.001 rad/s.

Known limit: at start the current is six times its steady value for a fraction
of a second (time constant J R / (b R + K^2) = 0.17 s). A communication step
longer than that skips over the burst of heat, about 0.5 K here, and the
transient is wrong until it has decayed; the steady state is not affected.

Needs OpenModelica (`omc`) and FMPy; `docs/domains/systems.md` says how to
install them.
