"""Crimson's mechanics and heat models, integrated with SciPy.

Usage: physics.py REQUEST.json RESULT.json, where the request is
{"model": name, "params": {...}} with every quantity already in the unit its
operation declares. The result is Crimson's op.Result as JSON.
"""
import csv
import json
import math
import re
import sys

import numpy as np
import scipy
from scipy.integrate import solve_ivp

RTOL, ATOL = 1e-10, 1e-12
MAX_INTERVALS = 100_000
FRAMES = 300


class InputError(ValueError):
    """A parameter that makes no physical or numerical sense."""


# --- results -----------------------------------------------------------------

def clean(value):
    """Plain JSON types; NaN and infinity become null, as Crimson reads them."""
    if isinstance(value, dict):
        return {k: clean(v) for k, v in value.items()}
    if isinstance(value, np.ndarray):
        return clean(value.tolist())
    if isinstance(value, (list, tuple)):
        return [clean(v) for v in value]
    if isinstance(value, np.generic):
        value = value.item()
    if isinstance(value, float) and not math.isfinite(value):
        return None
    return value


class Result:
    def __init__(self):
        self.data = {"metrics": {}, "views": [], "warnings": [], "assumptions": []}

    def metric(self, name, value, unit="", description=""):
        self.data["metrics"][name] = {"value": float(value), "unit": unit, "description": description}

    def plot(self, title, x, y, series, equal=False):
        """x and y are (label, unit); series are (name, x values, y values[, style])."""
        rows = [dict(zip(("name", "x", "y", "style"), s)) for s in series]
        self.data["views"].append({"type": "plot", "title": title, "plot": {
            "x": dict(zip(("label", "unit"), x)), "y": dict(zip(("label", "unit"), y)), "series": rows, "equal": equal}})

    def anim(self, title, time, shapes, unit="m"):
        self.data["views"].append({"type": "anim", "title": title, "anim": {"time": time, "shapes": shapes, "unit": unit}})

    def warn(self, text):
        self.data["warnings"].append(text)


def write_csv(name, header, columns):
    with open(name, "w", newline="") as handle:
        out = csv.writer(handle)
        out.writerow(header)
        out.writerows(np.column_stack(columns).tolist())


def slug(name):
    return re.sub(r"[^a-z0-9]+", "_", name.lower()).strip("_") or "item"


def unique_slugs(names, what):
    slugs = [slug(n) for n in names]
    if len(set(slugs)) != len(slugs):
        raise InputError(f"{what} names must be different")
    return slugs


# --- integration ---------------------------------------------------------------

def sample_times(duration, cadence):
    """Multiples of cadence, always ending exactly at duration."""
    ratio = duration / cadence
    if not ratio <= MAX_INTERVALS:
        raise InputError(f"duration / output step is over the limit of {MAX_INTERVALS} samples")
    n = round(ratio) if math.isclose(ratio, round(ratio), rel_tol=1e-12) and ratio > 0.5 else math.ceil(ratio)
    times = np.arange(n + 1) * cadence
    times[-1] = duration
    return times


def progress(fun, duration):
    last = [0.0]

    def wrapped(t, y):
        if t > last[0] + 0.02 * duration:
            last[0] = t
            print(f"@@progress {0.95 * t / duration:.3f} t = {t:.4g} s", flush=True)
        return fun(t, y)
    return wrapped


def integrate(fun, duration, y0, times, events=None):
    sol = solve_ivp(progress(fun, duration), (0.0, duration), y0, method="DOP853", t_eval=times,
                    rtol=RTOL, atol=ATOL, events=events)
    if sol.status < 0:
        raise RuntimeError("the integration failed: " + sol.message)
    if not np.all(np.isfinite(sol.y)):
        raise RuntimeError("the solution is not finite")
    print(f"DOP853, rtol {RTOL:g}, atol {ATOL:g}: {sol.nfev} evaluations, {len(sol.t)} samples")
    return sol


def drift(values, scale=None):
    """Largest change from the first value, relative to scale."""
    scale = np.max(np.abs(values)) if scale is None else scale
    change = np.max(np.abs(values - values[0]))
    return change / scale if scale > 0 else change


def frames(count):
    return np.unique(np.linspace(0, count - 1, min(count, FRAMES)).astype(int))


def moving(name, kind, arrays, pick, **extra):
    """One animated shape; arrays are the per-sample numbers of its frames."""
    data = np.column_stack([np.broadcast_to(a, (pick[-1] + 1,) if np.ndim(a) == 0 else np.shape(a))[pick] for a in arrays])
    return {"name": name, "kind": kind, "frames": data, **extra}


# --- particles and planar bodies -------------------------------------------------

def mass_spring(p):
    """Reference solver for the mass-spring chain; Crimson derives the metrics."""
    m = np.array([x["mass"] for x in p["masses"]])
    n = len(m)
    index = {"wall": n, **{x["name"]: i for i, x in enumerate(p["masses"])}}
    k_mat, c_mat = np.zeros((n + 1, n + 1)), np.zeros((n + 1, n + 1))
    for s in p["springs"]:
        a, b = index[s["a"]], index[s["b"]]
        for mat, value in ((k_mat, s["k"]), (c_mat, s["c"])):
            mat[a, a] += value
            mat[b, b] += value
            mat[a, b] -= value
            mat[b, a] -= value
    k_mat, c_mat = k_mat[:n, :n], c_mat[:n, :n]
    shape = np.zeros(n)
    drive = p.get("drive") or {}
    if drive.get("amplitude"):
        shape[index[drive["target"]]] = drive["amplitude"]
    omega = 2 * math.pi * drive.get("frequency", 0.0)

    def rhs(t, y):
        x, v = y[:n], y[n:2 * n]
        force = shape * math.sin(omega * t) - c_mat @ v
        return np.concatenate([v, (force - k_mat @ x) / m, [force @ v]])

    times = sample_times(p["duration"], p["dt"])
    y0 = [x["x0"] for x in p["masses"]] + [x["v0"] for x in p["masses"]] + [0.0]
    sol = integrate(rhs, p["duration"], y0, times)
    r = Result()
    r.plot("state", ("time", "s"), ("state", ""), [(str(i), sol.t, row) for i, row in enumerate(sol.y)])
    return r


