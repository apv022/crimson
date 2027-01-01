#!/usr/bin/env python3
"""Compare rigid-body engines on cases with known answers.

    python3 scripts/backends/bench.py                 # everything installed
    python3 scripts/backends/bench.py --json out.json --markdown out.md
    python3 scripts/backends/bench.py --engine mujoco=/path/to/python3 --only pendulum

Each engine runs in its own Python interpreter, and each case in a fresh
process, twice. An engine that is missing is skipped and reported. The model is
the same URDF text for every engine and the time step is the same. Every engine
runs with its own defaults and with one documented "tuned" setup; see SETUPS.
"""
import argparse
import hashlib
import json
import math
import os
import platform
import resource
import statistics
import subprocess
import sys
import tempfile
import time

DT = 0.001
G = 9.81
REPEATS = 3  # timing repeats inside a process; the median is reported

INTERPRETERS = {
    "mujoco": ["/opt/crimson-modules/robotics/bin/python3", "/opt/bench-backends/mujoco/bin/python3"],
    "pybullet": ["/opt/bench-backends/pybullet/bin/python3"],
    "drake": ["/opt/bench-backends/drake/bin/python3"],
}
MODULE = {"mujoco": "mujoco", "pybullet": "pybullet", "drake": "pydrake"}

# What each setup changes. "default" keeps the engine's own settings apart from
# the time step, gravity, friction and the changes named in COMMON.
COMMON = {
    "mujoco": "fusestatic off, so that the bodies match the URDF links",
    "pybullet": "inertia taken from the file (URDF_USE_INERTIA_FROM_FILE); the built-in joint motors are off",
    "drake": "friction written into the URDF as drake:proximity_properties; "
             "without it the parser silently uses 1.0",
}
SETUPS = {
    "mujoco": {
        "default": "Euler (semi-implicit), Newton solver, pyramidal cone",
        "implicitfast": "implicitfast integrator, otherwise default",
        "elliptic": "implicitfast and elliptic cone, otherwise default",
        "tuned": "RK4 for the pendulums and the arm; implicitfast, elliptic cone, impratio 10 and "
                 "solref 0.002 (contact time constant; default 0.02) for contacts",
    },
    "pybullet": {
        "default": "50 solver iterations, linear and angular damping 0.04",
        "tuned": "all damping set to 0, 200 solver iterations",
    },
    "drake": {
        "default": "discrete plant, lagged contact approximation, point contact",
        "tuned": "continuous plant with RK3 at a fixed 1 ms step for the pendulums and the arm; "
                 "discrete with hydroelastic contact (rigid ground, compliant solids) for contacts",
    },
}


# ---------------------------------------------------------------- the models

def inertial(m, ixx, iyy, izz, z=0.0):
    return (f'<inertial><origin xyz="0 0 {z}"/><mass value="{m}"/>'
            f'<inertia ixx="{ixx!r}" iyy="{iyy!r}" izz="{izz!r}" ixy="0" ixz="0" iyz="0"/></inertial>')


def chain(n, length, mass, axes, damping=0.0):
    """A fixed base and n uniform thin rods that hang down from it."""
    i = mass * length * length / 12
    out = ['<robot name="chain"><link name="base">' + inertial(1, 0.01, 0.01, 0.01) + "</link>"]
    for k in range(n):
        out.append(f'<link name="l{k}">' + inertial(mass, i, i, i / 50, -length / 2) + "</link>")
        parent, z = ("base", 0) if k == 0 else (f"l{k-1}", -length)
        out.append(f'<joint name="j{k}" type="continuous"><parent link="{parent}"/><child link="l{k}"/>'
                   f'<origin xyz="0 0 {z}"/><axis xyz="{axes[k]}"/><dynamics damping="{damping}" friction="0"/></joint>')
    return "".join(out) + "</robot>"


def solid(shape, size, mass):
    if shape == "box":
        i, geom = mass * size * size / 6, f'<box size="{size} {size} {size}"/>'
    else:
        i, geom = 0.4 * mass * size * size, f'<sphere radius="{size}"/>'
    return (f'<robot name="solid"><link name="body">{inertial(mass, i, i, i)}'
            f"<collision><geometry>{geom}</geometry></collision></link></robot>")


