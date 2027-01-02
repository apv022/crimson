"""Reference values worked out again from physics, apart from the examples'
own reference.py, and compared with what the studies expect and measure.

    python3 scripts/verify/byhand.py

Inputs are the numbers in the model and experiment files. Needs NumPy and
SciPy, and no physics engine. Exit status 1 if a reference of a study differs
from the value here by more than 15 % of its own tolerance.
"""
import re
import sys
import xml.etree.ElementTree as ET
from math import atan, cos, degrees, exp, pi, radians, sin, sqrt, tan

import numpy as np
from common import EXAMPLES, G, Crimson, experiment, si, table, urdf_links
from scipy import signal
from scipy.integrate import quad, solve_ivp
from scipy.linalg import eigh
from scipy.optimize import brentq, fsolve

WINDING = (1.1, 0.4e-3)  # ohm, H: circuits/motor.cir


def cross(a, b):
    return np.array([a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]])


def turn(axis, q):
    """Rotation by q about a unit axis (Rodrigues)."""
    k = np.array([[0, -axis[2], axis[1]], [axis[2], 0, -axis[0]], [-axis[1], axis[0], 0]])
    return np.eye(3) + sin(q) * k + (1 - cos(q)) * k @ k


class Chain:
    """Newton and Euler for a serial chain on a fixed base: outward speeds and
    accelerations, inward forces. World axes throughout."""

    def __init__(self, path, payload=1.0, edge=0.05):
        links, joints = urdf_links(path)
        links["payload"] = (payload, np.zeros(3), np.eye(3) * payload * edge**2 / 6)
        self.joints = [joints[n] for n in ("base_yaw", "shoulder", "elbow", "wrist")]
        self.links = []
        for j in self.joints:
            parts = [(links[j["child"]], np.zeros(3))]
            if j["child"] == "hand":
                parts.append((links["payload"], joints["grip"]["xyz"]))
            self.links.append([(m, at + c, I) for (m, c, I), at in parts])

    def torque(self, q, v, a, gravity=G):
        R, p = np.eye(3), np.zeros(3)
        w = dw = np.zeros(3)
        acc = np.array([0, 0, gravity])  # an upward acceleration stands for the weight
        axes, points, wrench = [], [], []
        for j, parts, qi, vi, ai in zip(self.joints, self.links, q, v, a):
            d = R @ j["xyz"]
            acc = acc + cross(dw, d) + cross(w, cross(w, d))
            p = p + d
            z = R @ j["axis"]
            dw = dw + z * ai + cross(w, z * vi)
            w = w + z * vi
            R = R @ turn(j["axis"], qi)
            axes.append(z), points.append(p)
            F, M = np.zeros(3), np.zeros(3)  # about the joint
            for m, c, I in parts:
                c, I = R @ c, R @ I @ R.T
                f = m * (acc + cross(dw, c) + cross(w, cross(w, c)))
                F += f
                M += cross(c, f) + I @ dw + cross(w, I @ w)
            wrench.append((F, M))
        tau, F, M, last = np.zeros(4), np.zeros(3), np.zeros(3), None
        for i in reversed(range(4)):
            if last is not None:
                M = M + cross(last - points[i], F)
            F, M, last = F + wrench[i][0], M + wrench[i][1], points[i]
            tau[i] = axes[i] @ M
        return tau


def quintic(s):
    return 10 * s**3 - 15 * s**4 + 6 * s**5, 30 * s**2 - 60 * s**3 + 30 * s**4, 60 * s - 180 * s**2 + 120 * s**3


def plan(cfg, names, start):
    """The planned motion of a trajectory: q, v, a at a time."""
    t, rows, last = [], [], dict(start)
    for w in cfg["waypoints"]:
        last.update({k: si(x) for k, x in w["joints"].items()})
        t.append(si(w["time"]))
        rows.append([last[n] for n in names])
    if t[0] > 0:
        t.insert(0, 0.0), rows.insert(0, [start[n] for n in names])
    rows = np.array(rows)

    def at(x):
        if x >= t[-1]:
            return rows[-1], 0 * rows[0], 0 * rows[0]
        k = max(i for i in range(len(t)) if t[i] <= x)
        T, d = t[k + 1] - t[k], rows[k + 1] - rows[k]
        p, v, a = quintic((x - t[k]) / T)
        return rows[k] + d * p, d * v / T, d * a / T**2
    return at


