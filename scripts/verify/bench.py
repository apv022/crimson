"""Accuracy, order of convergence, speed, memory and repeatability of
robot.simulate on cases with a known answer.

    /opt/bench-backends/drake/bin/python3 scripts/verify/bench.py [--json FILE]

Every number comes from real runs of the real program, each made twice in two
processes. Needs NumPy and SciPy, and no physics engine. One to two minutes on
a quiet computer. Exit status 1 if a pair of runs differs by a single bit.
"""
import json
import math
import sys
import time

import numpy as np
from byhand import drives_along
from common import G, Crimson, table
from scipy.special import ellipj, ellipk

LINK = ('<robot name="r"><link name="base"/><joint name="j" type="revolute"><parent link="base"/><child link="l"/><origin xyz="0 0 2"/>'
        '<axis xyz="0 1 0"/><limit lower="-3.14" upper="3.14" effort="1" velocity="99"/></joint><link name="l"><inertial><origin xyz="0 0 -1"/>'
        '<mass value="1"/><inertia ixx="1e-6" iyy="1e-6" izz="1e-6" ixy="0" ixz="0" iyz="0"/></inertial></link></robot>')
ROD = ('<link name="l{k}"><inertial><origin xyz="0 0 -0.5"/><mass value="1"/><inertia ixx="{i}" iyy="{i}" izz="0.001" ixy="0" ixz="0" iyz="0"/></inertial></link>'
       '<joint name="j{k}" type="continuous"><parent link="{on}"/><child link="l{k}"/><origin xyz="0 0 {z}"/><axis xyz="0 1 0"/></joint>')
RODS = '<robot name="rods"><link name="base"/>' + ROD.format(k=0, on="base", z=0, i=1 / 12) + ROD.format(k=1, on="l0", z=-1, i=1 / 12) + "</robot>"
BODY = ('<robot name="b"><link name="body"><inertial><mass value="1"/><inertia ixx="{i}" iyy="{i}" izz="{i}" ixy="0" ixz="0" iyz="0"/></inertial>'
        "<collision><geometry>{shape}</geometry></collision></link></robot>")
CUBE, BALL = BODY.format(i=0.01 / 6, shape='<box size="0.1 0.1 0.1"/>'), BODY.format(i=0.4 * 0.01, shape='<sphere radius="0.1"/>')


def write(c, name, xml, **e):
    p = c.project("model-import", "bench")
    with open(f"{c.folder(p)}/models/{name}.urdf", "w") as f:
        f.write(xml)
    with open(f"{c.folder(p)}/experiments/{name}.json", "w") as f:
        json.dump({"format": "crimson-experiment/1", **e, "model": {"file": f"models/{name}.urdf", **e.get("model", {})}}, f)
    return p, f"experiments/{name}.json"


def slope(deg, g=G):
    a = math.radians(deg)
    return [g * math.sin(a), 0, -g * math.cos(a)]