# -------------------------------------------------------------- the adapters
# Each adapter loads a chain or a set of free bodies above the plane z = 0 and
# offers step(), joints() -> (q, v) and bodies() -> [(x, y, z, qw, qx, qy, qz)].

class Mujoco:
    def __init__(self, setup, gravity, urdf=None, q0=None, solids=(), mu=0.0):
        import mujoco
        self.mj, self.np = mujoco, __import__("numpy")
        contacts = bool(solids)
        if urdf:
            spec = mujoco.MjSpec.from_string(urdf)
            spec.compiler.fusestatic = False
        else:
            spec = mujoco.MjSpec()
            plane = spec.worldbody.add_geom()
            plane.type = mujoco.mjtGeom.mjGEOM_PLANE
            plane.size = [0, 0, 1]
            for k, (xml, pos) in enumerate(solids):
                child = mujoco.MjSpec.from_string(xml)
                child.compiler.fusestatic = False
                frame = spec.worldbody.add_frame(pos=pos)
                body = frame.attach_body(child.body("body"), f"b{k}_", "")
                body.add_freejoint()
            for geom in spec.geoms:
                geom.friction = [mu, 0, 0]
        option = spec.option
        option.timestep, option.gravity = DT, gravity
        if setup in ("implicitfast", "elliptic") or (setup == "tuned" and contacts):
            option.integrator = mujoco.mjtIntegrator.mjINT_IMPLICITFAST
        elif setup == "tuned":
            option.integrator = mujoco.mjtIntegrator.mjINT_RK4
        if setup in ("elliptic", "tuned"):
            option.cone = mujoco.mjtCone.mjCONE_ELLIPTIC
        if setup == "tuned" and contacts:
            option.impratio = 10
            for geom in spec.geoms:
                geom.solref = [2 * DT, 1]
        self.m = spec.compile()
        self.d = mujoco.MjData(self.m)
        if q0:
            self.d.qpos[:] = q0
        mujoco.mj_forward(self.m, self.d)

    def step(self):
        self.mj.mj_step(self.m, self.d)

    def batch(self, n):
        self.mj.mj_step(self.m, self.d, n)

    def joints(self):
        return list(self.d.qpos), list(self.d.qvel)

    def bodies(self):
        return [list(self.d.qpos[i:i + 7]) for i in range(0, self.m.nq, 7)]


class Pybullet:
    batch = None  # the Python module has no call that runs many steps

    def __init__(self, setup, gravity, urdf=None, q0=None, solids=(), mu=0.0):
        import pybullet as p
        self.p = p
        p.connect(p.DIRECT)
        p.setTimeStep(DT)
        p.setGravity(*gravity)
        if setup == "tuned":
            p.setPhysicsEngineParameter(numSolverIterations=200)
        self.ids, self.n = [], len(q0 or ())
        flags = p.URDF_USE_INERTIA_FROM_FILE
        with tempfile.TemporaryDirectory() as tmp:
            def load(xml, **kw):
                path = os.path.join(tmp, "m.urdf")
                with open(path, "w") as f:
                    f.write(xml)
                return p.loadURDF(path, flags=flags, **kw)
            if urdf:
                self.ids.append(load(urdf, useFixedBase=True))
            else:
                # Bullet multiplies the two coefficients, so the plane has 1.
                plane = p.createMultiBody(0, p.createCollisionShape(p.GEOM_PLANE))
                p.changeDynamics(plane, -1, lateralFriction=1.0)
                for xml, pos in solids:
                    body = load(xml, basePosition=pos)
                    # Between two solids the product must also be mu.
                    p.changeDynamics(body, -1, lateralFriction=mu if len(solids) == 1 else math.sqrt(mu))
                    self.ids.append(body)
                if len(solids) > 1:
                    p.changeDynamics(plane, -1, lateralFriction=math.sqrt(mu))
        for body in self.ids:
            for link in range(-1, p.getNumJoints(body)):
                if setup == "tuned":
                    p.changeDynamics(body, link, linearDamping=0, angularDamping=0)
        for k in range(self.n):
            p.resetJointState(self.ids[0], k, q0[k])
            p.setJointMotorControl2(self.ids[0], k, p.VELOCITY_CONTROL, force=0)
        self.step = p.stepSimulation

    def joints(self):
        states = [self.p.getJointState(self.ids[0], k) for k in range(self.n)]
        return [s[0] for s in states], [s[1] for s in states]

    def bodies(self):
        out = []
        for b in self.ids:
            pos, (x, y, z, w) = self.p.getBasePositionAndOrientation(b)
            out.append([*pos, w, x, y, z])
        return out