def projectile(p):
    speed, angle, g, drag = p["speed"], math.radians(p["angle"]), p["gravity"], p["drag"]
    height = p["height"]
    y0 = [0.0, height, speed * math.cos(angle), speed * math.sin(angle)]

    def rhs(_t, y):
        v = math.hypot(y[2], y[3])
        return [y[2], y[3], -drag * v * y[2], -g - drag * v * y[3]]

    def ground(t, y):
        # A launch from the ground starts on the event; ignore that instant.
        return y[1] if t > 0 else 1.0
    ground.direction, ground.terminal = -1, p["stop_at_ground"]

    def top(_t, y):
        return y[3]
    top.direction = -1

    times = sample_times(p["duration"], p["dt"])
    sol = integrate(rhs, p["duration"], y0, times, [ground, top])
    t, y = sol.t, sol.y
    hit = sol.t_events[0].size > 0
    if hit and p["stop_at_ground"]:
        end = sol.y_events[0][0].copy()
        end[1] = 0.0
        if sol.t_events[0][0] > t[-1]:
            t, y = np.append(t, sol.t_events[0][0]), np.column_stack([y, end])
        else:
            y[:, -1] = end
    r = Result()
    apex = sol.y_events[1][0][1] if sol.t_events[1].size else np.max(y[1])
    r.metric("apogee", max(apex, height), "m", "highest point above the ground")
    if hit:
        end = sol.y_events[0][0]
        r.metric("range", end[0], "m", "horizontal distance at ground level")
        r.metric("flight_time", sol.t_events[0][0], "s", "time until the ground is reached")
        r.metric("impact_speed", math.hypot(end[2], end[3]), "m/s", "speed at the ground")
    else:
        r.warn("The projectile did not reach the ground within the duration, so there is no range.")
    r.plot("Trajectory", ("x", "m"), ("height", "m"), [("trajectory", y[0], y[1])], equal=True)
    r.plot("Position", ("time", "s"), ("position", "m"), [("x position", t, y[0]), ("y position", t, y[1])])
    r.plot("Velocity", ("time", "s"), ("velocity", "m/s"), [("x velocity", t, y[2]), ("y velocity", t, y[3])])
    pick = frames(len(t))
    size = 0.01 * max(np.ptp(y[0]), np.ptp(y[1]), 1e-9)
    span = [float(np.min(y[0])), float(np.max(y[0]))]
    r.anim("Flight", t[pick], [moving("projectile", "circle", [y[0], y[1]], pick, r=size, trail=True),
                               moving("ground", "segment", [span[0], 0.0, span[1], 0.0], pick)])
    write_csv("trajectory.csv", ["time_s", "x_m", "y_m", "vx_m_s", "vy_m_s"], [t, *y])
    return r


def planar_bodies(p):
    bodies = p["bodies"]
    slugs = unique_slugs([b["name"] for b in bodies], "body")
    n = len(bodies)

    def rhs(_t, y):
        out, powers = [], []
        for i, b in enumerate(bodies):
            theta, vx, vy, omega = y[6 * i + 2:6 * i + 6]
            c, s = math.cos(theta), math.sin(theta)
            fx, fy, torque = 0.0, -b["mass"] * b["gravity"], b["torque"]
            power = torque * omega
            for f in b["forces"]:
                # World-frame force at a body-frame point: rotate the lever arm.
                rx, ry = c * f["point_x"] - s * f["point_y"], s * f["point_x"] + c * f["point_y"]
                moment = rx * f["fy"] - ry * f["fx"]
                fx, fy, torque = fx + f["fx"], fy + f["fy"], torque + moment
                power += f["fx"] * vx + f["fy"] * vy + moment * omega
            out += [vx, vy, omega, fx / b["mass"], fy / b["mass"], torque / b["inertia"]]
            powers.append(power)
        return out + powers

    times = sample_times(p["duration"], p["dt"])
    y0 = [b[k] for b in bodies for k in ("x", "y", "theta", "vx", "vy", "omega")] + [0.0] * n
    sol = integrate(rhs, p["duration"], y0, times)
    t, y = sol.t, sol.y
    r = Result()
    pick = frames(len(t))
    shapes, worst = [], 0.0
    columns = [("x position", "m"), ("y position", "m"), ("orientation", "rad"),
               ("x velocity", "m/s"), ("y velocity", "m/s"), ("angular velocity", "rad/s")]
    for i, b in enumerate(bodies):
        x, h, theta, vx, vy, omega = y[6 * i:6 * i + 6]
        energy = 0.5 * b["mass"] * (vx**2 + vy**2) + 0.5 * b["inertia"] * omega**2 + b["mass"] * b["gravity"] * h
        balance = energy - y[6 * n + i]
        worst = max(worst, drift(balance, max(np.max(np.abs(energy)), np.max(np.abs(y[6 * n + i])))))
        prefix = "" if n == 1 else slugs[i] + "_"
        for key, value, unit in (("x", x, "m"), ("y", h, "m"), ("theta", theta, "rad"), ("vx", vx, "m/s"),
                                 ("vy", vy, "m/s"), ("omega", omega, "rad/s")):
            r.metric(prefix + "final_" + key, value[-1], unit, f"{b['name']}: {key} at the end")
        side = math.sqrt(6 * b["inertia"] / b["mass"])  # the uniform square with this inertia
        shapes.append(moving(b["name"], "rect", [x, h, theta], pick, w=side, h=side, trail=True))
    r.metric("energy_balance_error", worst, "", "largest relative mismatch between energy and work done")
    for j, (label, unit) in enumerate(columns):
        r.plot(label.capitalize(), ("time", "s"), (label, unit), [(b["name"], t, y[6 * i + j]) for i, b in enumerate(bodies)])
    r.anim("Motion", t[pick], shapes)
    write_csv("bodies.csv", ["time_s"] + [f"{s} {c} [{u}]" for s in slugs for c, u in columns], [t, *y[:6 * n]])
    return r


