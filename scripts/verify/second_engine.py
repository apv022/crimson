"""Recorded Crimson runs against a second engine (Drake) and against
integrators written here from the equations of motion.

    /opt/bench-backends/drake/bin/python3 scripts/verify/second_engine.py [arm quad rover motor contact]

Takes the original model files and the telemetry.csv of real runs, which it
makes itself with the real program. About a minute. Exit status 1 if a
difference is above the bound given with it.
"""
import math
import sys
import xml.etree.ElementTree as ET

import numpy as np
from byhand import JOINTS, rover_numbers
from common import EXAMPLES, G, Crimson, experiment, si, table, urdf_links
from scipy.integrate import solve_ivp

rows, late = [], []


def note(case, what, size, unit, bound, why):
    ok = size <= bound
    rows.append((case, what, f"{size:.2e} {unit}", f"{bound:.0e}", "ok" if ok else "ABOVE"))
    if not ok:
        late.append(f"{case}: {what}")
    if why:
        late_notes.append(f"{case}, {what}: {why}")


late_notes = []


def chain_plant(path, damping=None, rotor=None, gravity=-G):
    """The URDF as Drake reads it, on a fixed base, in continuous time."""
    from pydrake.multibody.parsing import Parser
    from pydrake.multibody.plant import MultibodyPlant
    plant = MultibodyPlant(0.0)
    Parser(plant).AddModels(path)
    plant.WeldFrames(plant.world_frame(), plant.GetFrameByName("base"))
    plant.mutable_gravity_field().set_gravity_vector([0, 0, gravity])
    for k, j in enumerate(JOINTS if damping else ()):
        joint = plant.GetJointByName(j)
        joint.set_default_damping(damping[k])
        act = plant.AddJointActuator(j, joint)
        act.set_default_rotor_inertia(rotor[k])
        act.set_default_gear_ratio(1.0)  # rotor holds Jr G^2 already
    plant.Finalize()
    return plant


def with_payload(plant, context, mass, edge=0.05):
    """The load that the experiment declares; the URDF gives its link no mass."""
    from pydrake.multibody.tree import SpatialInertia, UnitInertia
    i = edge**2 / 6
    plant.GetBodyByName("payload").SetSpatialInertiaInBodyFrame(context, SpatialInertia(mass, np.zeros(3), UnitInertia(i, i, i)))


def drives(name):
    acts = {a["name"]: a for a in experiment("robot-arm", name)["actuators"]}
    return ([si(acts[j]["viscous_friction"]) for j in JOINTS], [si(acts[j]["rotor_inertia"]) * acts[j]["gear"] ** 2 for j in JOINTS],
            [si(acts[j]["coulomb_friction"]) for j in JOINTS])


