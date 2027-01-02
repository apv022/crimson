#!/usr/bin/env python3
"""The reference values that the studies check against, from formulas alone.

    python3 reference.py

Standard library only. It shares models/inertia.py with the model file and
nothing with the simulation. README.md has the derivations.
"""
import math
import os
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "models"))
sys.dont_write_bytecode = True
from inertia import BODIES, combine  # noqa: E402

G = 9.80665
RADIUS, TRACK, CASTER = 0.04, 0.20, 0.12  # m; the caster is that far ahead of the axle
R, KT, GEAR, EFF, VISCOUS, DRY = 2.4, 0.0127, 30, 0.7, 0.002, 0.01
K = KT * GEAR  # V*s/rad and, times the efficiency, N*m/A at the wheel


def whole():
    """Mass of the robot, and its centre: ahead of the axle and above the floor."""
    parts = [combine(solids)[:2] for solids in BODIES.values()]  # every body's origin is level with the axle
    mass = sum(m for m, _ in parts)
    return mass, sum(m * com[0] for m, com in parts) / mass, RADIUS + sum(m * com[2] for m, com in parts) / mass


def wheel_speed(volts, load=0.0):
    """Steady speed of a wheel that carries a torque: V = R i + K w, EFF K i = b w + friction + load."""
    return (volts - R * (DRY + load) / (EFF * K)) / (K + R * VISCOUS / (EFF * K))


def circle(left, right):
    """Steady circle on constant voltages, by iteration. The centre of mass lies
    ahead of the axle, and only the wheels hold the robot sideways, so the wheels
    must also give the couple m v w x and the force m w^2 x."""
    mass, ahead, _ = whole()
    wl, wr = wheel_speed(left), wheel_speed(right)
    for _ in range(100):
        v, w = RADIUS * (wl + wr) / 2, RADIUS * (wr - wl) / TRACK
        couple, back = mass * v * w * ahead / TRACK, mass * w * w * ahead / 2
        wl, wr = wheel_speed(left, RADIUS * (-couple - back)), wheel_speed(right, RADIUS * (couple - back))
    return wl, wr, v, w, v / w


def traction(mu):
    """Largest acceleration over g, and the tangent of the steepest slope: the
    wheels carry m (g (L - x) + a h)/L and grip with mu times that."""
    _, ahead, height = whole()
    return mu * (CASTER - ahead) / (CASTER - mu * height)


def spinning_start(mu, volts, t):
    """Speed after t with the wheels spinning on the floor. Their spin-up presses
    the axle down a little more: that angular momentum goes through the chassis."""
    mass, _, height = whole()
    a = G * traction(mu)
    push = mass * a / 2 * RADIUS  # torque of the floor on one wheel
    spin = 2 * combine(BODIES["left_wheel"])[2][1] * wheel_speed(volts, push)
    return a * t + mu * spin / (CASTER - mu * height) / mass


def sliding_down(mu, slope, t):
    """Speed after t on a slope that is too steep, with the wheels turning uphill."""
    return G * (math.sin(slope) - math.cos(slope) * traction(mu)) * t


def biased_gyro(bias, speed, accel, t, gain=3.0, dt=0.01):
    """Sideways error of a robot that holds the heading of a gyro with a bias. It
    turns at -bias once the heading loop (1/gain) has settled."""
    y = believed = heading = v = 0.0
    for _ in range(round(t / dt)):
        v = min(speed, v + 2 * accel * dt)
        rate = -gain * believed
        heading += rate * dt
        believed += (rate + bias) * dt
        y += v * math.sin(heading) * dt
    return y, heading


def heading_noise(sigma, rate, calibrate, t):
    """Standard deviation of the heading after t: the bias is known to
    sigma/sqrt(n) from n readings at rest, and white noise adds up as a random walk."""
    return math.hypot(sigma / math.sqrt(calibrate * rate) * t, sigma * math.sqrt(t / rate))


def main():
    mass, ahead, height = whole()
    print(f"Robot: {mass:.5f} kg, centre of mass {1000 * ahead:.3f} mm ahead of the axle and {1000 * height:.3f} mm above the floor")
    w = wheel_speed(6)
    print(f"6 V on both wheels: {w:.4f} rad/s, {RADIUS * w:.5f} m/s")
    wl, wr, v, turn, r = circle(3, 6)
    print(f"3 V and 6 V: wheels {wl:.4f} and {wr:.4f} rad/s, {v:.5f} m/s, {turn:.5f} rad/s, radius {1000 * r:.2f} mm")
    for mu in (0.3, 0.8):
        k = traction(mu)
        print(f"Friction {mu}: at most {G * k:.4f} m/s^2, or a slope of {math.degrees(math.atan(k)):.2f} deg")
    print(f"  tips over backwards at {math.degrees(math.atan(ahead / height)):.2f} deg or {G * ahead / height:.3f} m/s^2")
    print(f"  12 V with friction 0.3: {spinning_start(0.3, 12, 0.25):.4f} m/s after 0.25 s")
    print(f"  slope of 18 deg with friction 0.3: {sliding_down(0.3, math.radians(18), 2):.4f} m/s downhill after 2 s")
    y, heading = biased_gyro(0.01, 0.3, 0.6, 20)
    print(f"Gyro bias of 0.01 rad/s for 20 s at 0.3 m/s: {y:.4f} m sideways, heading {heading:.4f} rad")
    print(f"Heading after 1 s of calibration and 20 s of driving: standard deviation {heading_noise(0.005, 100, 1, 20):.5f} rad")


if __name__ == "__main__":
    main()