# --- pendulum and constrained points -----------------------------------------------

def pendulum(p):
    from scipy.special import ellipk
    length, g, theta0, omega0, c = p["length"], p["gravity"], math.radians(p["angle"]), p["omega"], p["damping"]
    w0 = math.sqrt(g / length)
    # sin^2(amplitude / 2) follows from the energy at release.
    k2 = math.sin(theta0 / 2) ** 2 + (omega0 / (2 * w0)) ** 2

    def rhs(_t, y):
        return [y[1], -w0 * w0 * math.sin(y[0]) - c * y[1], c * y[1] ** 2]

    def upward(_t, y):
        return y[0]
    upward.direction = 1
    times = sample_times(p["duration"], p["dt"])
    sol = integrate(rhs, p["duration"], [theta0, omega0, 0.0], times, [upward])
    t, theta, omega = sol.t, sol.y[0], sol.y[1]
    energy = 0.5 * omega**2 + w0 * w0 * (1 - np.cos(theta))
    r = Result()
    crossings = sol.t_events[0]
    small = 2 * math.pi / w0
    r.metric("small_angle_period", small, "s", "2 pi sqrt(L/g)")
    r.metric("max_angle", math.degrees(np.max(np.abs(theta))), "deg", "largest deflection")
    r.metric("energy_balance_error", drift(energy + sol.y[2]), "", "largest relative change of energy plus dissipated energy")
    if k2 >= 1 and c == 0:
        r.warn("The pendulum has enough energy to go over the top, so it rotates and has no swing period.")
    elif crossings.size >= 2:
        measured = (crossings[-1] - crossings[0]) / (crossings.size - 1)
        r.metric("period", measured, "s", "mean time between upward passes through the bottom")
        if c == 0:
            exact = small * 2 / math.pi * ellipk(k2)
            r.metric("exact_period", exact, "s", "4 sqrt(L/g) K(sin^2(amplitude/2)), complete elliptic integral")
            r.metric("period_error", abs(measured / exact - 1), "", "relative difference from the exact period")
            r.metric("period_ratio", measured / small, "", "period divided by the small-angle period")
    else:
        r.warn("Fewer than two full swings fit in the duration, so no period was measured.")
    deg = np.degrees(theta)
    r.plot("Angle", ("time", "s"), ("angle", "deg"), [("angle", t, deg)])
    r.plot("Phase portrait", ("angle", "deg"), ("angular velocity", "rad/s"), [("orbit", deg, omega)])
    r.plot("Energy per unit m L^2", ("time", "s"), ("energy", "1/s^2"), [("energy", t, energy), ("energy + dissipated", t, energy + sol.y[2], "dashed")])
    pick = frames(len(t))
    x, y = length * np.sin(theta), -length * np.cos(theta)
    r.anim("Swing", t[pick], [moving("rod", "segment", [0.0, 0.0, x, y], pick),
                              moving("bob", "circle", [x, y], pick, r=0.05 * length, trail=True)])
    write_csv("pendulum.csv", ["time_s", "angle_rad", "omega_rad_s"], [t, theta, omega])
    return r


