#!/usr/bin/env python3
"""The reference values that the studies check against, from formulas alone.

    python3 reference.py                       print them
    python3 reference.py telemetry.csv [kg]    hold a recorded run of arm.urdf
                                               against Newton and Euler

Standard library only. It shares models/inertia.py with the model file and
nothing with the simulation. README.md has the derivations.
"""
import csv
import json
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


# Newton-Euler, link by link in the links' own axes.

JOINTS = ("base_yaw", "shoulder", "elbow", "wrist")
CHAIN = (  # link, joint axis, where the joint sits in the link before it
    ("turntable", (0, 0, 1), (0, 0, 0.1)),
    ("upper_arm", (0, -1, 0), (0, 0, 0.06)),
    ("forearm", (0, -1, 0), (0.30, 0, 0)),
    ("hand", (0, -1, 0), (0.25, 0, 0)),
)
ROTOR = (3e-6 * 100**2, 3e-6 * 100**2, 1.5e-6 * 100**2, 5e-7 * 80**2)  # Jr gear^2
VISCOUS = (0.3, 0.3, 0.15, 0.03)
DRY = (0.3, 0.3, 0.15, 0.04)


def cross(a, b):
    return (a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0])


def add(*v):
    return tuple(map(sum, zip(*v)))


def scale(k, v):
    return (k * v[0], k * v[1], k * v[2])


def turn(axis, angle, v):
    """Rodrigues: v turned by angle about a unit axis."""
    c, s = math.cos(angle), math.sin(angle)
    along = (1 - c) * sum(x * y for x, y in zip(axis, v))
    return add(scale(c, v), scale(s, cross(axis, v)), scale(along, axis))


def solids(payload):
    """Mass, centre and principal inertia of each moving link; the payload is part of the hand."""
    out = []
    for name, _, _ in CHAIN:
        parts = list(LINKS[name])
        if name == "hand" and payload:
            parts.append(((payload, [payload * 0.05**2 / 6] * 3), (0.085, 0, 0)))
        m, com, inertia = combine(parts)
        out.append((m, tuple(com), tuple(inertia[:3])))
    return out


def newton_euler(links, q, v, a):
    """Torque about each joint for the motion q, v, a: outwards for the
    accelerations, inwards for the forces (Featherstone 2008, section 5.3, in
    three-vectors). Gravity is an upward acceleration of the base."""
    w, dw, acc = (0, 0, 0), (0, 0, 0), (0, 0, G)
    forces = []
    for (_, axis, at), (m, com, inertia), q1, v1, a1 in zip(CHAIN, links, q, v, a):
        acc = turn(axis, -q1, add(acc, cross(dw, at), cross(w, cross(w, at))))  # of the joint, in the link's axes
        w, dw = turn(axis, -q1, w), turn(axis, -q1, dw)
        dw = add(dw, scale(a1, axis), cross(w, scale(v1, axis)))
        w = add(w, scale(v1, axis))
        f = scale(m, add(acc, cross(dw, com), cross(w, cross(w, com))))
        spin = tuple(i * x for i, x in zip(inertia, w))
        n = add(tuple(i * x for i, x in zip(inertia, dw)), cross(w, spin))
        forces.append((f, add(n, cross(com, f))))
    out, force, moment = [], (0, 0, 0), (0, 0, 0)
    for k in reversed(range(len(CHAIN))):
        f, n = forces[k]
        if k + 1 < len(CHAIN):  # what the next link takes, moved to this joint
            _, axis, at = CHAIN[k + 1]
            force, moment = turn(axis, q[k + 1], force), turn(axis, q[k + 1], moment)
            moment = add(moment, cross(at, force))
        force, moment = add(force, f), add(moment, n)
        out.append(sum(x * y for x, y in zip(CHAIN[k][1], moment)))
    return out[::-1]


def drive_torque(links, q, v, a):
    """What the drives must give: the links, the rotors behind the gears, and friction."""
    still = 1e-3  # rad/s; at rest dry friction can be anything up to its limit
    return [t + j * a1 + b * v1 + (math.copysign(d, v1) if abs(v1) > still else 0.0)
            for t, j, b, d, v1, a1 in zip(newton_euler(links, q, v, a), ROTOR, VISCOUS, DRY, v, a)]


def quantity(text):
    """"1.4 s" in s, "30 deg" in rad."""
    n, unit = str(text).split()
    return float(n) * {"s": 1.0, "deg": math.pi / 180}[unit]


def read(experiment):
    with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "experiments", experiment), encoding="utf-8") as f:
        return json.load(f)