class Drake:
    def __init__(self, setup, gravity, urdf=None, q0=None, solids=(), mu=0.0):
        import numpy as np
        from pydrake.geometry import AddRigidHydroelasticProperties, HalfSpace, ProximityProperties, SceneGraphConfig
        from pydrake.math import RigidTransform
        from pydrake.multibody.parsing import Parser
        from pydrake.multibody.plant import AddMultibodyPlantSceneGraph, CoulombFriction
        from pydrake.systems.analysis import ApplySimulatorConfig, Simulator, SimulatorConfig
        from pydrake.systems.framework import DiagramBuilder
        contacts = bool(solids)
        continuous = setup == "tuned" and not contacts
        builder = DiagramBuilder()
        plant, graph = AddMultibodyPlantSceneGraph(builder, 0.0 if continuous else DT)
        self.plant = plant
        plant.mutable_gravity_field().set_gravity_vector(np.array(gravity, float))
        if contacts:
            ground = ProximityProperties()
            ground.AddProperty("material", "coulomb_friction", CoulombFriction(mu, mu))
            if setup == "tuned":
                config = SceneGraphConfig()
                config.default_proximity_properties.compliance_type = "compliant"
                graph.set_config(config)
                AddRigidHydroelasticProperties(ground)
            plant.RegisterCollisionGeometry(plant.world_body(), RigidTransform(), HalfSpace(), "ground", ground)
            tag = (f'<drake:proximity_properties><drake:mu_dynamic value="{mu}"/><drake:mu_static value="{mu}"/>'
                   "</drake:proximity_properties></collision>")
            solids = [(xml.replace("</collision>", tag), pos) for xml, pos in solids]
        parser = Parser(plant)
        parser.SetAutoRenaming(True)
        frames = []
        if urdf:
            parser.AddModelsFromString(urdf, "urdf")
            plant.WeldFrames(plant.world_frame(), plant.GetFrameByName("base"))
        for xml, pos in solids:
            model = parser.AddModelsFromString(xml, "urdf")[0]
            frames.append((plant.GetBodyByName("body", model), RigidTransform(pos)))
        plant.Finalize()
        diagram = builder.Build()
        self.sim = Simulator(diagram)
        if continuous:
            ApplySimulatorConfig(SimulatorConfig(integration_scheme="runge_kutta3", max_step_size=DT,
                                                 use_error_control=False), self.sim)
        self.c = plant.GetMyMutableContextFromRoot(self.sim.get_mutable_context())
        for body, pose in frames:
            plant.SetFreeBodyPose(self.c, body, pose)
        if q0:
            plant.SetPositions(self.c, np.array(q0, float))
        self.solids = [b for b, _ in frames]
        self.sim.Initialize()
        self.k = 0

    def step(self):
        self.batch(1)

    def batch(self, n):
        self.k += n
        self.sim.AdvanceTo(self.k * DT)

    def joints(self):
        return list(self.plant.GetPositions(self.c)), list(self.plant.GetVelocities(self.c))

    def bodies(self):
        out = []
        for b in self.solids:
            pose = self.plant.EvalBodyPoseInWorld(self.c, b)
            out.append([*pose.translation(), *pose.rotation().ToQuaternion().wxyz()])
        return out


ADAPTERS = {"mujoco": Mujoco, "pybullet": Pybullet, "drake": Drake}
DOWN = (0, 0, -G)