def linkage(p):
    """Point masses joined by rigid massless rods: M a = F - J^T lambda with
    J a = -|dv|^2 - 2 s C' - s^2 C, solved for the multipliers at every step."""
    points, rods, g, s = p["points"], p["rods"], p["gravity"], p["stabilization"]
    names = [q["name"] for q in points]
    unique_slugs(names, "point")
    index = {q: i for i, q in enumerate(names)}
    free = np.array([not q["fixed"] for q in points])
    if not free.any():
        raise InputError("at least one point must be free to move")
    mass = np.array([q["mass"] for q in points])
    w = np.where(free, 1 / mass, 0.0)
    pairs = []
    for i, rod in enumerate(rods):
        for end in ("a", "b"):
            if rod[end] not in index:
                raise InputError(f"rod {i + 1}: there is no point called {rod[end]!r}")
        a, b = index[rod["a"]], index[rod["b"]]
        if a == b or not (free[a] or free[b]):
            raise InputError(f"rod {i + 1} must join two different points, at least one of them free")
        pairs.append((a, b))
    labels = [f"{rod['a']}-{rod['b']}" for rod in rods]
    rod_slugs = unique_slugs(labels, "rod")
    n, m = len(points), len(pairs)
    ia, ib = np.array(pairs).T
    pos0 = np.array([[q["x"], q["y"]] for q in points])
    vel0 = np.array([[q["vx"], q["vy"]] for q in points]) * free[:, None]
    len2 = np.sum((pos0[ia] - pos0[ib]) ** 2, axis=1)
    if np.any(len2 == 0):
        raise InputError("a rod has zero length")
    speed = np.sum((pos0[ia] - pos0[ib]) * (vel0[ia] - vel0[ib]), axis=1)
    if np.any(np.abs(speed) > 1e-9 * np.maximum(1, len2)):
        raise InputError("the initial velocities would stretch rod " + labels[int(np.argmax(np.abs(speed)))])
    gravity = np.array([0.0, -g]) * free[:, None]

    def solve(pos, vel):
        d, dv = pos[ia] - pos[ib], vel[ia] - vel[ib]
        jac = np.zeros((m, n, 2))
        rows = np.arange(m)
        jac[rows, ia] += d
        jac[rows, ib] -= d
        c, cdot = 0.5 * (np.sum(d * d, axis=1) - len2), np.sum(d * dv, axis=1)
        rhs = np.einsum("knj,nj->k", jac, gravity) + np.sum(dv * dv, axis=1) + 2 * s * cdot + s * s * c
        flat = jac.reshape(m, 2 * n)
        lhs = (flat * np.repeat(w, 2)) @ flat.T
        return flat, lhs, rhs

    flat, lhs, _ = solve(pos0, vel0)
    r = Result()
    rank = np.linalg.matrix_rank(lhs, tol=1e-10 * np.trace(lhs))
    if rank < m:
        r.warn("Some rods are redundant or the start position is singular; their forces are the least-squares choice.")
    dof = 2 * int(free.sum()) - int(rank)
    if dof == 0:
        r.warn("The rods leave nothing free to move: this is a truss, not a mechanism.")

    def multipliers(pos, vel):
        _, a, b = solve(pos, vel)
        return np.linalg.lstsq(a, b, rcond=1e-12)[0] if rank < m else np.linalg.solve(a, b)

    def rhs(_t, y):
        pos, vel = y[:2 * n].reshape(n, 2), y[2 * n:].reshape(n, 2)
        lam = multipliers(pos, vel)
        d = pos[ia] - pos[ib]
        acc = gravity.copy()
        np.add.at(acc, ia, -(lam * w[ia])[:, None] * d)
        np.add.at(acc, ib, (lam * w[ib])[:, None] * d)
        return np.concatenate([vel.ravel(), acc.ravel()])

    times = sample_times(p["duration"], p["dt"])
    sol = integrate(rhs, p["duration"], np.concatenate([pos0.ravel(), vel0.ravel()]), times)
    t = sol.t
    pos, vel = sol.y[:2 * n].T.reshape(-1, n, 2), sol.y[2 * n:].T.reshape(-1, n, 2)
    gap = np.sqrt(np.sum((pos[:, ia] - pos[:, ib]) ** 2, axis=2)) / np.sqrt(len2) - 1
    tension = np.array([multipliers(a, b) for a, b in zip(pos, vel)]) * np.sqrt(len2)
    m_free = mass * free
    kinetic = 0.5 * np.sum(m_free * np.sum(vel**2, axis=2), axis=1)
    potential = g * np.sum(m_free * pos[:, :, 1], axis=1)
    energy = kinetic + potential
    # Scale by the energy that is exchanged; the zero of potential is arbitrary.
    scale = max(np.max(kinetic), np.ptp(potential))
    r.metric("energy_drift", drift(energy, scale), "", "largest change of total energy over the peak kinetic energy")
    r.metric("constraint_error", np.max(np.abs(gap)), "", "largest relative change of any rod length")
    r.metric("degrees_of_freedom", dof, "", "free coordinates minus independent rods")
    for i, name in enumerate(rod_slugs[:12]):
        r.metric("max_force_" + name, np.max(tension[:, i]), "N", f"largest tension in rod {labels[i]} (negative: always compressed)")
    moving_points = [i for i in range(n) if free[i]]
    for i in moving_points[:12]:
        r.metric(f"final_x_{slug(names[i])}", pos[-1, i, 0], "m", f"{names[i]}: x at the end")
        r.metric(f"final_y_{slug(names[i])}", pos[-1, i, 1], "m", f"{names[i]}: y at the end")
    r.plot("Paths", ("x", "m"), ("y", "m"), [(names[i], pos[:, i, 0], pos[:, i, 1]) for i in moving_points], equal=True)
    r.plot("Rod forces (tension positive)", ("time", "s"), ("force", "N"), [(labels[i], t, tension[:, i]) for i in range(m)])
    r.plot("Energy", ("time", "s"), ("energy", "J"), [("kinetic", t, kinetic), ("potential", t, potential), ("total", t, energy, "dashed")])
    r.plot("Rod length error", ("time", "s"), ("relative error", ""), [(labels[i], t, gap[:, i]) for i in range(m)])
    pick = frames(len(t))
    size = 0.04 * math.sqrt(np.max(len2))
    shapes = [moving(labels[i], "segment", [pos[:, a, 0], pos[:, a, 1], pos[:, b, 0], pos[:, b, 1]], pick) for i, (a, b) in enumerate(pairs)]
    shapes += [moving(names[i], "circle", [pos[:, i, 0], pos[:, i, 1]], pick, r=size, trail=i in moving_points) for i in range(n)]
    r.anim("Motion", t[pick], shapes)
    write_csv("points.csv", ["time_s"] + [f"{q} {a} [m]" for q in names for a in "xy"], [t, *pos.reshape(len(t), -1).T])
    return r