def planned(experiment):
    """Times, positions, speeds and accelerations of an experiment's path, every 5 ms."""
    e = read(experiment)
    at, rows = [], []
    last = {j: quantity(e["initial"]["joints"][j]) for j in JOINTS}
    for w in e["control"]["waypoints"]:
        last.update({j: quantity(v) for j, v in w["joints"].items()})
        at.append(quantity(w["time"]))
        rows.append([last[j] for j in JOINTS])
    out, n = [], round(quantity(e["simulation"]["duration"]) / 0.005)
    for i in range(n + 1):
        t, k = i * 0.005, 0
        while k + 2 < len(at) and t >= at[k + 1]:
            k += 1
        span = at[k + 1] - at[k]
        s = min(1.0, max(0.0, (t - at[k]) / span))
        p, dp, ddp = s**3 * (10 - 15 * s + 6 * s * s), 30 * s**2 * (1 - s) ** 2 / span, 60 * s * (1 - s) * (1 - 2 * s) / span**2
        move = [b - a for a, b in zip(rows[k], rows[k + 1])]
        out.append((t, [a + p * d for a, d in zip(rows[k], move)], [dp * d for d in move], [ddp * d for d in move]))
    return out


def carry(payload):
    """Peak and RMS drive torque of every joint on the path of experiments/carry.json."""
    links = solids(payload)
    torque = [drive_torque(links, q, v, a) for _, q, v, a in planned("carry.json")]
    return {j: (max(abs(x[i]) for x in torque), math.sqrt(sum(x[i] ** 2 for x in torque) / len(torque))) for i, j in enumerate(JOINTS)}


def warm_up(experiment, joint, payload, cycles=1):
    """Winding temperature at the end of an experiment's path, driven so many
    times: i = tau/(eff k) where the motor pushes the load, tau eff/k where the
    load pushes the motor."""
    i = JOINTS.index(joint)
    r, _, _, eff, rth, c = MOTORS[joint]
    links, temp, path = solids(payload), 25.0, planned(experiment)
    if cycles > 1:
        path = [x for x in path if x[0] <= quantity(read(experiment)["control"]["waypoints"][-1]["time"])]
    amps = []
    for t, q, v, a in path[:-1]:
        tau = drive_torque(links, q, v, a)[i]
        amps.append(current(joint, tau) * (eff**2 if tau * v[i] < 0 else 1))
    for now in amps * cycles:
        temp += 0.005 / c * (now**2 * r * (1 + 0.00393 * (temp - 20)) - (temp - 25) / rth)
    return temp, max(map(abs, amps))


def motor_step(volts=6.0, t=0.3, payload=1.0):
    """The stretched arm turning about its base on a voltage step, with
    J w' = eff k i - b w and L i' = V - R i - k w, both from rest: two real poles."""
    r, kt, gear, eff, _, _ = MOTORS["shoulder"]
    el, k, b = 0.4e-3, kt * gear, 0.3
    at = (0.0, 0.0, 0.30, 0.55)
    inertia = ROTOR[0] + sum(i[2] + m * (x + com[0]) ** 2 for (m, com, i), x in zip(solids(payload), at))
    end = volts * eff * k / (r * b + eff * k * k)
    half, prod = (r / el + b / inertia) / 2, (r * b + eff * k * k) / (el * inertia)
    p1, p2 = -half + math.sqrt(half**2 - prod), -half - math.sqrt(half**2 - prod)

    def speed(t):
        return end * (1 - (p2 * math.exp(p1 * t) - p1 * math.exp(p2 * t)) / (p2 - p1))

    def amps(t):
        slope = -end * p1 * p2 * (math.exp(p1 * t) - math.exp(p2 * t)) / (p2 - p1)
        return (inertia * slope + b * speed(t)) / (eff * k)

    angle = end * (t - (p2 / p1 * math.expm1(p1 * t) - p1 / p2 * math.expm1(p2 * t)) / (p2 - p1))
    top = max(amps(n * 1e-6) for n in range(20000))

    def reach(share):  # of the last value, by halving
        lo, hi = 0.0, 2.0
        for _ in range(60):
            mid = (lo + hi) / 2
            lo, hi = (mid, hi) if speed(mid) < share * speed(t) else (lo, mid)
        return lo
    return {"inertia": inertia, "angle": angle, "speed": speed(t), "emf": k * speed(t), "peak": top, "rise": reach(0.9) - reach(0.1),
            "capacitor": inertia / (eff * k * k), "resistor": eff * k * k / b}