def cases(c):
    """name, reference, unit, error(run), (project, file), overrides, steps in s (coarse first)"""
    # The planar simple pendulum of the IFToMM library: 1 m, 1 kg, let go level, 10 s, g = 9.81.
    g, k = 9.81, math.sin(math.pi / 4)
    w0 = math.sqrt(g / (1 + 1e-6))

    def pendulum(r):
        t = r.telemetry()
        _, cn, dn, _ = ellipj(w0 * t["time"], k * k)
        angle = 2 * np.arcsin(k * cn / dn)
        return np.hypot(np.sin(t["j"]) - np.sin(angle), np.cos(t["j"]) - np.cos(angle)).max()
    spec = write(c, "pendulum", LINK, model={"fixed_base": True}, world={"gravity": [0, 0, -g]}, initial={"joints": {"j": math.pi / 2}},
                 simulation={"duration": 10, "timestep": 1e-3, "integrator": "RK4", "record_rate": 100})
    yield "Simple pendulum from level, 10 s, RK4", f"Jacobi elliptic functions; period {4 * ellipk(k * k) / w0:.5f} s", "m", pendulum, spec, {}, (4e-3, 2e-3, 1e-3)
    yield "The same, implicitfast", "the same", "m", pendulum, spec, {"simulation.integrator": "implicitfast"}, (1e-3, 5e-4)

    def energy(r):
        t = r.telemetry()
        e = t["potential energy"] + t["kinetic energy"]
        return 100 * abs(e - e[0]).max() / (4 * g)
    rods = write(c, "rods", RODS, model={"fixed_base": True}, world={"gravity": [0, 0, -g]}, initial={"joints": {"j0": math.pi / 2}},
                 simulation={"duration": 60, "timestep": 1e-3, "integrator": "RK4"})
    yield "Double pendulum let go level: energy over 60 s, RK4", f"constant; % of the {4 * g:.2f} J between hanging and upright", "%", energy, rods, {}, (2e-3, 1e-3)
    yield "The same, implicitfast", "the same", "%", energy, rods, {"simulation.integrator": "implicitfast"}, (1e-3, 5e-4)

    q = c.project("quadcopter")
    yield "Free fall, 1 s, RK4", "-g t^2/2", "m", lambda r: abs(r["final_quad_z"] + G / 2), (q, "experiments/open-loop.json"), {}, (1e-3,)
    yield "The same, implicitfast", "-g t^2/2", "m", lambda r: abs(r["final_quad_z"] + G / 2), (q, "experiments/open-loop.json"), {"simulation.integrator": "implicitfast"}, (1e-3, 5e-4)
    lag = 1 - 2 * 0.03 * (1 - math.exp(-1 / 0.03)) + 0.015 * (1 - math.exp(-2 / 0.03))
    up = 4 * 9.485e-7 * 1300**2 / 0.429646 * lag - G
    yield "Climb with the rotors' lag, 1 s", f"{up:.5f} m/s", "m/s", lambda r: abs(r["final_quad_speed"] - up), (q, "experiments/open-loop.json"), {
        f"control.commands.{n}": 1300 for n in ("front_left", "front_right", "rear_left", "rear_right")}, (1e-3,)

    way = lambda a: lambda r: abs(r["final_body_x"] - a / 2) / (a / 2) * 100
    contact = lambda name, model, h, mu: write(c, name, model, model={"friction": mu}, world={"gravity": slope(20), "ground": {"friction": mu}},
                                               initial={"bodies": {"body": {"pos": [0, 0, h]}}}, simulation={"duration": 1, "timestep": 1e-3})
    a = G * (math.sin(math.radians(20)) - 0.2 * math.cos(math.radians(20)))
    yield "Block sliding down 20 deg, friction 0.2", f"g (sin - mu cos) t^2/2 = {a / 2:.5f} m", "%", way(a), contact("slides", CUBE, 0.05, 0.2), {}, (1e-3, 5e-4)
    yield "Block held on 20 deg, friction 0.5", "no motion, as mu > tan 20 deg; creep in 1 s", "m", lambda r: abs(r["final_body_x"]), contact("holds", CUBE, 0.05, 0.5), {}, (1e-3, 5e-4)
    a = 5 / 7 * G * math.sin(math.radians(20))
    yield "Ball rolling down 20 deg", f"5/7 g sin t^2/2 = {a / 2:.5f} m", "%", way(a), contact("rolls", BALL, 0.1, 0.8), {}, (1e-3, 5e-4)
    tower = write(c, "tower", CUBE, model={"friction": 0.5}, world={"ground": {"friction": 0.5}, "objects": [
        {"name": f"c{i}", "type": "box", "size": [0.1, 0.1, 0.1], "pos": [0, 0, 0.05 + 0.1 * i], "mass": 1, "friction": 0.5} for i in range(1, 10)]},
        initial={"bodies": {"body": {"pos": [0, 0, 0.05]}}}, simulation={"duration": 10, "timestep": 1e-3})
    yield "Stack of ten 1 kg cubes, 10 s: sink of the top one", "no motion of rigid cubes", "m", lambda r: 0.95 - r["final_c9_z"], tower, {}, (1e-3,)

    arm = c.project("robot-arm")
    yield "DC motor on a voltage step: angle after 0.3 s", "closed form, 0.2459875 rad", "rad", lambda r: abs(r["final_base_yaw_position"] - 0.24598745), (arm, "experiments/motor-step.json"), {}, (1e-3, 5e-4)
    yield "Winding of a loaded motor after 2 min", "44.997 degC, heat equation for the static current", "K", lambda r: abs(r["final_elbow_temperature"] - 44.997293), (arm, "experiments/hold-level.json"), {"simulation.duration": 120, "simulation.record_rate": 10}, (1e-3,)
    plan = drives_along("carry", np.arange(0, 11.5005, 0.01))[:, 1]

    def torque(r):
        return 100 * np.sqrt(np.mean((r.telemetry()["shoulder torque"] - plan) ** 2)) / np.sqrt(np.mean(plan**2))
    yield "Arm carries 1 kg along a path: shoulder torque", "Newton and Euler for the planned motion; RMS gap over RMS torque", "%", torque, (arm, "experiments/carry.json"), {}, (1e-3,)

    rover = c.project("mobile-robot")
    yield "Rover on a circle: radius", "313.458 mm, motor equations and rolling", "%", lambda r: abs(r["steady_radius"] / 0.31345832 - 1) * 100, (rover, "experiments/open-loop.json"), {"control.voltage.left": 3, "simulation.duration": 8}, (1e-3,)
    yield "Rover round the course with a lidar: energy balance", "0 J of about 15 J", "J", lambda r: abs(r["energy_error"]), (rover, "experiments/course.json"), {}, (1e-3,)
    yield "Quadcopter mission on sensors: RMS distance from the plan", "no reference; for speed and repeatability", "m", lambda r: r["position_error_rms"], (q, "experiments/mission.json"), {}, (1e-3,)