JOINTS = ("base_yaw", "shoulder", "elbow", "wrist")


def drives_along(name, times):
    """Drive torques for the planned motion of an arm experiment: the links, the
    rotors behind the gears, viscous and dry friction."""
    e, chain = experiment("robot-arm", name), Chain(f"{EXAMPLES}/robot-arm/models/arm.urdf")
    act = {a["name"]: a for a in e["actuators"]}
    rotor = [si(act[n]["rotor_inertia"]) * act[n]["gear"] ** 2 for n in JOINTS]
    wet, dry = ([si(act[n][k]) for n in JOINTS] for k in ("viscous_friction", "coulomb_friction"))
    at, out = plan(e["control"], JOINTS, {k: si(v) for k, v in e["initial"]["joints"].items()}), []
    for t in times:
        q, v, a = at(t)
        out.append(chain.torque(q, v, a) + np.multiply(rotor, a) + np.multiply(wet, v) + np.multiply(dry, np.sign(np.round(v, 12))))
    return np.array(out)


def arm():
    path = f"{EXAMPLES}/robot-arm/models/arm.urdf"
    out = []
    e = experiment("robot-arm", "hold-level")
    act = {a["name"]: a for a in e["actuators"]}

    # Statics, by levers alone.
    links, _ = urdf_links(path)
    x0 = {"upper_arm": 0.0, "forearm": 0.3, "hand": 0.55}
    at = {k: (links[k][0], x0[k] + links[k][1][0]) for k in x0}
    at["payload"] = (1.0, 0.55 + 0.085)
    lever = lambda x: G * sum(m * (c - x) for m, c in at.values() if c > x)
    hold = {"shoulder": lever(0), "elbow": lever(0.3), "wrist": lever(0.55)}
    for k, v in hold.items():
        out.append(("holding-torque", f"hold_{k}_torque", v))
    out.append(("holding-torque", "rms_shoulder_current", hold["shoulder"] / (0.068 * 100 * 0.8)))
    out.append(("holding-torque", "hold_wrist_sensor_torque", G * 0.025))

    # Heat: dT/dt by quadrature for a constant current.
    for k, v in hold.items():
        a = act[k]
        i = v / (si(a["torque_constant"]) * a["gear"] * a["efficiency"])
        R = si(a["resistance"]) if "resistance" in a else WINDING[0]
        Rt, C = si(a["thermal"]["resistance"]), si(a["thermal"]["capacitance"])
        s = solve_ivp(lambda t, T: (i * i * R * (1 + 0.00393 * (T - 20)) - (T - 25) / Rt) / C, (0, 120), [25.0], rtol=1e-10, atol=1e-10)
        out.append(("motor-heating", f"final_{k}_temperature", s.y[0, -1]))

    # The base motor: one flywheel. Steiner for every link about the base axis.
    J = links["turntable"][2][2, 2] + 1.0 * 0.05**2 / 6 + sum(m * c * c for m, c in at.values()) + sum(links[k][2][2, 2] for k in x0) + 100**2 * 3e-6
    R, L = WINDING
    s = solve_ivp(lambda t, y: [(6 - R * y[0] - 6.8 * y[1]) / L, (0.8 * 6.8 * y[0] - 0.3 * y[1]) / J, y[1]], (0, 0.3), [0, 0, 0],
                  method="LSODA", rtol=1e-11, atol=1e-13, dense_output=True)
    out.append(("motor-step", "final_base_yaw_speed", s.y[1, -1]))
    out.append(("motor-step", "final_base_yaw_position", s.y[2, -1]))
    out.append(("motor-step", "peak_base_yaw_current", s.y[0].max()))
    out.append(("motor-step", "final", 6.8 * s.y[1, -1]))
    reach = lambda share: brentq(lambda t: s.sol(t)[1] - share * s.y[1, -1], 1e-4, 0.299)
    out.append(("motor-step", "rise_time", reach(0.9) - reach(0.1)))

    # Planned motions.
    names = JOINTS
    drive = drives_along
    carry = drive("carry", np.arange(0, 11.5005, 0.01))
    out.append(("carry", "rms_shoulder_drive_torque", sqrt((carry[:, 1] ** 2).mean())))
    out.append(("carry", "rms_elbow_drive_torque", sqrt((carry[:, 2] ** 2).mean())))
    out.append(("carry", "peak_shoulder_drive_torque", abs(carry[:, 1]).max()))
    # Ten rounds of 10.8 s: the heat of i = tau/(eff k), or tau eff/k while the load drives the motor.
    times = np.arange(0, 10.8, 0.002)
    tau, at = drive("carry", times), plan(experiment("robot-arm", "carry")["control"], names, {})
    speed = np.array([at(t)[1] for t in times])
    for k, j in (("shoulder", 1), ("elbow", 2)):
        a, T = act[k], 25.0
        kg, R = si(a["torque_constant"]) * a["gear"], si(a["resistance"]) if "resistance" in a else WINDING[0]
        i2 = (tau[:, j] / kg * np.where(tau[:, j] * speed[:, j] < 0, a["efficiency"], 1 / a["efficiency"])) ** 2
        for x in np.tile(i2, 10):
            T += 0.002 / si(a["thermal"]["capacitance"]) * (x * R * (1 + 0.00393 * (T - 20)) - (T - 25) / si(a["thermal"]["resistance"]))
        out.append(("end-to-end", f"final_{k}_temperature", T))
    lift = abs(drive("fast-lift", np.arange(0.5, 1.3, 0.001))[:, 1]).max() / 0.3
    out.append(("link-stress", "equivalent_tip_load", lift))
    I = pi / 4 * (20**4 - 16**4)
    out.append(("link-stress", "wall_szz", lift * 200 * 20 / I))  # MPa
    out.append(("link-stress", "max_displacement", lift * 300**3 / (3 * 68.9e3 * I)))  # mm
    return [("robot-arm", *r) for r in out]