def arm(c):
    from pydrake.multibody.tree import MultibodyForces
    from pydrake.systems.analysis import ApplySimulatorConfig, Simulator, SimulatorConfig
    p = c.project("robot-arm")
    path = f"{EXAMPLES}/robot-arm/models/arm.urdf"

    # Inverse dynamics of a recorded motion, every step of 11.5 s.
    damp, rotor, dry = drives("carry")
    t = c.simulate(p, "experiments/carry.json", {"simulation.record_rate": 1000}).telemetry()
    col = lambda kind: np.column_stack([t[j + kind] for j in JOINTS])
    q, v, tau = col(""), col(" speed"), col(" torque")
    plant = chain_plant(path, [0.0] * 4, rotor)
    ctx = plant.CreateDefaultContext()
    with_payload(plant, ctx, 1.0)
    a = np.diff(v, axis=0) / np.diff(t["time"])[:, None]
    gap, used = np.zeros(4), 0
    for k in range(len(a) - 1):  # the last row is an instant, not a step
        plant.SetPositions(ctx, q[k]), plant.SetVelocities(ctx, v[k])
        f = MultibodyForces(plant)
        plant.CalcForceElementsContribution(ctx, f)
        need = plant.CalcInverseDynamics(ctx, a[k], f) + damp * v[k + 1] + dry * np.sign(v[k + 1])
        moving = (np.minimum(abs(v[k]), abs(v[k + 1])) > 0.05) & (v[k] * v[k + 1] > 0)
        gap = np.maximum(gap, np.where(moving, abs(need - tau[k]), 0))
        used += moving.sum()
    for j, g, size in zip(JOINTS, gap, abs(tau).max(0)):
        note("arm, carry", f"{j} torque, inverse dynamics by Drake (peak {size:.2f} N m)", g, "N m", 1e-5, "")
    print(f"arm: {used} joint steps above 0.05 rad/s compared; dry friction at rest is not determined by the motion")

    # Forward in Drake with the recorded drive torques; no dry friction, which
    # has no closed form at rest. An arm that stands up is an inverted pendulum
    # (the wrist alone multiplies an error by e^8 in a second), so its run is
    # started again from the record every 0.1 s. Hung from a ceiling the same arm
    # is stable and is followed for the whole 2 s without a correction. Half the
    # step must halve the gap, as the integrator is of first order.
    for mount, sign, every in (("standing, 0.1 s at a time", 1, 0.1), ("hanging, 2 s at once", -1, 9)):
        last = None
        for h in (1e-3, 5e-4, 2.5e-4):
            t = c.simulate(p, "experiments/fast-lift.json", {
                **{f"actuators.{j}.coulomb_friction": 0 for j in JOINTS}, "world.gravity": [0, 0, -sign * G],
                "simulation.record_rate": 1 / h, "simulation.timestep": h}).telemetry()
            q, v, tau = (np.column_stack([t[j + kind] for j in JOINTS]) for kind in ("", " speed", " torque"))
            plant = chain_plant(path, damp, rotor, -sign * G)
            sim = Simulator(plant)
            ApplySimulatorConfig(SimulatorConfig(integration_scheme="runge_kutta3", max_step_size=h, use_error_control=False), sim)
            ctx = sim.get_mutable_context()
            with_payload(plant, ctx, 1.0)
            port = plant.get_applied_generalized_force_input_port()
            worst = 0
            for k in range(len(q) - 1):
                if k % round(every / h) == 0:
                    plant.SetPositions(ctx, q[k]), plant.SetVelocities(ctx, v[k])
                    sim.Initialize()
                port.FixValue(ctx, tau[k])
                sim.AdvanceTo((k + 1) * h)
                worst = max(worst, abs(plant.GetPositions(ctx) - q[k + 1]).max())
            note("arm, fast lift", f"angles, forward by Drake, {mount}, step {h * 1000:g} ms", worst, "rad", 10 * h,
                 f"{last / worst:.2f} times less than at twice the step" if last else "")
            last = worst


def bars(c):
    """The double pendulum let go at 100 degrees: large swings in both engines."""
    from pydrake.systems.analysis import ApplySimulatorConfig, Simulator, SimulatorConfig
    p = c.project("model-import")
    free = {"parameters.start": "100 deg", "parameters.shape": 0.3, "simulation.duration": 5}
    plant = chain_plant(f"{EXAMPLES}/model-import/models/bars.urdf")
    sim = Simulator(plant)
    ApplySimulatorConfig(SimulatorConfig(integration_scheme="runge_kutta3", accuracy=1e-10, max_step_size=1e-3, use_error_control=True), sim)
    ctx = sim.get_mutable_context()
    for name in ("urdf", "sdf", "mjcf"):
        t = c.simulate(p, f"experiments/swing-{name}.json", free).telemetry()
        q = np.column_stack([t["shoulder"], t["elbow"]])
        ctx.SetTime(0)
        plant.SetPositions(ctx, q[0]), plant.SetVelocities(ctx, [0, 0])
        sim.Initialize()
        worst = 0
        for when, now in zip(t["time"][1:], q[1:]):
            sim.AdvanceTo(when)
            worst = max(worst, abs(plant.GetPositions(ctx) - now).max())
        note("double pendulum", f"angles over 5 s from 100 deg, {name.upper()}, both RK", worst, "rad", 1e-6, "")