def tilted(deg, heading=0):
    """Gravity as seen from a slope: the plane stays at z = 0, downhill is `heading` degrees from +x."""
    a, h = math.radians(deg), math.radians(heading)
    return (G * math.sin(a) * math.cos(h), G * math.sin(a) * math.sin(h), -G * math.cos(a))


# ----------------------------------------------------------------- the cases

def agm(a, b):
    while abs(a - b) > 1e-15 * a:
        a, b = (a + b) / 2, math.sqrt(a * b)
    return a


def pendulum(make):
    """A 1 m rod released at 120 degrees. T = 2 pi sqrt(Le/g) / agm(1, cos(a/2)), Le = 2L/3.

    Not 90 degrees: there the second-order period error of semi-implicit Euler
    happens to cancel, which makes every engine look exact.
    """
    amp = math.radians(120)
    exact = 2 * math.pi * math.sqrt((2 / 3) / G) / agm(1, math.cos(amp / 2))
    w = make(DOWN, urdf=chain(1, 1.0, 1.0, ["0 1 0"]), q0=[amp])
    crossings, last, trace, late = [], amp, [], 0.0
    for k in range(1, int(10.6 * exact / DT)):
        w.step()
        q = w.joints()[0][0]
        trace.append(q)
        if last < 0 <= q:
            crossings.append((k - 1 + last / (last - q)) * DT)
        if k * DT > 9.5 * exact:
            late = max(late, abs(q))
        last = q
    period = (crossings[-1] - crossings[0]) / (len(crossings) - 1)
    return {"period_s": period, "exact_s": exact, "error_pct": 100 * (period / exact - 1),
            "amplitude_kept_pct": 100 * late / amp, "periods": len(crossings) - 1}, trace


def double_energy(q, v):
    """Energy of two hanging uniform rods (1 m, 1 kg) from relative joint angles."""
    a, b, da, db = q[0], q[0] + q[1], v[0], v[0] + v[1]
    kinetic = 0.5 * (1 / 3) * da * da + 0.5 * (da * da + db * db / 4 + da * db * math.cos(a - b)) + 0.5 / 12 * db * db
    return kinetic - G * (0.5 * math.cos(a) + math.cos(a) + 0.5 * math.cos(b))


def double_pendulum(make):
    """Two rods released level. Exact energy is constant; drift is given against the 39.24 J between top and bottom."""
    w = make(DOWN, urdf=chain(2, 1.0, 1.0, ["0 1 0"] * 2), q0=[math.pi / 2, 0.0])
    scale = 2 * G * (0.5 + 1.0 + 0.5)
    first = double_energy(*w.joints())
    worst, trace, tail = 0.0, [], []
    steps = int(60 / DT)
    for k in range(steps):
        w.step()
        q, v = w.joints()
        e = double_energy(q, v) - first
        worst = max(worst, abs(e))
        if k >= steps - int(5 / DT):
            tail.append(e)
        if k % 10 == 0:
            trace += q
    return {"max_error_pct": 100 * worst / scale, "final_mean_error_pct": 100 * statistics.fmean(tail) / scale}, trace


def slope(make, shape, size, mu, exact, seconds=2.0, heading=0):
    half = size / 2 if shape == "box" else size
    h = math.radians(heading)
    w = make(tilted(20, heading), solids=[(solid(shape, size, 1.0), (0, 0, half))], mu=mu)
    # Least squares on x(t) after the contact has settled: x = c0 + c1 t + a t^2 / 2
    rows, trace = [], []
    for k in range(1, int(seconds / DT) + 1):
        w.step()
        pose = w.bodies()[0]
        x = pose[0] * math.cos(h) + pose[1] * math.sin(h)
        trace += pose
        if k * DT >= 0.5:
            rows.append((k * DT, x))
    import numpy as np
    t, x = np.array(rows).T
    a = 2 * float(np.polyfit(t, x, 2)[0])
    return {"acceleration": a, "exact": exact, "error_pct": 100 * (a / exact - 1)}, trace


def sliding_block(make):
    """A 0.2 m cube on a 20 degree slope, mu = 0.2: a = g (sin - mu cos)."""
    t = math.radians(20)
    return slope(make, "box", 0.2, 0.2, G * (math.sin(t) - 0.2 * math.cos(t)))