def main():
    c, rows, data, different, start = Crimson(), [], [], [], time.time()
    for name, reference, unit, error, (project, file), overrides, steps in cases(c):
        last = None
        for h in steps:
            pair = [c.simulate(project, file, {**overrides, "simulation.timestep": h}) for _ in range(2)]
            same = pair[0].raw() == pair[1].raw()
            if not same:
                different.append(f"{name}, {h} s")
            e = error(pair[0])
            order = math.log2(last / e) if last and e > 1e-10 else None
            wall, mb = min(r["wall_time"] for r in pair), max(r.record["usage"]["maxRssKB"] for r in pair) / 1e3
            row = {"case": name, "reference": reference, "step_ms": h * 1e3, "error": e, "unit": unit, "order": order, "seconds": wall,
                   "real_time_factor": pair[0]["simulated_time"] / wall, "memory_mb": mb, "repeats": same}
            data.append(row)
            rows.append((name, f"{h * 1e3:g}", f"{e:.2g} {unit}", f"{order:.2f}" if order is not None else "", f"{wall:.2f}", f"{row['real_time_factor']:.0f}", f"{mb:.0f}", "yes" if same else "NO"))
            last = e
    table(f"robot.simulate on known answers ({time.time() - start:.0f} s in all)", rows,
          ("case", "step [ms]", "error", "order", "computing [s]", "times real time", "memory [MB]", "repeats bit for bit"))
    print("\nReferences:\n" + "\n".join(dict.fromkeys(f"- {d['case']}: {d['reference']}" for d in data)))
    if "--json" in sys.argv:
        with open(sys.argv[sys.argv.index("--json") + 1], "w") as f:
            json.dump(data, f, indent=1)
    if different:
        sys.exit("NOT REPEATED: " + "; ".join(different))


if __name__ == "__main__":
    main()