def quadcopter(c):
    """Newton and Euler for one free body, in world axes for the centre of mass
    and body axes for the turning, with the recorded rotor speeds as the input."""
    root = ET.parse(f"{EXAMPLES}/quadcopter/models/quad.xml").getroot()
    i = root.find(".//inertial")
    m, com = float(i.get("mass")), np.array([float(x) for x in i.get("pos").split()])
    J = np.diag([float(x) for x in i.get("fullinertia").split()[:3]])
    Jinv = np.linalg.inv(J)
    acts = experiment("quadcopter", "open-loop")["actuators"]
    T, names = 0.03, [a["name"] for a in acts]
    lift = [float(a["thrust_coefficient"].split()[0]) for a in acts]
    drag = [float(a["torque_coefficient"].split()[0]) for a in acts]
    arm = [np.array([si(x) for x in a["pos"]]) - com for a in acts]
    wrench = np.array([[k * np.array([0, 0, 1.0]), k * np.cross(r, [0, 0, 1.0]) - a["spin"] * d * np.array([0, 0, 1.0])]
                       for k, d, r, a in zip(lift, drag, arm, acts)])  # rotor, (force, torque), axis

    def mat(q):
        w, x, y, z = q / np.linalg.norm(q)
        return np.array([[1 - 2 * (y * y + z * z), 2 * (x * y - w * z), 2 * (x * z + w * y)],
                         [2 * (x * y + w * z), 1 - 2 * (x * x + z * z), 2 * (y * z - w * x)],
                         [2 * (x * z - w * y), 2 * (y * z + w * x), 1 - 2 * (x * x + y * y)]])

    def quat(r, p, y):
        a, b = np.cos(np.array([r, p, y]) / 2), np.sin(np.array([r, p, y]) / 2)
        return np.array([a[0] * a[1] * a[2] + b[0] * b[1] * b[2], b[0] * a[1] * a[2] - a[0] * b[1] * b[2],
                         a[0] * b[1] * a[2] + b[0] * a[1] * b[2], a[0] * a[1] * b[2] - b[0] * b[1] * a[2]])

    def compare(t, first, last, wind=0.0, k_air=0.0):
        """Largest gap in place and in attitude between two records."""
        h = t["time"][1] - t["time"][0]
        P = np.column_stack([t[f"quad {x}"] for x in "xyz"])
        Q = np.array([quat(*a) for a in zip(t["quad roll"], t["quad pitch"], t["quad yaw"])])
        speed, goal = (np.column_stack([t[f"{n} {x}"] for n in names]) for x in ("speed", "command"))
        C = np.array([p + mat(q) @ com for p, q in zip(P, Q)])
        if first:  # speeds are not in the file: differences about the instant
            v = (C[first + 1] - C[first - 1]) / (2 * h)
            d = mat(Q[first - 1]).T @ mat(Q[first + 1])
            w = np.array([d[2, 1] - d[1, 2], d[0, 2] - d[2, 0], d[1, 0] - d[0, 1]]) / (4 * h)
        else:
            v = w = np.zeros(3)
        y = np.concatenate([C[first], v, Q[first], w])

        def f(s, y, w0, g):
            q, om = y[6:10], y[10:]
            F, M = np.tensordot((g + (w0 - g) * math.exp(-s / T)) ** 2, wrench, 1)
            u = np.array([wind, 0, 0]) - y[3:6]
            force = mat(q) @ F + k_air * np.linalg.norm(u) * u
            a, b, c_, d = q
            dq = 0.5 * np.array([-b * om[0] - c_ * om[1] - d * om[2], a * om[0] + c_ * om[2] - d * om[1],
                                 a * om[1] - b * om[2] + d * om[0], a * om[2] + b * om[1] - c_ * om[0]])
            return np.concatenate([y[3:6], force / m - [0, 0, G], dq, Jinv @ (M - np.cross(om, J @ om))])
        far = turned = 0.0
        for k in range(first, last):  # classical Runge-Kutta; the input is smooth inside a step
            a = (speed[k], goal[k])
            k1 = f(0, y, *a)
            k2 = f(h / 2, y + h / 2 * k1, *a)
            k3 = f(h / 2, y + h / 2 * k2, *a)
            k4 = f(h, y + h * k3, *a)
            y = y + h / 6 * (k1 + 2 * k2 + 2 * k3 + k4)
            far = max(far, np.linalg.norm(y[:3] - C[k + 1]))
            e = mat(y[6:10]).T @ mat(Q[k + 1])
            turned = max(turned, math.asin(min(1, np.linalg.norm([e[2, 1] - e[1, 2], e[0, 2] - e[2, 0], e[1, 0] - e[0, 1]]) / 2)))
        return far, turned

    p = c.project("quadcopter")
    speeds = {"front_left": 1154, "rear_left": 1060, "rear_right": 1100, "front_right": 1020}
    for h in (1e-3, 5e-4):
        t = c.simulate(p, "experiments/open-loop.json", {**{f"control.commands.{k}": v for k, v in speeds.items()},
                                                         "simulation.timestep": h, "simulation.record_rate": 1 / h}).telemetry()
        far, turned = compare(t, 0, len(t["time"]) - 1)
        note("quadcopter, tumbling", f"place after 1 s, step {h * 1000:g} ms", far, "m", 15 * h, "the thrust keeps its direction during a step, so the gap is half a step times the turning: first order")
        over = max(math.degrees(math.acos(max(-1, mat(quat(*a))[2, 2]))) for a in zip(t["quad roll"], t["quad pitch"], t["quad yaw"]))
        note("quadcopter, tumbling", f"attitude, step {h * 1000:g} ms", turned, "rad", 10 * h, f"it leans by up to {over:.0f} deg")
    t = c.simulate(p, "experiments/mission.json", {"simulation.record_rate": 1000, "simulation.duration": 12}).telemetry()
    far, turned = compare(t, 5000, 7000)
    note("quadcopter, mission", "place after 2 s of the recorded rotor speeds alone", far, "m", 2e-2, "")
    note("quadcopter, mission", "attitude after the same 2 s", turned, "rad", 1e-2, "")
    t = c.simulate(p, "experiments/draught.json", {"control.state": "truth", "simulation.record_rate": 1000, "simulation.duration": 13}).telemetry()
    far, turned = compare(t, 10000, 12000, wind=4.0, k_air=0.5 * 1.225 * 80e-4)
    note("quadcopter, draught", "place in the first 2 s of a 4 m/s wind", far, "m", 2e-2, "")

    # The IMU without noise, against the recorded motion: turning rate and
    # specific force at the place of the sensor, from second differences.
    quiet = {f"sensors.imu.{k}": 0 for k in ("gyro_noise", "accel_noise", "gyro_bias", "accel_bias")}
    t = c.simulate(p, "experiments/mission.json", {**quiet, "control.state": "truth", "simulation.record_rate": 1000, "simulation.duration": 8}).telemetry()
    h, at = 1e-3, np.array([0, 0, 9.5e-3])
    k = np.arange(4000, 8000)
    R = np.array([mat(quat(*a)) for a in zip(*(t[f"quad {x}"][3998:8001] for x in ("roll", "pitch", "yaw")))])
    place = np.column_stack([t[f"quad {x}"][3998:8001] for x in "xyz"]) + R @ at
    acc = (place[2:] - 2 * place[1:-1] + place[:-2]) / h**2 + [0, 0, G]
    force = np.einsum("nji,nj->ni", R[1:-1], acc)
    d = np.einsum("nji,njk->nik", R[:-2], R[2:])
    turning = np.column_stack([d[:, 2, 1] - d[:, 1, 2], d[:, 0, 2] - d[:, 2, 0], d[:, 1, 0] - d[:, 0, 1]]) / (4 * h)
    read = lambda what: np.column_stack([t[f"sensor imu {what} {x}"] for x in "xyz"])
    gyro, accel = read("gyro")[3999:8000], read("accel")[3999:8000]
    note("IMU, mission without noise", f"turning rate (up to {abs(gyro).max():.2f} rad/s)", abs(gyro - turning).max(), "rad/s", 5e-2, "")
    for late_by in (0, 1):
        gap = np.sqrt(np.mean((accel[late_by:] - force[:len(force) - late_by]) ** 2))
        note("IMU, mission without noise", f"specific force, RMS, read as {late_by} step(s) old", gap, "m/s2", 5e-2, "")