def sliding_diagonal(make):
    """The same slope with downhill at 45 degrees to the cube's edges. The answer does not change."""
    t = math.radians(20)
    return slope(make, "box", 0.2, 0.2, G * (math.sin(t) - 0.2 * math.cos(t)), heading=45)


def rolling_sphere(make):
    """A 0.1 m radius solid sphere on a 20 degree slope, mu = 0.8: a = 5/7 g sin."""
    return slope(make, "sphere", 0.1, 0.8, 5 / 7 * G * math.sin(math.radians(20)))


def holding_block(make):
    """The same slope with mu = 0.5, which should hold the cube still for 10 s."""
    w = make(tilted(20), solids=[(solid("box", 0.2, 1.0), (0, 0, 0.1))], mu=0.5)
    for _ in range(int(1 / DT)):
        w.step()
    start, trace = w.bodies()[0][0], []
    for _ in range(int(10 / DT)):
        w.step()
        trace.append(w.bodies()[0][0])
    return {"creep_mm_per_s": 1000 * (trace[-1] - start) / 10, "exact": 0.0}, trace


def resting(make):
    """A 1 kg, 0.1 m cube placed on the plane; penetration after 2 s."""
    w = make(DOWN, solids=[(solid("box", 0.1, 1.0), (0, 0, 0.05))], mu=0.5)
    trace = []
    for _ in range(int(2 / DT)):
        w.step()
        trace.append(w.bodies()[0][2])
    return {"penetration_um": 1e6 * (0.05 - trace[-1]), "exact": 0.0}, trace


def stack(make):
    """Ten 1 kg cubes of 0.1 m stacked face to face for 10 s, mu = 0.5."""
    n = 10
    w = make(DOWN, solids=[(solid("box", 0.1, 1.0), (0, 0, 0.05 + 0.1 * k)) for k in range(n)], mu=0.5)
    trace, began = [], time.perf_counter()
    for _ in range(int(10 / DT)):
        w.step()
    wall = time.perf_counter() - began
    drift = tilt = 0.0
    for b in w.bodies():
        trace += b
        drift = max(drift, math.hypot(b[0], b[1]))
        up = 1 - 2 * (b[4] ** 2 + b[5] ** 2)
        tilt = max(tilt, math.degrees(math.acos(max(-1, min(1, up)))))
    top = w.bodies()[-1][2]
    return {"standing": bool(top > 0.9), "max_drift_mm": 1000 * drift, "max_tilt_deg": tilt,
            "top_sink_mm": 1000 * (0.05 + 0.1 * (n - 1) - top), "steps_per_s": 10 / DT / wall}, trace


def arm(make):
    """Speed of a 6-joint arm without contact: 1 kHz steps, one thread."""
    axes = ["0 0 1", "0 1 0", "0 1 0", "1 0 0", "0 1 0", "1 0 0"]
    xml, q0 = chain(6, 0.3, 1.0, axes, damping=0.5), [0.1, 0.8, 0.5, 0.2, 0.4, 0.1]
    w, n = make(DOWN, urdf=xml, q0=q0), 20000
    loop, batch = [], []
    for _ in range(200):
        w.step()
    trace = w.joints()[0]
    for _ in range(REPEATS):
        t = time.perf_counter()
        for _ in range(n):
            w.step()
        loop.append(n / (time.perf_counter() - t))
        if w.batch:
            t = time.perf_counter()
            w.batch(n)
            batch.append(n / (time.perf_counter() - t))
    return {"steps_per_s": statistics.median(loop),
            "steps_per_s_native_loop": statistics.median(batch) if batch else None}, trace + w.joints()[0]


CASES = {"pendulum": pendulum, "double_pendulum": double_pendulum, "sliding_block": sliding_block, "sliding_diagonal": sliding_diagonal,
         "holding_block": holding_block, "rolling_sphere": rolling_sphere, "resting": resting,
         "stack": stack, "arm": arm}


# ---------------------------------------------------- formats, sizes, memory