# --- rotation in space ------------------------------------------------------------

def rotation_3d(p):
    from scipy.special import ellipk
    inertia = np.array([p["ix"], p["iy"], p["iz"]])
    order = np.argsort(inertia, kind="stable")
    if inertia[order[2]] > inertia[order[0]] + inertia[order[1]] * (1 + 1e-12):
        raise InputError("no real body has these moments of inertia: the largest exceeds the sum of the other two")
    torque = np.array([p["torque_x"], p["torque_y"], p["torque_z"]])
    free = not torque.any()
    w0 = np.array([p["omega_x"], p["omega_y"], p["omega_z"]])

    def rhs(_t, y):
        q, w = y[:4], y[4:7]
        spin = np.array([-q[1:] @ w, *(q[0] * w + np.cross(q[1:], w))])
        # The last term pulls |q| back to 1 without changing the attitude.
        dq = 0.5 * spin + (1 - q @ q) * q
        return np.concatenate([dq, (torque - np.cross(w, inertia * w)) / inertia, [torque @ w]])

    mid = order[1]

    def crossing(_t, y):
        return y[4 + mid]
    times = sample_times(p["duration"], p["dt"])
    sol = integrate(rhs, p["duration"], np.concatenate([[1.0, 0, 0, 0], w0, [0.0]]), times, [crossing])
    t, w = sol.t, sol.y[4:7]
    norm = np.sqrt(np.sum(sol.y[:4] ** 2, axis=0))
    q0, q1, q2, q3 = sol.y[:4] / norm
    rot = np.array([[1 - 2 * (q2**2 + q3**2), 2 * (q1 * q2 - q0 * q3), 2 * (q1 * q3 + q0 * q2)],
                    [2 * (q1 * q2 + q0 * q3), 1 - 2 * (q1**2 + q3**2), 2 * (q2 * q3 - q0 * q1)],
                    [2 * (q1 * q3 - q0 * q2), 2 * (q2 * q3 + q0 * q1), 1 - 2 * (q1**2 + q2**2)]])
    momentum = np.einsum("ijt,jt->it", rot, inertia[:, None] * w)
    energy = 0.5 * np.sum(inertia[:, None] * w**2, axis=0)
    r = Result()
    r.metric("energy_balance_error", drift(energy - sol.y[7], max(np.max(energy), np.max(np.abs(sol.y[7])))), "",
             "largest relative mismatch between kinetic energy and work done")
    size = np.sqrt(np.sum(momentum**2, axis=0))
    if free:
        change = np.sqrt(np.sum((momentum - momentum[:, :1]) ** 2, axis=0))
        r.metric("momentum_drift", np.max(change) / max(size[0], 1e-300), "", "largest relative change of the space-fixed angular momentum vector")
    for i, axis in enumerate("xyz"):
        r.metric("final_omega_" + axis, w[i, -1], "rad/s", "body-frame angular velocity at the end")
    tilt = np.degrees(np.arccos(np.clip(rot[2, 2], -1, 1)))
    r.metric("max_tilt_z", np.max(tilt), "deg", "largest angle between the body z axis and its first direction")
    if free:
        # Landau and Lifshitz, Mechanics, section 37, with I1 <= I2 <= I3.
        i1, i2, i3 = inertia[order]
        l2, e2 = float(np.sum((inertia * w0) ** 2)), 2 * float(energy[0])
        if l2 < e2 * i2:
            i1, i3 = i3, i1
        front, back = (i3 - i2) * (l2 - e2 * i1), (i2 - i1) * (e2 * i3 - l2)
        if front > 1e-14 * l2 * i2 and back / front < 1 - 1e-12 and sol.t_events[0].size >= 3 and np.ptp(w[mid]) > 1e-9 * np.max(np.abs(w)):
            exact = 2 * ellipk(back / front) * math.sqrt(i1 * i2 * i3 / front)
            hits = sol.t_events[0]
            hits = hits[hits > 1e-9 * p["duration"]]
            measured = (hits[-1] - hits[0]) / (hits.size - 1) if hits.size > 1 else math.nan
            name = "xyz"[mid]
            r.metric("half_period", measured, "s", f"mean time between sign changes of omega_{name} (the middle axis)")
            r.metric("exact_half_period", exact, "s", "2 K(k^2) sqrt(I1 I2 I3 / ((I3 - I2)(L^2 - 2 E I1)))")
            r.metric("half_period_error", abs(measured / exact - 1), "", "relative difference from the exact value")
        else:
            r.warn("Fewer than three sign changes of the middle-axis rate, or steady rotation: no period was measured.")
    r.plot("Body-frame angular velocity", ("time", "s"), ("angular velocity", "rad/s"), [("omega " + a, t, w[i]) for i, a in enumerate("xyz")])
    r.plot("Space-fixed angular momentum", ("time", "s"), ("angular momentum", "kg*m^2/s"), [("L " + a, t, momentum[i]) for i, a in enumerate("xyz")])
    r.plot("Tilt of the body z axis", ("time", "s"), ("tilt", "deg"), [("tilt", t, tilt)])
    # Isometric view of the three body axes (unit length).
    flat = np.array([[math.cos(math.pi / 6), -math.cos(math.pi / 6), 0], [-0.5, -0.5, 1]])
    ends = np.einsum("ij,jkt->ikt", flat, rot)
    pick = frames(len(t))
    shapes = [moving(f"body {a}", "segment", [-ends[0, i], -ends[1, i], ends[0, i], ends[1, i]], pick) for i, a in enumerate("xyz")]
    shapes += [moving(f"{a} tip", "circle", [ends[0, i], ends[1, i]], pick, r=0.05, trail=i == mid) for i, a in enumerate("xyz")]
    r.anim("Body axes, isometric view", t[pick], shapes, unit="")
    write_csv("rotation.csv", ["time_s", "q0", "q1", "q2", "q3", "omega_x", "omega_y", "omega_z"], [t, q0, q1, q2, q3, *w])
    return r


