#!/usr/bin/env python3
"""The reference values that the studies check against, from formulas alone.

    python3 reference.py

Standard library only. It shares models/inertia.py with the model file and
nothing with the simulation.
"""
import math
import os
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "models"))
sys.dont_write_bytecode = True
from inertia import LINKS, combine  # noqa: E402

G = 9.80665
ORIGIN = {"upper_arm": 0.0, "forearm": 0.30, "hand": 0.55}  # link frames along the stretched arm
LOAD_AT = 0.635  # centre of the payload
MOTORS = {  # resistance, torque constant, gear, efficiency, thermal resistance, capacity
    "shoulder": (1.1, 0.068, 100, 0.8, 4, 40),
    "elbow": (2.3, 0.036, 100, 0.8, 6, 25),
    "wrist": (4.0, 0.020, 80, 0.75, 10, 12),
}
AXIS = {"shoulder": 0.0, "elbow": 0.30, "wrist": 0.55}


def parts(payload):
    """(mass, distance from the shoulder, inertia about its own centre) of everything that moves."""
    out = []
    for name, at in ORIGIN.items():
        m, com, inertia = combine(LINKS[name])
        out.append((m, at + com[0], inertia[1]))
    return out + [(payload, LOAD_AT, payload * 0.05**2 / 6)]


def holding(joint, payload):
    """Gravity torque of the level, stretched arm at a joint: sum of m g (x - x_joint)."""
    a = AXIS[joint]
    return G * sum(m * (x - a) for m, x, _ in parts(payload) if x > a)


def current(joint, torque):
    _, k, gear, eff, _, _ = MOTORS[joint]
    return torque / (k * gear * eff)


def winding(joint, amps, t, ambient=25.0, alpha=0.00393):
    """C dT/dt = i^2 R (1 + alpha (T - 20)) - (T - Ta)/Rth, solved for a constant current."""
    r, _, _, _, rth, c = MOTORS[joint]
    p = amps**2 * r
    k = 1 / rth - alpha * p
    end = (p * (1 - 20 * alpha) + ambient / rth) / k
    return end + (ambient - end) * math.exp(-k * t / c), end


def lift(payload, angle=math.radians(60), span=0.8):
    """Peak drive torque when the stretched arm turns about the shoulder on a
    quintic: one rigid body, tau = (I + Jr) q'' + sum(m g x) cos q + b q' + friction."""
    body = parts(payload)
    inertia = sum(i + m * x * x for m, x, i in body) + 3e-6 * 100**2
    gravity = G * sum(m * x for m, x, _ in body)
    best = (0, 0)
    for k in range(8001):
        s = k / 8000
        q = angle * s**3 * (10 - 15 * s + 6 * s * s)
        v = angle * 30 * s**2 * (1 - s) ** 2 / span
        a = angle * 60 * s * (1 - s) * (1 - 2 * s) / span**2
        friction = 0.3 if v > 1e-3 else 0.0
        best = max(best, (inertia * a + gravity * math.cos(q) + 0.3 * v + friction, s * span))
    return best, inertia


def main():
    print("Level arm, 1 kg payload")
    for j in MOTORS:
        tau = holding(j, 1.0)
        i = current(j, tau)
        t120, end = winding(j, i, 120)
        print(f"  {j:9} {tau:.4f} N m, {i:.4f} A, winding {t120:.2f} degC after 120 s, {end:.2f} degC in the end")
    for m in (0, 0.5, 1, 1.5, 2):
        tau = holding("shoulder", m)
        print(f"  payload {m} kg: shoulder {tau:.3f} N m, {current('shoulder', tau):.3f} A")
    (peak, at), inertia = lift(1.0)
    print(f"Fast lift: inertia about the shoulder {inertia:.5f} kg m^2, peak torque {peak:.3f} N m {at:.3f} s into the move, {peak / 0.3:.2f} N at 0.3 m")
    force, ro, ri, length = peak / 0.3, 20.0, 16.0, 300.0  # N, mm
    area = math.pi / 4 * (ro**4 - ri**4)
    print(f"Upper arm tube: I = {area:.1f} mm^4, stress {force * length * ro / area:.3f} MPa at the root and {force * 200 * ro / area:.3f} MPa 100 mm from it,")
    print(f"  deflection {force * length**3 / (3 * 68900 * area):.4f} mm (Euler-Bernoulli)")


if __name__ == "__main__":
    main()