FORMATS = {
    "urdf": '<robot name="a"><link name="base"/><link name="l"><inertial><mass value="2"/>'
            '<inertia ixx="1" iyy="1" izz="1" ixy="0" ixz="0" iyz="0"/></inertial></link>'
            '<joint name="j" type="revolute"><parent link="base"/><child link="l"/><axis xyz="0 1 0"/>'
            '<limit lower="-1" upper="1" effort="1" velocity="1"/></joint></robot>',
    "sdf": '<?xml version="1.0"?><sdf version="1.6"><model name="a"><link name="base"/><link name="l"><inertial>'
           "<mass>2</mass><inertia><ixx>1</ixx><ixy>0</ixy><ixz>0</ixz><iyy>1</iyy><iyz>0</iyz><izz>1</izz></inertia>"
           '</inertial></link><joint name="j" type="revolute"><parent>base</parent><child>l</child><axis>'
           "<xyz>0 1 0</xyz><limit><lower>-1</lower><upper>1</upper><effort>1</effort><velocity>1</velocity></limit>"
           "</axis></joint></model></sdf>",
    "mjcf": '<mujoco model="a"><worldbody><body name="base"><body name="l"><joint name="j" type="hinge" axis="0 1 0"/>'
            '<inertial pos="0 0 0" mass="2" diaginertia="1 1 1"/></body></body></worldbody></mujoco>',
}
# The child link has a shape but no <inertial>: what mass does the engine use?
NO_INERTIA = ('<robot name="a"><link name="base"/><link name="l"><collision><geometry><box size="0.1 0.1 0.1"/>'
              '</geometry></collision></link><joint name="j" type="revolute"><parent link="base"/><child link="l"/>'
              '<axis xyz="0 1 0"/><limit lower="-1" upper="1" effort="1" velocity="1"/></joint></robot>')


def load_mass(engine, text, suffix):
    """Load a file and return the mass of link "l" """
    with tempfile.TemporaryDirectory() as tmp:
        path = os.path.join(tmp, "m." + suffix)
        with open(path, "w") as f:
            f.write(text)
        if engine == "mujoco":
            import mujoco
            m = mujoco.MjModel.from_xml_path(path)
            return float(m.body("l").mass[0])
        if engine == "drake":
            from pydrake.multibody.parsing import Parser
            from pydrake.multibody.plant import MultibodyPlant
            plant = MultibodyPlant(DT)
            Parser(plant).AddModels(path)
            plant.Finalize()
            return float(plant.GetBodyByName("l").default_mass())
        import pybullet as p
        p.connect(p.DIRECT)
        ids = {"urdf": p.loadURDF, "sdf": p.loadSDF, "xml": p.loadMJCF}[suffix](path)
        for body in [ids] if isinstance(ids, int) else ids:
            for k in range(p.getNumJoints(body)):
                if p.getJointInfo(body, k)[12] == b"l":
                    return p.getDynamicsInfo(body, k)[0]
        raise RuntimeError("loaded, but the link was not found")


def installed(name):
    """Files on disk of a distribution and of everything it requires, in MB."""
    import importlib.metadata as md
    import re
    seen, todo, own = {}, [name], 0
    while todo:
        key = re.sub(r"[-_.]+", "-", todo.pop()).lower()
        if key in seen:
            continue
        try:
            dist = md.distribution(key)
        except md.PackageNotFoundError:
            continue
        seen[key] = sum(f.locate().stat().st_size for f in dist.files or () if f.locate().is_file())
        own = own or seen[key]
        todo += [re.match(r"[A-Za-z0-9._-]+", r).group() for r in dist.requires or () if "extra ==" not in r]
    return {"package_mb": own / 1e6, "with_requirements_mb": sum(seen.values()) / 1e6, "packages": sorted(seen)}


def about(engine):
    import importlib.metadata as md
    return {"version": md.version(engine), "python": platform.python_version(), "installed": installed(engine)}


def rss_mb():
    return resource.getrusage(resource.RUSAGE_SELF).ru_maxrss / 1024