# --- heat conduction ----------------------------------------------------------------

def edge_terms(edge, half, k):
    """Outward heat flux through a cell face as g*(T_cell - T_env) - q."""
    if edge["type"] == "temperature":
        return k / half, edge["temperature"], 0.0
    if edge["type"] == "convection":
        return 1 / (half / k + 1 / edge["h"]), edge["temperature"], 0.0
    return 0.0, 0.0, edge["flux"]


def edge_temperature(edge, cell, half, k):
    g, env, q = edge_terms(edge, half, k)
    return cell - (g * (cell - env) - q) * half / k


def check_edges(edges):
    for name, e in edges:
        if e["type"] == "convection" and not e["h"] > 0:
            raise InputError(f"{name}: a convection coefficient above zero is needed")


def heat_reference(p, x, t):
    """Exact temperatures at x (one row per time) by separation of variables."""
    from scipy.optimize import brentq
    length, k, src = p["length"], p["conductivity"], p["source"]
    left, right = p["left"], p["right"]

    def robin(e):  # a T + b k dT/dn = c, n pointing out of the slab
        if e["type"] == "temperature":
            return 1.0, 0.0, e["temperature"]
        if e["type"] == "convection":
            return e["h"], 1.0, e["h"] * e["temperature"]
        return 0.0, 1.0, e["flux"]
    (a1, b1, c1), (a2, b2, c2) = robin(left), robin(right)
    # Steady part T = c + s x - src x^2 / (2 k).
    mat = [[a1, -b1 * k], [a2, a2 * length + b2 * k]]
    c, s = np.linalg.solve(mat, [c1, c2 + a2 * src * length**2 / (2 * k) + b2 * src * length])
    steady = c + s * x - src * x**2 / (2 * k)
    if t is None:
        return steady[None, :]

    def shape(beta, z):
        return b1 * k * beta * np.cos(beta * z) + a1 * np.sin(beta * z)

    def slope(beta, z):
        return -b1 * k * beta**2 * np.sin(beta * z) + a1 * beta * np.cos(beta * z)

    def condition(beta):
        return a2 * shape(beta, length) + b2 * k * slope(beta, length)
    alpha = k / (p["density"] * p["heat_capacity"])
    grid = np.linspace(1e-6, 80.5 * math.pi, 40000) / length
    values = condition(grid)
    roots = [brentq(condition, a, b, xtol=1e-14 * b, rtol=1e-14) for a, b, u, v in zip(grid, grid[1:], values, values[1:]) if u * v < 0]
    nodes, weights = np.polynomial.legendre.leggauss(400)
    z, dz = (nodes + 1) * length / 2, weights * length / 2
    start = p["initial"] - (c + s * z - src * z**2 / (2 * k))
    out = np.repeat(steady[None, :], len(t), axis=0)
    for beta in roots:
        phi = shape(beta, z)
        amplitude = np.sum(start * phi * dz) / np.sum(phi * phi * dz)
        out += amplitude * np.exp(-alpha * beta**2 * t)[:, None] * shape(beta, x)[None, :]
    return out


def steady_exists(edges):
    if all(e["type"] == "flux" for _, e in edges):
        raise InputError("with only heat-flux boundaries the steady temperature is not defined; fix a temperature, use convection or run a transient")


def march(matrix, load, capacity, start, times, rtol):
    """Implicit integration of capacity dT/dt = load - matrix T."""
    from scipy.sparse import diags
    jac = (-diags(1 / capacity) @ matrix).tocsc()
    rate = load / capacity
    atol = 1e-3 * rtol * max(1.0, float(np.max(np.abs(start))))
    sol = solve_ivp(progress(lambda _t, y: jac @ y + rate, times[-1]), (0, times[-1]), start, method="BDF" if len(start) > 3000 else "Radau",
                    t_eval=times, jac=jac, rtol=rtol, atol=atol)
    if sol.status != 0 or not np.all(np.isfinite(sol.y)):
        raise RuntimeError("the time integration failed: " + sol.message)
    print(f"implicit integration, rtol {rtol:g}: {sol.nfev} evaluations, {sol.nlu} factorisations")
    return sol.y.T