def rover(c):
    """Two wheels that roll without slipping: one equation for the speed of the
    axle's middle, one for the turn, and the current of each motor."""
    n = rover_numbers()
    half, r = n["track"] / 2, n["r"]
    inertia = np.array([[n["M"] + 2 * n["J"] / r**2, 0], [0, n["Izz"] + 2 * n["J"] * half**2 / r**2]])

    def f(t, y, left, right):
        x, _, th, v, om, il, ir = y
        push, di = [], []
        for side, volts, i in ((-1, left, il), (1, right, ir)):
            w = (v + side * om * half) / r
            gear = n["eff"] if i * w >= 0 else 1 / n["eff"]
            push.append((gear * n["kg"] * i - n["b"] * w - n["fc"] * math.tanh(w / 1e-4)) / r)
            di.append((volts - n["R"] * i - n["kg"] * w) / n["Le"])
        force = [push[0] + push[1] + n["M"] * n["x"] * om**2, (push[1] - push[0]) * half - n["M"] * n["x"] * v * om]
        a = np.linalg.solve(inertia, force)
        return [v * math.cos(th), v * math.sin(th), om, *a, *di]

    p = c.project("mobile-robot")
    for name, left, right, span in (("straight, 3 V", 3, 3, 4), ("circle, 1.5 and 3 V", 1.5, 3, 8), ("straight, 6 V", 6, 6, 4), ("circle, 3 and 6 V", 3, 6, 8)):
        t = c.simulate(p, "experiments/open-loop.json", {"control.voltage.left": left, "control.voltage.right": right, "simulation.duration": span}).telemetry()
        k = t["time"] >= 0.5
        s = solve_ivp(f, (0.5, span), [0] * 7, args=(left, right), method="Radau", rtol=1e-9, atol=1e-11, t_eval=t["time"][k])
        way = np.sum(np.hypot(np.diff(s.y[0]), np.diff(s.y[1])))
        far = np.hypot(t["chassis x"][k] - t["chassis x"][k][0] - s.y[0], t["chassis y"][k] - s.y[1]).max()
        sink, up = 0.04 - t["chassis z"][-1], -np.degrees(t["chassis pitch"].min())
        why = f"the tyres sink in by {sink * 1e6:.0f} um, and rolling on half of that explains {sink / 2 / r * way * 1000:.2f} mm"
        if up > 0.5:
            why += f"; the caster leaves the floor at the start (pitch {up:.1f} deg), which a planar model does not have"
        note(f"rover, {name}", f"place after {way:.2f} m", far, "m", 2e-3 * way, why)
        note(f"rover, {name}", f"heading after {abs(s.y[2][-1]):.2f} rad", abs(t["chassis yaw"][k] - s.y[2]).max(), "rad", 1e-2, "")

    # Spinning wheels on a slope: the acceleration on either side of the steepest one.
    mu, got = 0.3, []
    grip = mu * (n["L"] - n["x"]) / (n["L"] - mu * n["h"])
    for deg in (12, 14, 15, 16, 18):
        t = c.simulate(p, "experiments/traction.json", {"parameters.slope": f"{deg} deg", "simulation.duration": 1.9}).telemetry()
        k = t["time"] > 0.15
        a = 2 * np.polyfit(t["time"][k], t["chassis x"][k], 2)[0]
        got.append(a)
        note("rover, slope", f"acceleration uphill at {deg} deg ({a:+.4f} m/s2)", abs(a - G * (grip * math.cos(math.radians(deg)) - math.sin(math.radians(deg)))), "m/s2", 5e-3, "")
    steepest = np.interp(0, got[::-1], (18, 16, 15, 14, 12))
    note("rover, slope", f"steepest slope ({steepest:.3f} deg, interpolated)", abs(steepest - math.degrees(math.atan(grip))), "deg", 0.03, "")