def worker(engine, setup, case):
    if case == "about":
        out = about(engine)
    elif case == "baseline":
        import numpy  # noqa: F401
        out = {}
    elif case.startswith("format-"):
        kind = case[7:]
        text, suffix = (NO_INERTIA, "urdf") if kind == "no-inertia" else (FORMATS[kind], "xml" if kind == "mjcf" else kind)
        out = {"mass": load_mass(engine, text, suffix)}
    else:
        def make(gravity, **kw):
            return ADAPTERS[engine](setup, gravity, **kw)
        out, trace = CASES[case](make)
        if any(isinstance(v, float) and not math.isfinite(v) for v in out.values()):
            raise RuntimeError(f"not finite: {out}")
        out["sha256"] = hashlib.sha256(b"".join(float(x).hex().encode() for x in trace)).hexdigest()
    out["peak_rss_mb"] = rss_mb()
    print("@@" + json.dumps(out))


# ---------------------------------------------------------------- the runner

def call(python, engine, setup, case, timeout=900):
    env = dict(os.environ, OMP_NUM_THREADS="1", OPENBLAS_NUM_THREADS="1", PYTHONDONTWRITEBYTECODE="1")
    try:
        p = subprocess.run([python, os.path.abspath(__file__), "--worker", engine, setup, case],
                           capture_output=True, text=True, timeout=timeout, env=env)
    except subprocess.TimeoutExpired:
        return {"error": f"no result within {timeout} s"}
    for line in p.stdout.splitlines():
        if "@@" in line:  # Bullet prints without a newline
            return json.loads(line.split("@@", 1)[1])
    tail = [x for x in (p.stderr + p.stdout).strip().splitlines() if x.strip()]
    return {"error": tail[-1][:300] if tail else f"exit status {p.returncode}"}


def machine():
    info = {"system": platform.platform(), "cpus": os.cpu_count()}
    try:
        for line in subprocess.run(["lscpu"], capture_output=True, text=True).stdout.splitlines():
            key, _, value = line.partition(":")
            if key in ("Model name", "Hypervisor vendor", "L2 cache"):
                info[key.lower()] = value.strip()
    except OSError:
        pass
    return info


def find(overrides):
    found, skipped = {}, {}
    for engine, places in INTERPRETERS.items():
        reason = "no interpreter found"
        for python in [overrides[engine]] if engine in overrides else places + [sys.executable]:
            if not os.access(python, os.X_OK):
                continue
            p = subprocess.run([python, "-c", f"import {MODULE[engine]}"], capture_output=True, text=True)
            if p.returncode == 0:
                found[engine] = python
                break
            reason = f"{MODULE[engine]} does not import"
        if engine not in found:
            skipped[engine] = reason
    return found, skipped


def run(args):
    found, skipped = find(dict(e.split("=", 1) for e in args.engine))
    result = {"machine": machine(), "timestep_s": DT, "gravity": G, "common": COMMON, "setups": SETUPS,
              "skipped": skipped, "engines": {}}
    cases = args.only or list(CASES)
    for engine, python in found.items():
        entry = call(python, engine, "-", "about")
        entry["baseline_rss_mb"] = call(python, engine, "-", "baseline").get("peak_rss_mb")
        entry["formats"] = {k: call(python, engine, "-", "format-" + k) for k in [*FORMATS, "no-inertia"]}
        entry["results"] = {}
        for setup in SETUPS[engine]:
            entry["results"][setup] = {}
            for case in cases:
                first, second = (call(python, engine, setup, case) for _ in range(2))
                first["identical_rerun"] = "sha256" in first and first["sha256"] == second.get("sha256")
                if "steps_per_s" in first and "steps_per_s" in second:
                    first["steps_per_s_runs"] = [first["steps_per_s"], second["steps_per_s"]]
                entry["results"][setup][case] = first
                print(f"{engine} {setup} {case}: {json.dumps(first)}", file=sys.stderr)
        result["engines"][engine] = entry
    return result