def heat_1d(p):
    from scipy.sparse import diags
    from scipy.sparse.linalg import spsolve
    n, k, length = int(p["cells"]), p["conductivity"], p["length"]
    edges = [("left", p["left"]), ("right", p["right"])]
    check_edges(edges)
    h = length / n
    main, off = np.full(n, 2 * k / h), np.full(n - 1, -k / h)
    main[0] = main[-1] = k / h
    load = np.full(n, p["source"] * h)
    for cell, (_, e) in zip((0, -1), edges):
        g, env, q = edge_terms(e, h / 2, k)
        main[cell] += g
        load[cell] += g * env + q
    if n == 1:
        raise InputError("at least two cells are needed")
    matrix = diags([off, main, off], [-1, 0, 1]).tocsc()
    x = (np.arange(n) + 0.5) * h
    steady = p["mode"] == "steady"
    r = Result()
    if steady:
        steady_exists(edges)
        times, cells = np.array([0.0]), spsolve(matrix, load)[None, :]
    else:
        times = sample_times(p["duration"], p["dt"])
        capacity = np.full(n, p["density"] * p["heat_capacity"] * h)
        cells = march(matrix, load, capacity, np.full(n, p["initial"]), times, 1e-9)
    left = edge_temperature(p["left"], cells[:, 0], h / 2, k)
    right = edge_temperature(p["right"], cells[:, -1], h / 2, k)
    grid = np.concatenate([[0.0], x, [length]])
    full = np.column_stack([left, cells, right])
    probe = p["probe"]
    if not 0 <= probe <= length:
        raise InputError("the probe must lie inside the slab")
    # A cubic through the four nearest values keeps the probe second-order.
    at = min(max(int(np.searchsorted(grid, probe)) - 2, 0), len(grid) - 4)
    near = slice(at, at + 4)
    cardinal = [np.prod([(probe - b) / (a - b) for b in grid[near] if b != a]) for a in grid[near]]
    history = full[:, near] @ cardinal
    into = {name: q - g * (full[:, i] - env) for (name, e), i in zip(edges, (1, -2)) for g, env, q in [edge_terms(e, h / 2, k)]}
    r.metric("probe_temperature", history[-1], "degC", f"temperature at x = {probe:g} m at the end")
    r.metric("max_temperature", np.max(full[-1]), "degC", "highest temperature at the end")
    r.metric("min_temperature", np.min(full[-1]), "degC", "lowest temperature at the end")
    for name in ("left", "right"):
        r.metric("heat_in_" + name, into[name][-1], "W/m^2", f"heat entering through the {name} face at the end")
    if steady:
        flow = [abs(v[0]) for v in into.values()] + [abs(p["source"] * length)]
        r.metric("heat_balance_error", abs(into["left"][0] + into["right"][0] + p["source"] * length) / max(max(flow), 1e-300), "", "net heat in over the largest heat flow")
    fourier = math.inf if steady else k * p["duration"] / (p["density"] * p["heat_capacity"] * length**2)
    series = [("computed", grid, full[-1])]
    if all(e["type"] == "flux" for _, e in edges):
        r.warn("Both faces have a prescribed heat flux, so there is no analytical comparison.")
    elif fourier < 1e-3:
        r.warn(f"The Fourier number at the end is only {fourier:.2g}, too early for the analytical series, so there is no comparison.")
    else:
        exact = heat_reference(p, x, None if steady else times[-1:])[0]
        exact_probe = heat_reference(p, np.array([probe]), None if steady else times[-1:])[0, 0]
        scale = max(np.ptp(np.concatenate([exact, cells[0], [e["temperature"] for _, e in edges if e["type"] != "flux"], [p["initial"]] if not steady else []])), 1e-300)
        rms = math.sqrt(np.mean((cells[-1] - exact) ** 2))
        r.metric("exact_probe_temperature", exact_probe, "degC", "analytical temperature at the probe at the end")
        r.metric("rms_error", rms, "K", "root-mean-square difference from the analytical solution at the end")
        r.metric("relative_error", rms / scale, "", "rms_error over the temperature range of the problem")
        series.append(("analytical", x, exact, "dashed"))
    r.plot("Temperature at the end" if not steady else "Steady temperature", ("x", "m"), ("temperature", "degC"), series)
    if not steady:
        rows = np.unique(np.linspace(0, len(times) - 1, 9).astype(int))
        r.plot("Temperature over time", ("x", "m"), ("temperature", "degC"), [(f"t = {times[i]:.4g} s", grid, full[i]) for i in rows])
        r.plot(f"Temperature at x = {probe:g} m", ("time", "s"), ("temperature", "degC"), [("probe", times, history)])
    write_csv("temperature.csv", ["x_m", "temperature_degC"], [grid, full[-1]])
    return r