def motor(c):
    """Current, speed, angle and winding temperature together, with the drive's
    current limit, against solve_ivp on the differential equations."""
    R0, L, k, eff, alpha, b = 1.1, 0.4e-3, 6.8, 0.8, 0.00393, 20.0
    links, _ = urdf_links(f"{EXAMPLES}/robot-arm/models/arm.urdf")
    at = {"upper_arm": 0, "forearm": 0.3, "hand": 0.55}
    J = links["turntable"][2][2, 2] + 0.03 + 0.05**2 / 6 + 0.635**2 + sum(links[n][2][2, 2] + links[n][0] * (x + links[n][1][0]) ** 2 for n, x in at.items())

    def f(t, y):
        i, w, _, T = y
        R = R0 * (1 + alpha * (T - 20))
        di = (10 - R * i - k * w) / L
        if i >= 6 and di > 0:  # the drive holds its limit
            i, di = 6.0, 0.0
        return [di, (eff * k * i - b * w) / J, w, (R * i * i - (T - 25) / 4) / 1.0]

    p = c.project("robot-arm")
    for h in (2.5e-4, 1.25e-4):
        t = c.simulate(p, "experiments/motor-step.json", {
            "control.commands.base_yaw": 10, "actuators.base_yaw.viscous_friction": b, "simulation.duration": 2.8, "simulation.timestep": h,
            "actuators.base_yaw.thermal": {"resistance": 4, "capacitance": 1, "ambient": 25, "copper_tempco": alpha, "reference": 20}}).telemetry()
        s = solve_ivp(f, (0, 2.8), [0, 0, 0, 25], method="Radau", rtol=1e-9, atol=1e-11, max_step=1e-3, t_eval=np.minimum(t["time"], 2.8))
        T = t["base_yaw temperature"]
        note("motor with heat", f"winding temperature, which rises by {T[-1] - 25:.1f} K, step {h * 1000:g} ms", abs(T - s.y[3]).max(), "K", 0.05, "")
        note("motor with heat", f"current (6 A limit, {t['base_yaw current'][-1]:.3f} A at the end)", abs(t["base_yaw current"] - s.y[0])[10:].max(), "A", 0.02, "")
        note("motor with heat", "speed", abs(t["base_yaw speed"] - s.y[1]).max(), "rad/s", 2e-3, "")
        note("motor with heat", "angle", abs(t["base_yaw"] - s.y[2]).max(), "rad", 2e-3, "")