def compare(path, payload):
    """A recorded run against Newton and Euler. With every step recorded the
    accelerations are differences of the speeds, exactly as the integrator made them."""
    with open(path, encoding="utf-8") as f:
        rows = list(csv.reader(f))
    col = {name: i for i, name in enumerate(rows[0])}
    data = [[float(r[col[name]] or "nan") for name in ["time [s]"] + [j + " [rad]" for j in JOINTS] + [j + " speed [rad/s]" for j in JOINTS]
             + [j + " torque [N*m]" for j in JOINTS]] for r in rows[1:]]
    links, gap, size, used = solids(payload), [0.0] * 4, [0.0] * 4, [0] * 4
    for r, s in zip(data, data[1:-1]):
        dt = s[0] - r[0]
        v0, v1 = r[5:9], s[5:9]
        want = newton_euler(links, r[1:5], v0, [(b - a) / dt for a, b in zip(v0, v1)])
        for i in range(4):
            if min(abs(v0[i]), abs(v1[i])) < 0.05 or v0[i] * v1[i] < 0:
                continue  # near standstill dry friction is not at its limit, so the motion does not tell it
            need = want[i] + ROTOR[i] * (v1[i] - v0[i]) / dt + VISCOUS[i] * v1[i] + math.copysign(DRY[i], v1[i])
            gap[i], size[i], used[i] = max(gap[i], abs(need - r[9 + i])), max(size[i], abs(need)), used[i] + 1
    worst = 0.0
    for j, g, z, n in zip(JOINTS, gap, size, used):
        print(f"{j:9} {n:6} moving steps, torque up to {z:.4f} N m, largest difference {g:.2e} N m")
        worst = max(worst, g / z if z else 0)
    print(f"largest difference over largest torque: {worst:.3e}")
    return worst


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


def grip_needed(mass, mu, lift=0.0):
    """Force of each of two fingers that lifts a block by friction alone: 2 mu N = m (g + a)."""
    return mass * (G + lift) / (2 * mu)


def main():
    if len(sys.argv) > 1:
        compare(sys.argv[1], float(sys.argv[2]) if len(sys.argv) > 2 else 1.0)
        return
    print("Level arm, 1 kg payload")
    for j in MOTORS:
        tau = holding(j, 1.0)
        i = current(j, tau)
        t120, end = winding(j, i, 120)
        print(f"  {j:9} {tau:.4f} N m, {i:.4f} A, winding {t120:.2f} degC after 120 s, {end:.2f} degC in the end")
    for m in (0, 0.5, 1, 1.5, 2):
        tau = holding("shoulder", m)
        print(f"  payload {m} kg: shoulder {tau:.3f} N m, {current('shoulder', tau):.3f} A")
    print("Carried along the path, drive torque")
    for j, (peak, rms) in carry(1.0).items():
        print(f"  {j:9} peak {peak:.3f} N m, RMS {rms:.3f} N m")
    for j in ("shoulder", "elbow"):
        print(f"  {j:9} winding {warm_up('carry.json', j, 1.0, 10)[0]:.2f} degC after ten rounds, 108 s")
    peak = carry(1.0)["shoulder"][0]
    print(f"  peak torque of the shoulder as a force at 0.3 m: {peak / 0.3:.2f} N, wall stress 100 mm from the root {peak / 0.3 * 200 * 20 / 74191.9:.4f} MPa")
    (peak, at), inertia = lift(1.0)
    print(f"Fast lift: inertia about the shoulder {inertia:.5f} kg m^2, peak torque {peak:.3f} N m {at:.3f} s into the move, {peak / 0.3:.2f} N at 0.3 m")
    force, ro, ri, length = peak / 0.3, 20.0, 16.0, 300.0  # N, mm
    area = math.pi / 4 * (ro**4 - ri**4)
    print(f"Upper arm tube: I = {area:.1f} mm^4, stress {force * length * ro / area:.3f} MPa at the root and {force * 200 * ro / area:.3f} MPa 100 mm from it,")
    print(f"  deflection {force * length**3 / (3 * 68900 * area):.4f} mm (Euler-Bernoulli)")
    step = motor_step()
    print(f"6 V on the base motor: inertia {step['inertia']:.5f} kg m^2, {step['angle']:.6f} rad and {step['speed']:.6f} rad/s after 0.3 s, peak current {step['peak']:.4f} A,")
    print(f"  as a circuit {step['capacitor']:.7f} F and {step['resistor']:.3f} ohm: {step['emf']:.5f} V at the end, {1000 * step['rise']:.3f} ms from 10 to 90 %")
    a = 10 / math.sqrt(3) * 0.125 / 1.1**2  # peak of the quintic, 125 mm in 1.1 s
    print(f"Grip on 0.5 kg with friction 0.8: {grip_needed(0.5, 0.8):.3f} N to hold, {grip_needed(0.5, 0.8, a):.3f} N to lift at {a:.3f} m/s^2")


if __name__ == "__main__":
    main()