def heat_2d(p):
    from scipy.interpolate import RegularGridInterpolator
    from scipy.sparse import coo_matrix
    from scipy.sparse.linalg import spsolve
    nx, ny, k = int(p["nx"]), int(p["ny"]), p["conductivity"]
    if nx * ny > 40_000:
        raise InputError("at most 40,000 cells")
    width, height = p["width"], p["height"]
    dx, dy = width / nx, height / ny
    edges = [(name, p[name]) for name in ("left", "right", "bottom", "top")]
    check_edges(edges)
    ids = np.arange(nx * ny).reshape(ny, nx)
    rows, cols, vals = [], [], []
    for a, b, g in ((ids[:, :-1], ids[:, 1:], k * dy / dx), (ids[:-1], ids[1:], k * dx / dy)):
        a, b = a.ravel(), b.ravel()
        for i, j, v in ((a, a, g), (b, b, g), (a, b, -g), (b, a, -g)):
            rows.append(i)
            cols.append(j)
            vals.append(np.full(i.size, v))
    load = np.full(nx * ny, p["source"] * dx * dy)
    sides = {"left": (ids[:, 0], dx / 2, dy), "right": (ids[:, -1], dx / 2, dy), "bottom": (ids[0], dy / 2, dx), "top": (ids[-1], dy / 2, dx)}
    for name, e in edges:
        cells, half, face = sides[name]
        g, env, q = edge_terms(e, half, k)
        rows.append(cells)
        cols.append(cells)
        vals.append(np.full(cells.size, g * face))
        load[cells] += (g * env + q) * face
    matrix = coo_matrix((np.concatenate(vals), (np.concatenate(rows), np.concatenate(cols)))).tocsc()
    r = Result()
    steady = p["mode"] == "steady"
    if steady:
        steady_exists(edges)
        times, history = np.array([0.0]), spsolve(matrix, load)[None, :]
    else:
        times = sample_times(p["duration"], p["dt"])
        if len(times) * nx * ny > 40_000_000:
            raise InputError("too many cells times output samples; use a larger output step or fewer cells")
        capacity = np.full(nx * ny, p["density"] * p["heat_capacity"] * dx * dy)
        history = march(matrix, load, capacity, np.full(nx * ny, p["initial"]), times, 1e-7)
    if not 0 <= p["probe_x"] <= width or not 0 <= p["probe_y"] <= height:
        raise InputError("the probe must lie inside the plate")

    def extended(flat):
        """Cell values plus the temperatures on the edges, for interpolation."""
        inner = flat.reshape(ny, nx)
        out = np.empty((ny + 2, nx + 2))
        out[1:-1, 1:-1] = inner
        out[1:-1, 0] = edge_temperature(p["left"], inner[:, 0], dx / 2, k)
        out[1:-1, -1] = edge_temperature(p["right"], inner[:, -1], dx / 2, k)
        out[0, 1:-1] = edge_temperature(p["bottom"], inner[0], dy / 2, k)
        out[-1, 1:-1] = edge_temperature(p["top"], inner[-1], dy / 2, k)
        for row, near in ((0, 1), (-1, -2)):
            for col, beside in ((0, 1), (-1, -2)):
                out[row, col] = 0.5 * (out[row, beside] + out[near, col])
        return out
    gx = np.concatenate([[0], (np.arange(nx) + 0.5) * dx, [width]])
    gy = np.concatenate([[0], (np.arange(ny) + 0.5) * dy, [height]])
    probe = np.array([RegularGridInterpolator((gy, gx), extended(row))((p["probe_y"], p["probe_x"])) for row in history]).ravel()
    last = history[-1]
    r.metric("probe_temperature", probe[-1], "degC", "temperature at the probe at the end")
    r.metric("max_temperature", np.max(last), "degC", "highest cell temperature at the end")
    r.metric("min_temperature", np.min(last), "degC", "lowest cell temperature at the end")
    r.metric("mean_temperature", np.mean(last), "degC", "mean temperature at the end")
    total, largest = p["source"] * width * height, abs(p["source"] * width * height)
    for name, e in edges:
        cells, half, face = sides[name]
        g, env, q = edge_terms(e, half, k)
        heat = np.sum(q - g * (last[cells] - env)) * face
        total, largest = total + heat, max(largest, abs(heat))
        r.metric("heat_in_" + name, heat, "W/m", f"heat entering through the {name} edge at the end, per metre of depth")
    if steady:
        r.metric("heat_balance_error", abs(total) / max(largest, 1e-300), "", "net heat in over the largest heat flow")
    inner = last.reshape(ny, nx)
    ddy, ddx = np.gradient(inner, dy, dx) if min(nx, ny) > 1 else (np.zeros_like(inner), np.zeros_like(inner))
    r.data["views"].append({"type": "field", "title": "Temperature", "field": {
        "nx": nx, "ny": ny, "x0": dx / 2, "y0": dy / 2, "dx": dx, "dy": dy, "values": last, "name": "temperature",
        "unit": "degC", "xunit": "m", "u": (-k * ddx).ravel(), "v": (-k * ddy).ravel()}})
    full = extended(last)
    middle = RegularGridInterpolator((gy, gx), full)
    r.plot("Temperature along the lines through the probe", ("position", "m"), ("temperature", "degC"), [
        (f"along x at y = {p['probe_y']:g} m", gx, middle(np.column_stack([np.full(len(gx), p["probe_y"]), gx]))),
        (f"along y at x = {p['probe_x']:g} m", gy, middle(np.column_stack([gy, np.full(len(gy), p["probe_x"])])))])
    if not steady:
        r.plot("Temperature at the probe", ("time", "s"), ("temperature", "degC"), [("probe", times, probe)])
    xs, ys = np.meshgrid(gx[1:-1], gy[1:-1])
    write_csv("temperature.csv", ["x_m", "y_m", "temperature_degC"], [xs.ravel(), ys.ravel(), last])
    return r


MODELS = {f.__name__.replace("_", "-"): f for f in (mass_spring, projectile, planar_bodies, pendulum, linkage, rotation_3d, heat_1d, heat_2d)}


def main():
    with open(sys.argv[1]) as handle:
        request = json.load(handle)
    print(f"numpy {np.__version__}, scipy {scipy.__version__}")
    try:
        data, code = MODELS[request["model"]](request["params"]).data, 0
    except (InputError, RuntimeError, np.linalg.LinAlgError) as error:
        data, code = {"diagnostics": [{"severity": "error", "message": str(error)}]}, 1
    with open(sys.argv[2], "w") as handle:
        json.dump(clean(data), handle, allow_nan=False)
    return code


if __name__ == "__main__":
    sys.exit(main())