BLOCK = """<robot name="block"><link name="body"><inertial><mass value="1"/><inertia ixx="{i}" iyy="{i}" izz="{i}" ixy="0" ixz="0" iyz="0"/></inertial>
<collision><geometry><box size="0.1 0.1 0.1"/></geometry></collision></link></robot>"""


def block_run(c, slope, mu, span=1.0, h=1e-3):
    import json
    p = c.project("model-import", "block")
    with open(f"{c.folder(p)}/models/block.urdf", "w") as f:
        f.write(BLOCK.format(i=0.01 / 6))
    a = math.radians(slope)
    with open(f"{c.folder(p)}/experiments/block.json", "w") as f:
        json.dump({"format": "crimson-experiment/1", "model": {"file": "models/block.urdf", "friction": mu},
                   "world": {"gravity": [G * math.sin(a), 0, -G * math.cos(a)], "ground": {"friction": mu}},
                   "initial": {"bodies": {"body": {"pos": [0, 0, 0.05]}}},
                   "simulation": {"duration": span, "timestep": h, "record_rate": 100}}, f)
    return c.simulate(p, "experiments/block.json").telemetry()


def drake_block(slope, mu, span=1.0, h=1e-3):
    from pydrake.geometry import AddRigidHydroelasticProperties, HalfSpace, ProximityProperties, SceneGraphConfig
    from pydrake.math import RigidTransform
    from pydrake.multibody.parsing import Parser
    from pydrake.multibody.plant import AddMultibodyPlantSceneGraph, CoulombFriction
    from pydrake.systems.analysis import Simulator
    from pydrake.systems.framework import DiagramBuilder
    builder, a = DiagramBuilder(), math.radians(slope)
    plant, graph = AddMultibodyPlantSceneGraph(builder, h)
    config = SceneGraphConfig()
    config.default_proximity_properties.compliance_type = "compliant"
    graph.set_config(config)
    plant.mutable_gravity_field().set_gravity_vector([G * math.sin(a), 0, -G * math.cos(a)])
    ground = ProximityProperties()
    ground.AddProperty("material", "coulomb_friction", CoulombFriction(mu, mu))
    AddRigidHydroelasticProperties(ground)
    plant.RegisterCollisionGeometry(plant.world_body(), RigidTransform(), HalfSpace(), "ground", ground)
    friction = f'<drake:proximity_properties><drake:mu_dynamic value="{mu}"/><drake:mu_static value="{mu}"/></drake:proximity_properties></collision>'
    Parser(plant).AddModelsFromString(BLOCK.format(i=0.01 / 6).replace("</collision>", friction), "urdf")
    plant.Finalize()
    sim = Simulator(builder.Build())
    ctx = plant.GetMyMutableContextFromRoot(sim.get_mutable_context())
    body = plant.GetBodyByName("body")
    plant.SetFreeBodyPose(ctx, body, RigidTransform([0, 0, 0.05]))
    sim.AdvanceTo(span)
    return plant.EvalBodyPoseInWorld(ctx, body).translation()[0]


