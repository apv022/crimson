"""Analytic step response of an RC low-pass filter.

Matches circuits/rc-lowpass.crimson-circuit.json: a 5 V step into
R = 1 kΩ and C = 1 µF. Run it, run the circuit, then tick both runs
under Runs: the textbook curve should sit on top of ngspice's V(out).
"""
import math

import crimson

V_step = 5.0      # V
R = 1_000.0       # Ω
C = 1e-6          # F
tau = R * C       # s, the time constant

t_end = 5e-3
n = 501
t = [t_end * i / (n - 1) for i in range(n)]
v_out = [V_step * (1 - math.exp(-ti / tau)) for ti in t]

# How long until the output reaches 63.2 % and 99 % of the step?
t_63 = tau
t_99 = -tau * math.log(0.01)
cutoff_hz = 1 / (2 * math.pi * tau)

print(f"time constant tau = {tau * 1e3:.3f} ms")
print(f"63.2 % after {t_63 * 1e3:.3f} ms, 99 % after {t_99 * 1e3:.3f} ms")
print(f"-3 dB cutoff = {cutoff_hz:.1f} Hz")

crimson.plot(t, v_out, label="V(out)", unit="V", xlabel="time", xunit="s")