def rover_numbers():
    """Mass, centre ahead of the axle and above the floor, inertias, motor."""
    root = ET.parse(f"{EXAMPLES}/mobile-robot/models/rover.xml").getroot()
    vec = lambda s: [float(x) for x in s.split()]
    body = {b.get("name"): b.find("inertial") for b in root.iter("body")}
    mc, mw = float(body["chassis"].get("mass")), float(body["left_wheel"].get("mass"))
    x, _, z = vec(body["chassis"].get("pos"))
    Iz, Iw = vec(body["chassis"].get("fullinertia"))[2], vec(body["left_wheel"].get("fullinertia"))
    M = mc + 2 * mw
    n = {"M": M, "x": mc * x / M, "h": 0.04 + mc * z / M, "r": 0.04, "track": 0.2, "L": 0.12, "J": Iw[1] + 30**2 * 1e-6, "Jw": Iw[1],
         "Izz": Iz + mc * x * x + 2 * (Iw[2] + mw * 0.1**2)}  # Izz about the middle of the axle
    return {**n, "R": 2.4, "Le": 0.5e-3, "kg": 0.0127 * 30, "eff": 0.7, "b": 0.002, "fc": 0.01}


def rover():
    n = rover_numbers()
    M, x, h, r, track, L, R, kg, eff, b, fc = (n[k] for k in ("M", "x", "h", "r", "track", "L", "R", "kg", "eff", "b", "fc"))
    out = []
    w = (6 - R * fc / (eff * kg)) / (kg + R * b / (eff * kg))
    out += [("straight-line", "steady_wheel_speed", w), ("straight-line", "steady_speed", r * w)]

    # The circle. The centre of mass, x ahead of the axle, is pulled towards the
    # centre of the circle: -M x w^2 forwards, M v w sideways, which twists.
    def balance(y):
        v, om = y
        pull = []
        for V, side in ((3, -1), (6, 1)):
            ww = (v + side * om * track / 2) / r
            i = (V - kg * ww) / R
            pull.append(((eff if i * ww > 0 else 1 / eff) * kg * i - b * ww - fc * np.sign(ww)) / r)
        return pull[0] + pull[1] + M * x * om**2, (pull[1] - pull[0]) * track / 2 - M * x * v * om
    v, om = fsolve(balance, (0.4, 1.0), xtol=1e-13)
    out += [("turning-circle", "steady_speed", v), ("turning-circle", "steady_turn_rate", om), ("turning-circle", "steady_radius", v / om)]
    # The believed track is 2 % too wide. The tyres sink in by 32 um, at rest in
    # the recorded height, and roll on half of that: 0.04 % off the radius.
    out.append(("wheel-odometry", "heading_drift", om * 7.95 * (1 - 1 / (1 - 16e-6 / 0.04) / 1.02)))

    # Spinning wheels: friction mu N, N from the balance about the caster, and
    # the turning wheels' own angular momentum, which adds to N while they speed up.
    mu = 0.3

    def spin(t, y):
        v, ww = y
        up = eff * kg * min(3.0, (12 - kg * ww) / R) - b * ww - fc  # 3 A is the drive's limit
        f = mu * M * G * (L - x) / (L - mu * h)
        for _ in range(20):
            dw = (up - f / 2 * r) / n["J"]
            f = mu * (M * G * (L - x) + f * h + 2 * n["Jw"] * dw) / L
        return [f / M, dw]
    s = solve_ivp(spin, (0, 0.25), [0, 0], max_step=1e-3, rtol=1e-8)
    out += [("wheel-spin", "final_chassis_speed", s.y[0, -1]), ("wheel-spin", "final_left_wheel_speed", s.y[1, -1])]
    out.append(("slope-climbs", "steepest slope [deg]", degrees(atan(mu * (L - x) / (L - mu * h)))))
    out.append(("gyro-drift", "heading_drift", 0.01 * 20))
    # The heading follows -bias t with the loop's lag of 1/3 s; 0.3 m/s is reached in 0.5 s at 0.6 m/s2.
    way = quad(lambda t: min(0.3, 0.6 * t) * sin(0.01 * (t - (1 - exp(-3 * t)) / 3)), 0, 20, epsabs=1e-10)[0]
    out.append(("gyro-drift", "lateral_drift", way))
    return [("mobile-robot", *q) for q in out]