def contact(c):
    a = G * (math.sin(math.radians(20)) - 0.2 * math.cos(math.radians(20)))
    mine, drake = block_run(c, 20, 0.2)["body x"][-1], drake_block(20, 0.2)
    print(f"block sliding for 1 s on 20 deg with friction 0.2: formula {a / 2:.5f} m, Crimson {mine:.5f} m, Drake {drake:.5f} m")
    note("sliding block", "distance after 1 s, Crimson against g (sin - mu cos) t^2/2", abs(mine - a / 2), "m", 0.01 * a / 2, "")
    note("sliding block", "the same, Drake against the formula", abs(drake - a / 2), "m", 0.01 * a / 2, "")
    mine, drake = block_run(c, 20, 0.5)["body x"][-1], drake_block(20, 0.5)
    note("held block", "creep in 1 s with friction 0.5, Crimson", abs(mine), "m", 1e-3, "")
    note("held block", "the same, Drake", abs(drake), "m", 1e-3, "")


CASES = {"arm": arm, "bars": bars, "quad": quadcopter, "rover": rover, "motor": motor, "contact": contact}

if __name__ == "__main__":
    crimson = Crimson()
    for case in sys.argv[1:] or CASES:
        CASES[case](crimson)
    table("Largest differences", rows, ("case", "what", "difference", "bound", ""))
    print("\n" + "\n".join(late_notes))
    if late:
        sys.exit("ABOVE THE BOUND: " + "; ".join(late))