ROWS = [
    ("Pendulum period error (120° release), %", "pendulum", "error_pct", "{:+.2g}"),
    ("Pendulum amplitude left after 10 periods, %", "pendulum", "amplitude_kept_pct", "{:.3f}"),
    ("Double pendulum, largest energy error in 60 s, %", "double_pendulum", "max_error_pct", "{:.2g}"),
    ("Double pendulum, mean energy error of the last 5 s, %", "double_pendulum", "final_mean_error_pct", "{:+.2g}"),
    ("Sliding block acceleration error, %", "sliding_block", "error_pct", "{:+.3f}"),
    ("The same, downhill at 45° to the cube's edges, %", "sliding_diagonal", "error_pct", "{:+.3f}"),
    ("Rolling sphere acceleration error, %", "rolling_sphere", "error_pct", "{:+.3f}"),
    ("Creep of a block that should hold, mm/s", "holding_block", "creep_mm_per_s", "{:.4f}"),
    ("Resting cube penetration, µm", "resting", "penetration_um", "{:.2f}"),
    ("Ten-cube stack stands for 10 s", "stack", "standing", "{}"),
    ("Stack: largest sideways drift, mm", "stack", "max_drift_mm", "{:.3f}"),
    ("Stack: sink of the top cube, mm", "stack", "top_sink_mm", "{:.3f}"),
    ("Stack: steps per second", "stack", "steps_per_s", "{:,.0f}"),
    ("6-joint arm: steps per second, loop in Python", "arm", "steps_per_s", "{:,.0f}"),
    ("6-joint arm: steps per second, loop in the engine", "arm", "steps_per_s_native_loop", "{:,.0f}"),
    ("Peak memory of the arm run, MB", "arm", "peak_rss_mb", "{:.0f}"),
]


def markdown(result):
    columns = [(e, s) for e, entry in result["engines"].items() for s in entry["results"]]
    lines = ["| Case | " + " | ".join(f"{e} {s}" for e, s in columns) + " |", "| --- |" + " ---: |" * len(columns)]
    for title, case, key, form in ROWS:
        cells = []
        for e, s in columns:
            r = result["engines"][e]["results"][s].get(case)
            if r is None:
                cells.append("not run")
            elif "error" in r:
                cells.append("failed")
            else:
                v = r.get(key)
                cells.append("n/a" if v is None else {True: "yes", False: "no"}[v] if isinstance(v, bool) else form.format(v))
        lines.append(f"| {title} | " + " | ".join(cells) + " |")
    cells = []
    for e, s in columns:
        rows = result["engines"][e]["results"][s].values()
        cells.append(f"{sum(r['identical_rerun'] for r in rows)} of {len(rows)}")
    lines += ["| Cases bit-identical in a second process | " + " | ".join(cells) + " |", "",
              "| Engine | Version | Installed with its requirements, MB | URDF | SDF | MJCF | URDF link without inertia |",
              "| --- | --- | ---: | --- | --- | --- | --- |"]
    for e, entry in result["engines"].items():
        f = entry["formats"]
        loads = ["loads" if "mass" in f[k] and abs(f[k]["mass"] - 2) < 1e-9 else "no" if "error" in f[k] else "wrong mass"
                 for k in FORMATS]
        none = f["no-inertia"]
        none = f"accepted, mass {none['mass']:g} kg" if "mass" in none else "refused"
        size = entry["installed"]
        lines.append(f"| {e} | {entry['version']} | {size['with_requirements_mb']:.0f} | "
                     + " | ".join(loads) + f" | {none} |")
    lines += [f"\nSkipped: {e} ({why})" for e, why in result["skipped"].items()]
    return "\n".join(lines)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--engine", action="append", default=[], metavar="NAME=PYTHON")
    ap.add_argument("--only", action="append", choices=list(CASES))
    ap.add_argument("--json", metavar="FILE")
    ap.add_argument("--markdown", metavar="FILE")
    ap.add_argument("--worker", nargs=3, help=argparse.SUPPRESS)
    args = ap.parse_args()
    if args.worker:
        return worker(*args.worker)
    result = run(args)
    for path, text in ((args.json, json.dumps(result, indent=1)), (args.markdown, markdown(result))):
        if path:
            with open(path, "w") as f:
                f.write(text + "\n")
    if not args.json:
        print(json.dumps(result, indent=1))
    if not args.markdown:
        print(markdown(result))


if __name__ == "__main__":
    main()