def quadcopter():
    m, kt, kq, T = 0.429646, 9.485e-7, 1.194e-8, 0.03
    out = [("free-fall", "final_quad_speed", G), ("free-fall", "final_quad_z", -G / 2)]
    lag = lambda end: quad(lambda t: (1 - exp(-t / T)) ** 2, 0, end, epsabs=1e-13)[0]
    a = 4 * kt * 1300**2 / m
    out += [("climb", "final_quad_vertical_acceleration", a * (1 - exp(-1 / T)) ** 2 - G), ("climb", "final_quad_speed", a * lag(1) - G)]
    # A rotor that spins forwards pushes the body backwards.
    yaw = -2 * kq * (1154**2 - 954**2) / 0.00331901
    out += [("yaw-reaction", "final_quad_yaw_acceleration", yaw), ("yaw-reaction", "final_quad_yaw_rate", yaw * lag(1))]
    w = sqrt(m * G / (4 * kt))
    out += [("hover", "hover_rotor_speed", w), ("hover", "hover_power", 4 * kq * w**3)]
    D = 0.5 * 1.225 * 80e-4 * 4**2
    out += [("draught", "hover_tilt", atan(D / (m * G))), ("draught", "hover_rotor_speed", sqrt(sqrt((m * G) ** 2 + D**2) / (4 * kt)))]
    # Roll: torque lag T, rate loop 22, attitude loop 8 rad/s.
    t, y = signal.step(signal.TransferFunction([22 * 8], [T, 1, 22, 22 * 8]), T=np.linspace(0, 1.5, 300001))
    out += [("attitude-step", "step_rise_time", t[np.argmax(y >= 0.9)] - t[np.argmax(y >= 0.1)]), ("attitude-step", "step_overshoot", y.max() - 1)]
    # Lags at which the loops lose stability: the largest real part of the roots.
    k, wp, ki = 22 * 8, 1.8, 0.5
    for name, rest in (("slow-rotors-step", [22, k]), ("slow-rotors-lost", [22, k, 2 * wp * k, wp**2 * k, ki * wp**2 * k])):
        lag = brentq(lambda T: np.roots([T, 1, *rest]).real.max(), 0.05, 0.3)
        out.append((name, "lag where it turns unstable [ms]", 1000 * lag))
    return [("quadcopter", *q) for q in out]


