#!/usr/bin/env python3
"""The reference values that the studies check against, from formulas alone.

    python3 reference.py

Standard library only. It shares models/inertia.py with the model file and
nothing with the simulation.
"""
import cmath
import math
import os
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "models"))
sys.dont_write_bytecode = True
from inertia import BODIES, combine  # noqa: E402

G, RHO = 9.80665, 1.225
D, CT, CP = 0.127, 0.1175, 0.0732      # 5 x 3.75 inch propeller at 7937 rpm, UIUC database
KT, KQ = 9.485e-7, 1.194e-8            # as written in the experiments
LAG = 0.030                            # s, first-order lag of a rotor
WP, WA, WR, KI = 1.8, 8.0, 22.0, 0.5   # the controller's bandwidths and integral


def spun_up(t, tau=LAG):
    """Integral of (1 - exp(-t/tau))^2: seconds of full thrust after t seconds from standstill."""
    return t - 2 * tau * (1 - math.exp(-t / tau)) + tau / 2 * (1 - math.exp(-2 * t / tau))


def roots(c):
    """Roots of a polynomial, highest power first (Durand and Kerner)."""
    c = [x / c[0] for x in c]
    scale = 1 + max(abs(x) ** (1 / i) for i, x in enumerate(c) if i)
    z = [scale * cmath.exp(1j * (2 * math.pi * k / (len(c) - 1) + 0.4)) for k in range(len(c) - 1)]
    for _ in range(2000):
        for i, x in enumerate(z):
            p = 0
            for a in c:
                p = p * x + a
            for j, y in enumerate(z):
                if j != i:
                    p /= x - y
            z[i] = x - p
    return z


def attitude(tau):
    """tau s^3 + s^2 + wr s + wr wa: angle feedback through a rate loop and the rotors' lag."""
    return [tau, 1, WR, WR * WA]


def position(tau):
    """x'' = g theta, closed through the attitude loop, with the integral."""
    k = WR * WA
    return [tau, 1, WR, k, k * 2 * WP, k * WP**2, k * KI * WP**2]


def growth(c):
    return max(z.real for z in roots(c))


def limit(loop):
    """The lag at which the loop's fastest-growing root crosses the axis."""
    lo, hi = 0.02, 0.5
    for _ in range(50):
        mid = (lo + hi) / 2
        lo, hi = (mid, hi) if growth(loop(mid)) < 0 else (lo, mid)
    return lo


def step(tau, t):
    """Unit step response of the attitude loop, by partial fractions."""
    c = attitude(tau)
    y = 1 + sum(c[3] / (z * (3 * c[0] * z * z + 2 * z + c[2])) * cmath.exp(z * t) for z in step.roots)
    return y.real


def timing(tau):
    step.roots = roots(attitude(tau))
    h, t, y = 1e-4, 0.0, 0.0
    ten = ninety = None
    while ninety is None:
        t += h
        y = step(tau, t)
        ten = t if ten is None and y >= 0.1 else ten
        ninety = t if y >= 0.9 else None
    peak = max(step(tau, k * 1e-3) for k in range(1500))
    return ninety - ten, max(0.0, peak - 1)


def main():
    mass, com, inertia = combine(BODIES["quad"])
    weight = mass * G
    print(f"Mass {mass:.6f} kg, Izz {inertia[2]:.8f} kg m^2")
    print(f"Propeller: kT = CT rho D^4/(4 pi^2) = {CT * RHO * D**4 / (4 * math.pi**2):.4g} N s^2, kQ = CP rho D^5/(8 pi^3) = {CP * RHO * D**5 / (8 * math.pi**3):.4g} N m s^2")
    w = math.sqrt(weight / (4 * KT))
    print(f"Hover: {w:.2f} rad/s ({w * 30 / math.pi:.0f} rpm), {4 * KQ * w**3:.3f} W; full thrust over weight {4 * KT * 1800**2 / weight:.2f}")
    print(f"Free fall, 1 s: {G:.5f} m/s, {-G / 2:.6f} m")
    a = (4 * KT * 1300**2 - weight) / mass
    print(f"Climb at 1300 rad/s: acceleration {a:.5f} m/s^2, speed after 1 s {(a + G) * spun_up(1) - G:.5f} m/s")
    fast, slow = 1154, 954
    turn = -2 * KQ * (fast**2 - slow**2) / inertia[2]
    print(f"Yaw with {fast} and {slow} rad/s: {turn:.5f} rad/s^2, rate after 1 s {turn * spun_up(1):.5f} rad/s")
    drag = RHO * 1 * 0.008 * 4**2 / 2
    print(f"Draught of 4 m/s: drag {drag:.5f} N, lean {math.atan(drag / weight):.7f} rad, rotors {math.sqrt(math.hypot(weight, drag) / (4 * KT)):.3f} rad/s")
    sd, n, dt, span = math.radians(0.08), 1000, 0.002, 68.0
    print(f"Heading after {span:g} s: sd {sd * math.sqrt(span**2 / n + span * dt):.5f} rad from the gyro's noise (bias known from {n} readings, and the random walk)")
    print(f"Attitude loop: lag limit {limit(attitude) * 1000:.2f} ms (1/wa = {1000 / WA:g} ms); position loop: {limit(position) * 1000:.2f} ms")
    for ms in (10, 30, 60, 90, 120, 150):
        rise, over = timing(ms / 1000)
        print(f"  lag {ms:3} ms: attitude growth {growth(attitude(ms / 1000)):8.4f} 1/s, position growth {growth(position(ms / 1000)):8.4f} 1/s, rise {rise:.4f} s, overshoot {100 * over:.2f} %")


if __name__ == "__main__":
    main()