def bars():
    """Two hanging bars and a ball: kinematics, inertia and the slow mode."""
    a, b = radians(30), radians(75)
    down = lambda l, q: np.array([-l * sin(q), 0, -l * cos(q)])
    top = np.array([0, 0, 1.0])
    end = top + down(0.4, a)
    at = [(1.2, top + down(0.2, a), np.diag([0.01616, 0.01604, 0.0002]), a),
          (0.6, end + down(0.15, b), np.diag([0.00458, 0.00452, 0.0001]), b),
          (0.25, end + down(0.3, b), np.eye(3) * 0.00009, b)]
    M = sum(p[0] for p in at)
    c = sum(p[0] * p[1] for p in at) / M
    I = np.zeros((3, 3))
    for m, p, J, q in at:
        R, d = turn(np.array([0, 1.0, 0]), q), p - c
        I += R @ J @ R.T + m * (d @ d * np.eye(3) - np.outer(d, d))
    ball = at[2][1]
    out = [("inspect-urdf", k, v) for k, v in (("ball_x", ball[0]), ("ball_z", ball[2]), ("com_x", c[0]), ("com_z", c[2]),
                                               ("ixx", I[0, 0]), ("iyy", I[1, 1]), ("izz", I[2, 2]), ("ixz", I[0, 2]))]
    # Small swing in absolute angles: kinetic and potential energy to second order.
    m2, s2 = 0.85, 0.6 * 0.15 + 0.25 * 0.3
    K = np.array([[0.01604 + 1.2 * 0.2**2 + m2 * 0.4**2, s2 * 0.4], [s2 * 0.4, 0.00452 + 0.00009 + 0.6 * 0.15**2 + 0.25 * 0.3**2]])
    P = G * np.diag([1.2 * 0.2 + m2 * 0.4, s2])
    w = sqrt(eigh(P, K)[0][0])
    return [("model-import", *q) for q in out + [(f"swing-{f}", "shoulder_period", 2 * pi / w) for f in ("urdf", "sdf", "mjcf")]]


def expected(check, unit):
    """The value and the tolerance that a check prints: "within 10.6878 N*m ± 0.2 %"."""
    num = r"[-+]?[0-9.]+(?:e[-+]?[0-9]+)?"
    m = re.match(rf"within ({num}) ?(\S*) ± ({num}) ?(\S*)", check["expected"] if check else "")
    if not m:
        return None, None
    scale = lambda u: 1e-3 if u.startswith("m") and u[1:] == unit else 1
    want = float(m[1]) * scale(m[2])
    return want, float(m[3]) * (abs(want) / 100 if m[4] == "%" else scale(m[4]))


if __name__ == "__main__":
    crimson, runs, rows, bad = Crimson(), {}, [], []
    for example, study, metric, mine in arm() + rover() + quadcopter() + bars():
        key = (example, study)
        if key not in runs and "[" not in metric:
            runs[key] = crimson.study(crimson.project(example), study).stages()
        stages = runs.get(key, [])
        got = next((r[metric] for r in stages if metric in r.metrics), None)
        unit = next((r.record["metrics"][metric].get("unit", "") for r in stages if metric in r.metrics), "")
        check = next((c for r in stages for c in r.checks if c["metric"] == metric), None)
        want, tol = expected(check, unit)
        if want is not None and abs(want - mine) > max(0.15 * tol, 2e-5 * abs(mine)):
            bad.append(f"{study}: {metric} is {mine:.7g} by hand and {want:.7g} in the study")
        gap = got - mine if got is not None else None
        rows.append((f"{example}/{study}", metric, f"{mine:.8g}", "" if want is None else f"{want:.8g}", "" if got is None else f"{got:.8g}",
                     "" if gap is None else f"{gap:+.1e}", f"{abs(gap) / tol:.3f}" if tol and gap is not None else ""))
    table("Values derived by hand, against the studies and the runs", rows, ("study", "metric", "by hand", "study expects", "run", "run - by hand", "share of tolerance"))
    if bad:
        sys.exit("DIFFERENT REFERENCE: " + "; ".join(bad))
