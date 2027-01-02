"""Runs a compiled experiment (model.Compiled as JSON) in MuJoCo.

One step at time t: kinematics and velocity-dependent terms at t, sensors,
controller, actuators, accelerations, integration. docs/domains/robotics.md
has the equations.
"""
import importlib.util
import json
import math
import os
import re
import sys
import time
import traceback

sys.path[:0] = [os.path.join(os.path.dirname(os.path.abspath(__file__)), "controllers")]
import mujoco
import numpy as np

import sim_actuators
import sim_sensors
from base import FREE, HINGE, SLIDE, Ctx, NoTruth, free_address, joints_of, rpy_to_quat
from crimson_out import axis, line, main, write_csv
from sim_scene import Scene, contact_rows

MAX_STEPS = 50_000_000
MAX_RECORDS = 100_000
MAX_SPEED = 1e5   # rad/s or m/s; past it the solution has blown up
REACTIONS = 60    # joints whose reaction force is followed
BUILTIN = {"none": "none", "hold": "hold", "joint-trajectory": "joint_trajectory", "diff-drive": "diff_drive", "quadrotor": "quadrotor"}
INTEGRATORS = {"euler": mujoco.mjtIntegrator.mjINT_EULER, "rk4": mujoco.mjtIntegrator.mjINT_RK4,
               "implicit": mujoco.mjtIntegrator.mjINT_IMPLICIT, "implicitfast": mujoco.mjtIntegrator.mjINT_IMPLICITFAST}
WARNINGS = {"mjWARN_BADQPOS": "a position", "mjWARN_BADQVEL": "a speed", "mjWARN_BADQACC": "an acceleration"}


class Names:
    """Lower-case metric names without clashes."""

    def __init__(self):
        self.seen = {}

    def __call__(self, name):
        if name not in self.seen:
            s = re.sub(r"[^a-z0-9]+", "_", name.lower()).strip("_") or "x"
            k, n = s, 2
            while k in self.seen.values():
                k, n = f"{s}_{n}", n + 1
            self.seen[name] = k
        return self.seen[name]


def load_model(c, sensors):
    """The MuJoCo model with the sensors this runtime adds to it."""
    path = "model.compiled.xml"
    with open(path, "w", encoding="utf-8") as f:
        f.write(c["mjcf"])
    try:
        spec = mujoco.MjSpec.from_file(path)
        for s in sensors.values():
            s.attach(spec)
        joints = [j for j in spec.joints if int(j.type) in (HINGE, SLIDE) and j.name][:REACTIONS]
        for j in joints:
            site = f"crimson:joint:{j.name}"
            j.parent.add_site(name=site, pos=j.pos, zaxis=[float(v) for v in j.axis])
            for suffix, kind in (("force", mujoco.mjtSensor.mjSENS_FORCE), ("torque", mujoco.mjtSensor.mjSENS_TORQUE)):
                spec.add_sensor(name=f"crimson:joint-{suffix}:{j.name}", type=kind, objtype=mujoco.mjtObj.mjOBJ_SITE, objname=site)
        return spec.compile(), [j.name for j in joints]
    except ValueError as err:
        raise ValueError(f"MuJoCo cannot build the model: {err}") from None


def load_controller(c, ctx, code):
    cfg = c.get("control") or {}
    kind = cfg.get("type") or "none"
    if kind == "python":
        if not code:
            raise ValueError("this operation never runs a project's Python; use robot.simulate-code")
        path = cfg.get("file") or ""
        if not path or not os.path.isfile(path):
            raise ValueError(f"the controller file {path!r} is missing")
        sys.path.append(os.path.dirname(os.path.abspath(path)))  # last, so that it cannot hide a library
        spec = importlib.util.spec_from_file_location("experiment_controller", path)
        mod = importlib.util.module_from_spec(spec)
        guard(path, lambda: spec.loader.exec_module(mod))
        where = path
    elif kind in BUILTIN:
        mod = importlib.import_module(BUILTIN[kind])
        where = None
    else:
        raise ValueError(f"unknown control type {kind!r} (one of {', '.join(BUILTIN)}, python)")
    if not hasattr(mod, "Controller"):
        raise ValueError(f"{where or kind} defines no class Controller")
    return guard(where, lambda: mod.Controller(ctx)), where


def guard(path, call):
    """Runs code of the experiment's own controller and says where it failed."""
    if path is None:
        return call()
    try:
        return call()
    except Exception as err:  # noqa: BLE001 - user code may raise anything
        traceback.print_exc(file=sys.stdout)
        lines = [f.lineno for f in traceback.extract_tb(err.__traceback__) if os.path.abspath(f.filename) == os.path.abspath(path)]
        if isinstance(err, SyntaxError) and err.lineno:
            lines = [err.lineno]
        at = f", line {lines[-1]}" if lines else ""
        raise ValueError(f"{path}{at}: {type(err).__name__}: {err}") from None


def period(rate, dt, what, out):
    """Steps between two events at a rate; 0 means every step."""
    if not rate:
        return 1
    n = max(1, round(1 / (rate * dt)))
    real = 1 / (n * dt)
    if abs(real - rate) > 0.01 * rate:
        out.warn(f"{what} runs at {real:.6g} Hz, not {rate:.6g} Hz, because it must be a whole number of time steps.")
    return n


class Sim:
    def __init__(self, c, out, code):
        self.c, self.out = c, out
        sim = c["simulation"]
        self.dt, self.duration, self.seed = float(sim["timestep"]), float(sim["duration"]), int(sim.get("seed") or 0)
        if not (self.dt > 0 and self.duration > 0 and math.isfinite(self.duration / self.dt)):
            raise ValueError("the duration and the time step must be positive")
        if self.seed < 0:
            raise ValueError("the seed must not be negative")
        self.steps = max(1, round(self.duration / self.dt))
        if self.steps > MAX_STEPS:
            raise ValueError(f"{self.steps} time steps are more than {MAX_STEPS}; use a shorter duration or a longer time step")
        kind = (sim.get("integrator") or "implicitfast").lower()
        if kind not in INTEGRATORS:
            raise ValueError(f"unknown integrator {kind!r} (one of {', '.join(INTEGRATORS)})")

        self.sensors = sim_sensors.build(c.get("sensors"), self.seed)
        self.actuators = sim_actuators.build(c.get("actuators"), self.dt)
        m, self.reaction = load_model(c, self.sensors)
        self.m, self.d = m, mujoco.MjData(m)
        m.opt.timestep = self.dt
        m.opt.integrator, self.rk4 = INTEGRATORS[kind], kind == "rk4"
        m.opt.enableflags |= int(mujoco.mjtEnableBit.mjENBL_ENERGY)
        m.opt.disableflags |= int(mujoco.mjtDisableBit.mjDSBL_AUTORESET)  # a blow-up must be seen, not hidden
        if sim.get("contactTime"):
            m.geom_solref[:] = m.jnt_solref[:] = (sim["contactTime"], 1)
        # MuJoCo's dry friction in a joint lets it creep while it should stick:
        # by default at 0.02 rad/s for each 50 rad/s^2 of torque over inertia. Stiffer is a hundred times less.
        usual = (m.dof_solimp[:, :2] == (0.9, 0.95)).all(1)
        m.dof_solimp[usual, :2] = 0.999
        if m.nu:
            m.opt.disableflags |= int(mujoco.mjtDisableBit.mjDSBL_ACTUATION)
            out.warn(f"The model file's own {m.nu} actuator(s) are switched off; only the experiment's actuators act.")
        self.start()
        self.joints = joints_of(m, self.d)
        for s in self.sensors.values():
            s.bind(m, self.d, self.joints)
        self.drive = sim_actuators.Drive(self.actuators, m, self.joints, c.get("air"))
        if self.rk4 and self.actuators:
            out.warn("RK4 holds actuator forces constant over a step, so it is no more accurate than first order here; implicitfast also damps stiff motors.")

        for a in self.actuators.values():
            if a.type == "dc-motor":  # how fast back-EMF settles the joint, with the least inertia it has
                tau = a.R0 * float(m.dof_M0[self.joints[a.joint].dof]) / (a.eff * a.kg ** 2)
                if tau < 2 * self.dt:
                    out.warn(f"Motor {a.name}: with its gear it settles in about {tau * 1000:.2g} ms, which a time step of {self.dt * 1000:g} ms cannot resolve. Its steady values are right, the fast transient is not. Is the rotor inertia missing?")
        self.control_every = period(c.get("controlHz"), self.dt, "The controller", out)
        self.sensor_list = [(s, period(s.cfg.get("rate"), self.dt, f"Sensor {s.name}", out) if s.cfg.get("rate") else self.control_every) for s in self.sensors.values()]
        rate = sim.get("recordHz") or 50
        self.record_every = period(min(rate, 1 / self.dt), self.dt, "Recording", out)
        if self.steps / self.record_every > MAX_RECORDS:
            self.record_every = math.ceil(self.steps / MAX_RECORDS)
            out.warn(f"Recording at {1 / (self.record_every * self.dt):.6g} Hz to keep at most {MAX_RECORDS} samples.")
        self.ctx = Ctx(c.get("control") or {}, m, self.d, self.actuators, self.sensors,
                       {"dt": self.dt, "control_dt": self.control_every * self.dt, "duration": self.duration, "seed": self.seed})
        self.truth = self.ctx.truth if self.ctx.cfg.get("state") == "truth" else NoTruth()
        if self.truth is self.ctx.truth:
            out.assume("The controller uses the true state, not sensors: perfect state estimation.")
        self.controller, self.user = load_controller(c, self.ctx, code)

    def start(self):
        m, d = self.m, self.d
        mujoco.mj_resetData(m, d)
        init = self.c.get("initial") or {}
        js = joints_of(m, d)
        for name, q in (init.get("joints") or {}).items():
            if name not in js:
                raise ValueError(f"initial position: the model has no hinge or slide joint {name!r}")
            d.qpos[js[name].qpos] = q
        for name, pose in (init.get("bodies") or {}).items():
            a = free_address(m, name)
            if pose.get("pos"):
                d.qpos[a:a + 3] = pose["pos"]
            if pose.get("rpy"):
                d.qpos[a + 3:a + 7] = rpy_to_quat(pose["rpy"])
        mujoco.mj_forward(m, d)
        deep = min((float(d.contact[i].dist) for i in range(d.ncon)), default=0.0)
        if deep < -1e-3:
            self.out.warn(f"Shapes overlap by {-deep * 1000:.3g} mm at the start; the contact pushes them apart.")

    def check(self, t):
        w = self.d.warning
        for name, what in WARNINGS.items():
            if w[getattr(mujoco.mjtWarning, name)].number:
                raise ValueError(f"the simulation became unstable at t = {t:.6g} s: {what} is not finite or is huge. Try a smaller time step; check masses, inertias and gains.")
        if self.m.nv and not np.abs(self.d.qvel).max() < MAX_SPEED:
            i = int(np.abs(self.d.qvel).argmax())
            who = self.m.joint(int(self.m.dof_jntid[i])).name or self.m.body(int(self.m.dof_bodyid[i])).name
            raise ValueError(f"the simulation became unstable at t = {t:.6g} s: {who!r} reached {abs(float(self.d.qvel[i])):.3g} rad/s or m/s. Try a smaller time step; check masses, inertias and gains.")

    def run(self):
        m, d, dt, n, out = self.m, self.d, self.dt, self.steps, self.out
        sensors, acts, drive = self.sensor_list, list(self.actuators.values()), self.drive
        cm, ce, re_ = self.controller, self.control_every, self.record_every
        obs = {s.name: None for s, _ in sensors}
        obs["truth"] = self.truth
        records = (n - 1) // re_ + 2
        self.rec = rec = Recorder(self, records)
        scene = self.scene = Scene(m, self.sensors, records, out.warn)
        peak_speed = np.zeros(m.nv)
        sd = d.sensordata
        slots = [int(m.sensor(f"crimson:joint-{k}:{j}").adr[0]) for j in self.reaction for k in ("force", "torque")]
        pick = np.array([[a, a + 1, a + 2] for a in slots], dtype=int).reshape(-1, 2, 3)
        peak_r = np.zeros((len(pick), 3))  # force, bending moment, moment about the axis
        self.peak_contact = 0.0
        # Where the energy goes. RK4 takes several forces per step and rotors push on
        # bodies, not joints, so the sums below would not mean anything there.
        self.audit = m.nv and not (self.rk4 or drive.rotors or drive.air or m.ngravcomp or m.ntendon or m.opt.density or m.opt.viscosity)
        self.lost = np.zeros(3)  # J in viscous friction, in dry friction of joints, in contacts and joint limits
        self.contacts_seen = False
        frame = 0
        wall = shown = time.perf_counter()
        for k in range(n + 1):
            t, last = k * dt, k == n
            mujoco.mj_step1(m, d)
            d.time = t  # no build-up of rounding
            for s, every in sensors:
                if k % every == 0:
                    s.sample(t)
                    obs[s.name] = s.value
            if k % ce == 0 and not last:
                self.ctx.now = t
                cmds = guard(self.user, lambda: cm.update(t, obs))
                if cmds is not None:
                    self.command(cmds)
                for s, _ in sensors:
                    s.new = False
            due = k % re_ == 0 or last
            if due:
                rec.state(t)
                if scene.due(frame, last):
                    scene.pose(t, d, rec.q[-1])
            drive.before(d, last)
            v0 = d.qvel.copy()
            if last:  # forces at the final instant, without moving on
                mujoco.mj_forward(m, d)
            elif self.rk4:
                mujoco.mj_step(m, d)
            else:
                mujoco.mj_step2(m, d)
            if not last:
                drive.after(d)
                if self.audit:
                    v = (v0 + d.qvel) / 2
                    dry = -float(d.efc_force[d.ne:d.ne + d.nf] @ v[d.efc_id[d.ne:d.ne + d.nf]]) if d.nf else 0.0
                    self.lost += (float((drive.base * d.qvel) @ v), dry, -float(d.qfrc_constraint @ v) - dry)
            if d.ncon:
                self.contacts_seen = True
            if len(pick):
                r = sd[pick]
                np.maximum(peak_r[:, 0], np.sqrt((r[:, 0] ** 2).sum(1)), out=peak_r[:, 0])
                np.maximum(peak_r[:, 1], np.hypot(r[:, 1, 0], r[:, 1, 1]), out=peak_r[:, 1])
                np.maximum(peak_r[:, 2], np.abs(r[:, 1, 2]), out=peak_r[:, 2])
            np.maximum(peak_speed, np.abs(d.qvel), out=peak_speed)
            if due:
                rows = contact_rows(m, d)
                if len(rows):
                    self.peak_contact = max(self.peak_contact, float(np.linalg.norm(rows[:, 3:], axis=1).max()))
                rec.forces(rows)
                if scene.due(frame, last):
                    scene.contact(rows)
                frame += 1
            if k % 16 == 0 or last:
                self.check(t)
                now = time.perf_counter()
                if now - shown > 0.3:
                    shown = now
                    print(f"@@progress {0.95 * k / n:.4f} t = {t:.5g} of {self.duration:.6g} s", flush=True)
                    print("@@sample " + json.dumps({"t": round(t, 6), "v": self.live()}), flush=True)
        self.wall = time.perf_counter() - wall
        self.peak_speed, self.peak_r = peak_speed, peak_r

    def command(self, cmds):
        if not isinstance(cmds, dict):
            raise ValueError(f"the controller must return a dictionary of commands, not {type(cmds).__name__}")
        for name, v in cmds.items():
            a = self.actuators.get(name)
            if a is None:
                raise ValueError(f"the controller commands {name!r}, which is not an actuator of the experiment")
            a.set(v)

    def live(self):
        v = {}
        for j in list(self.joints.values())[:12]:
            v["joint." + j.name] = num(self.d.qpos[j.qpos])
        for a in list(self.actuators.values())[:12]:
            if a.type == "dc-motor":
                v["current." + a.name] = num(a.current)
                if a.th:
                    v["temperature." + a.name] = num(a.temp)
            elif a.type == "rotor":
                v["speed." + a.name] = num(a.speed)
            else:
                v["torque." + a.name] = num(a.torque)
        for name, b in self.rec.free[:3]:
            for i, c in enumerate("xyz"):
                v[f"{name}.{c}"] = num(self.d.xpos[b][i])
        return v


def num(v):
    return float(f"{float(v):.6g}")


class Recorder:
    """The numbers behind the plots and the CSV, at the record rate."""

    def __init__(self, sim, records):
        self.s = sim
        m = sim.m
        self.free = [(m.body(int(m.jnt_bodyid[i])).name, int(m.jnt_bodyid[i])) for i in range(m.njnt) if m.jnt_type[i] == FREE]
        self.t, self.q, self.v, self.energy, self.act, self.sense, self.free_pos, self.free_quat = [], [], [], [], [], [], [], []
        self.ids = [b for _, b in self.free]
        self.contact = []

    def state(self, t):
        d, s = self.s.d, self.s
        self.t.append(t)
        self.q.append(d.qpos.copy())
        self.v.append(d.qvel.copy())
        self.energy.append(d.energy.copy())
        if self.ids:
            self.free_pos.append(d.xpos[self.ids].copy())
            self.free_quat.append(d.xquat[self.ids].copy())
        row = []
        for x in s.sensors.values():
            row.extend(x.flat(x.value))
            row.extend(x.flat(x.true) if hasattr(x, "true") else x.flat(x.truth))
        self.sense.append(row)
        nan = math.nan
        self.inner = [(getattr(a, "current", nan), nan if getattr(a, "temp", None) is None else a.temp, getattr(a, "speed", nan)) for a in s.actuators.values()]

    def forces(self, rows):
        """The same row's forces, known only after the accelerations."""
        nan = math.nan
        self.act.append([(nan if a.command is None else a.command, nan if a.asked is None else a.asked, a.torque, *inner,
                          getattr(a, "thrust", nan), getattr(a, "volts", nan)) for a, inner in zip(self.s.actuators.values(), self.inner)])
        self.contact.append(float(np.linalg.norm(rows[:, 3:], axis=1).max()) if len(rows) else 0.0)


def rms(a):
    a = np.asarray(a, dtype=float)
    return float(np.sqrt(np.mean(a * a))) if a.size else 0.0


def crossings(t, q):
    """Period from upward crossings of the middle of the range, interpolated."""
    mid = (q.max() + q.min()) / 2
    x = q - mid
    i = np.nonzero((x[:-1] < 0) & (x[1:] >= 0))[0]
    if len(i) < 2 or np.ptp(q) < 1e-9:
        return None
    at = t[i] - x[i] * (t[i + 1] - t[i]) / (x[i + 1] - x[i])
    return float((at[-1] - at[0]) / (len(at) - 1))


def report(sim, c, out):
    s, rec, names = sim, sim.rec, Names()
    t = np.array(rec.t)
    T = axis("Time", "s")
    q, v, E = np.array(rec.q), np.array(rec.v), np.array(rec.energy)
    cols, data = ["time [s]"], [t]

    def column(name, unit, a):
        cols.append(f"{name} [{unit}]" if unit else name)
        data.append(a)

    def plot(title, label, unit, series, **kw):
        if series:
            out.plot(title, T, axis(label, unit), series, **kw)

    out.metric("simulated_time", s.steps * s.dt, "s", "length of the simulation")
    out.metric("time_steps", s.steps, "", "time steps taken")
    out.metric("wall_time", s.wall, "s", "time the computation took")
    out.metric("real_time_factor", s.steps * s.dt / s.wall, "", "simulated time over computing time")

    scene = s.scene.view(s.d, c.get("bodies") or {}, *effort(s, rec), s.ctx)
    out.r["views"].append(scene)

    # Joints.
    for unit, per, label in (("rad", "rad/s", "Angle"), ("m", "m/s", "Position")):
        js = [j for j in s.joints.values() if j.unit == unit]
        plot("Joint positions" if unit == "rad" else "Slide positions", label, unit, [line(j.name, t, q[:, j.qpos]) for j in js[:20]])
        plot("Joint speeds" if unit == "rad" else "Slide speeds", "Speed", per, [line(j.name, t, v[:, j.dof]) for j in js[:20]])
        for j in js:
            k = names(j.name)
            a = q[:, j.qpos]
            column(j.name, unit, a)
            column(j.name + " speed", per, v[:, j.dof])
            out.metric(f"final_{k}_position", a[-1], unit, f"position of {j.name} at the end")
            out.metric(f"final_{k}_speed", v[-1, j.dof], per, f"speed of {j.name} at the end")
            out.metric(f"min_{k}_position", a.min(), unit, f"lowest recorded position of {j.name}")
            out.metric(f"max_{k}_position", a.max(), unit, f"highest recorded position of {j.name}")
            out.metric(f"peak_{k}_speed", s.peak_speed[j.dof], per, f"highest speed of {j.name}")
            p = crossings(t, a) if (c.get("control") or {}).get("type", "none") == "none" else None
            if p:
                out.metric(f"{k}_period", p, "s", f"mean period of the motion of {j.name}")
    for name, r in zip(s.reaction, s.peak_r):
        k = names(name)
        out.metric(f"peak_{k}_force", r[0], "N", f"highest force carried by joint {name}")
        out.metric(f"peak_{k}_moment", r[1], "N*m", f"highest bending moment carried by joint {name}, about axes across its own")
        out.metric(f"peak_{k}_axis_torque", r[2], "N*m", f"highest torque about the axis of joint {name}, drive and friction together" if s.joints[name].type == "hinge" else f"highest moment about the axis of slide {name}")

    # Free bodies.
    if rec.free:
        P, Q = np.array(rec.free_pos), np.array(rec.free_quat)
        show = []
        for i, (name, b) in enumerate(rec.free):
            k, p = names(name), P[:, i]
            for a, axis_name in enumerate("xyz"):
                column(f"{name} {axis_name}", "m", p[:, a])
                out.metric(f"final_{k}_{axis_name}", p[-1, a], "m", f"{axis_name} of {name} at the end")
                if i < 6:
                    show.append(line(f"{name} {axis_name}", t, p[:, a]))
            w, x, y, z = Q[:, i].T
            for label, a in (("roll", np.arctan2(2 * (w * x + y * z), 1 - 2 * (x * x + y * y))), ("pitch", np.arcsin(np.clip(2 * (w * y - z * x), -1, 1))),
                             ("yaw", np.unwrap(np.arctan2(2 * (w * z + x * y), 1 - 2 * (y * y + z * z))))):
                column(f"{name} {label}", "rad", a)
                out.metric(f"final_{k}_{label}", a[-1], "rad", f"{label} of {name} at the end" + (", with full turns counted" if label == "yaw" else ""))
            out.metric(f"max_{k}_height", p[:, 2].max(), "m", f"highest recorded z of {name}")
            dof = int(s.m.body_dofadr[b])
            out.metric(f"final_{k}_speed", float(np.linalg.norm(v[-1, dof:dof + 3])), "m/s", f"speed of {name} at the end")
            out.metric(f"final_{k}_yaw_rate", v[-1, dof + 5], "rad/s", f"rate of turn of {name} about its own z axis at the end")
            out.metric(f"final_{k}_vertical_acceleration", s.d.qacc[dof + 2], "m/s^2", f"upward acceleration of {name} at the end")
            out.metric(f"final_{k}_yaw_acceleration", s.d.qacc[dof + 5], "rad/s^2", f"angular acceleration of {name} about its own z axis at the end")
            if s.drive.air and b in s.drive.air.peak:
                out.metric(f"peak_{k}_air_drag", s.drive.air.peak[b], "N", f"highest air drag on {name}")
        plot("Body positions", "Position", "m", show)

    actuators(s, rec, t, names, plot, column, out)
    sensors(s, rec, t, names, plot, column, out)

    # Energy and contacts.
    total = E.sum(1)
    column("potential energy", "J", E[:, 0])
    column("kinetic energy", "J", E[:, 1])
    plot("Mechanical energy", "Energy", "J", [line("potential", t, E[:, 0]), line("kinetic", t, E[:, 1]), line("total", t, total)])
    out.metric("mechanical_energy_change", total[-1] - total[0], "J", "potential plus kinetic energy, end minus start")
    if s.audit:
        lost = s.lost * s.dt
        given = sum(a.work for a in s.actuators.values())
        out.metric("joint_friction_loss", lost[0] + lost[1], "J", "energy lost in viscous and dry friction of the joints")
        out.metric("contact_loss", lost[2], "J", "energy lost in contacts and at joint limits")
        missing = total[-1] - total[0] + lost.sum() - given
        most = float(E[:, 1].max())
        if abs(missing) > 0.02 * most and abs(missing) > 1e-6:
            out.warn(f"The time steps {'added' if missing > 0 else 'lost'} {abs(missing):.3g} J that nothing in the model accounts for, {100 * abs(missing) / most:.2g} % of the largest kinetic energy. Use a smaller time step, or the RK4 integrator for motion without contacts.")
        out.metric("energy_error", total[-1] - total[0] + lost.sum() - given, "J", "what the energy balance misses: change of mechanical energy plus losses, minus the work of the actuators; an error of the time steps")
    if rec.free and not s.drive.air:
        out.assume("No air drag on the bodies.")
    if s.contacts_seen:
        column("largest contact force", "N", np.array(rec.contact))
        plot("Largest contact force", "Force", "N", [line("at one contact point", t, rec.contact)])
        out.metric("peak_contact_force", s.peak_contact, "N", "highest force at one contact point, at the recorded times")
        out.assume("Contacts are MuJoCo's soft contacts: bodies sink in slightly and creep slowly where real dry friction would hold still.")

    groups = {}
    for name, g in s.ctx._log.items():
        groups.setdefault((g["group"], g["unit"]), []).append(line(name, g["t"], g["v"]))
        column(name, g["unit"], np.interp(t, g["t"], g["v"]))
    for (group, unit), lines in groups.items():
        plot(group, "Value", unit, lines)
    if hasattr(s.controller, "finish"):
        guard(s.user, lambda: s.controller.finish(out))
    for a in s.ctx.assumptions:
        out.assume(a)
    for w in s.ctx.warnings:
        out.warn(w)
    write_csv("telemetry.csv", cols, data)


def effort(s, rec):
    """Largest torque of each driven joint and its course in the scene frames."""
    most, force = {}, {}
    keep = [i for i in range(len(rec.t)) if s.scene.due(i, i == len(rec.t) - 1)]
    for i, a in enumerate(s.actuators.values()):
        if a.joint:
            most[a.joint] = most.get(a.joint, 0) + a.effort
            force[a.joint] = force.get(a.joint, 0) + np.array([rec.act[k][i][2] for k in keep])
    return most, force


def actuators(s, rec, t, names, plot, column, out):
    if not s.actuators:
        return
    A = np.array(rec.act, dtype=float)  # time, actuator, (command, asked, torque, current, temp, speed, thrust, volts)
    acts = list(s.actuators.values())
    for unit, label in (("V", "Voltage"), ("N*m", "Torque"), ("N", "Force"), ("rad/s", "Rotor speed")):
        lines = []
        for i, a in enumerate(acts):
            if a.unit == unit:
                lines.append(line(a.name, t, A[:, i, 0]))
                if not np.array_equal(A[:, i, 0], A[:, i, 1], equal_nan=True):
                    lines.append(line(a.name + " asked for", t, A[:, i, 1], "dashed"))
        plot(f"Commands ({unit})", label, unit, lines)
    series = {"torque": [], "force": [], "current": [], "temp": [], "speed": [], "thrust": []}
    span = s.steps * s.dt
    for i, a in enumerate(acts):
        k = names(a.name)
        column(a.name + " command", a.unit, A[:, i, 0])
        slide = a.joint and s.joints[a.joint].type == "slide"
        out.metric(f"{k}_at_limit", a.clipped / max(1, (s.steps - 1) // s.control_every + 1), "", f"share of control steps at which the command of {a.name} was clipped")
        if a.type == "rotor":
            column(a.name + " speed", "rad/s", A[:, i, 5])
            column(a.name + " thrust", "N", A[:, i, 6])
            series["speed"].append(line(a.name, t, A[:, i, 5]))
            series["thrust"].append(line(a.name, t, A[:, i, 6]))
            out.metric(f"final_{k}_rotor_speed", a.speed, "rad/s", f"speed of {a.name} at the end")
            out.metric(f"peak_{k}_rotor_speed", a.peak_speed, "rad/s", f"highest speed of {a.name}")
            out.metric(f"peak_{k}_thrust", a.peak_thrust, "N", f"highest thrust of {a.name}")
            continue
        unit = "N" if slide else "N*m"
        word = "force" if slide else "torque"
        column(f"{a.name} {word}", unit, A[:, i, 2])
        series["force" if slide else "torque"].append(line(a.name, t, A[:, i, 2]))
        # "_drive_" because a joint's own metrics may share the name.
        out.metric(f"peak_{k}_drive_{word}", np.abs(A[:, i, 2]).max(), unit, f"highest recorded {word} of {a.name} at the joint")
        out.metric(f"rms_{k}_drive_{word}", rms(A[:, i, 2]), unit, f"RMS {word} of {a.name} at the joint")
        out.metric(f"{k}_mechanical_energy", a.work, "J", f"work that {a.name} did on the joint")
        if a.type != "dc-motor":
            continue
        column(a.name + " current", "A", A[:, i, 3])
        column(a.name + " voltage", "V", A[:, i, 7])
        series["current"].append(line(a.name, t, A[:, i, 3]))
        out.metric(f"peak_{k}_current", a.peak_current, "A", f"highest current of {a.name}")
        out.metric(f"final_{k}_current", a.current, "A", f"current of {a.name} at the end")
        out.metric(f"rms_{k}_current", math.sqrt(a.sum_i2 / span), "A", f"RMS current of {a.name}")
        out.metric(f"{k}_electrical_energy", a.electrical, "J", f"energy that {a.name} drew from the supply")
        out.metric(f"{k}_heat", a.heat, "J", f"winding loss of {a.name}")
        if a.th:
            column(a.name + " temperature", "degC", A[:, i, 4])
            series["temp"].append(line(a.name, t, A[:, i, 4]))
            out.metric(f"peak_{k}_temperature", a.peak_temp, "degC", f"highest winding temperature of {a.name}")
            out.metric(f"final_{k}_temperature", a.temp, "degC", f"winding temperature of {a.name} at the end")
            if a.th["max"] and a.peak_temp > a.th["max"]:
                out.warn(f"Motor {a.name} reached {a.peak_temp:.1f} degC, above its limit of {a.th['max']:g} degC. Nothing switches it off in the simulation.")
        if a.limited:
            out.metric(f"{k}_at_current_limit", a.limited / s.steps, "", f"share of the time {a.name} was at its current limit")
        if a.over:
            out.warn(f"Motor {a.name}: the back-EMF exceeded the supply voltage for {a.over * s.dt:.3g} s, so the current limit could not be held.")
        if a.eff < 1:
            out.metric(f"{k}_gear_loss", a.gear_loss, "J", f"energy lost in the gear of {a.name}")
    if any(a.type == "dc-motor" and a.eff < 1 for a in acts):
        out.assume("Gears: the same efficiency at every load and speed, whether the motor drives the load or the load the motor. At standstill the motor carries the gear's loss too; a real gear can hold a load with less current, down to the efficiency squared times as much.")
    if any(a.type == "dc-motor" for a in acts):
        out.assume("Motors: constant torque constant, equal to the back-EMF constant; no cogging, magnetic saturation, iron loss or PWM ripple; an ideal supply that also takes current back.")
    if any(a.type == "rotor" for a in acts):
        out.assume("Rotors: static thrust and torque proportional to speed squared; no inflow, ground effect, blade flapping, rotor drag in forward flight, nor the blades' own angular momentum.")
    plot("Actuator torques", "Torque at the joint", "N*m", series["torque"])
    plot("Actuator forces", "Force", "N", series["force"])
    plot("Motor currents", "Current", "A", series["current"])
    plot("Winding temperatures", "Temperature", "degC", series["temp"])
    plot("Rotor speeds", "Speed", "rad/s", series["speed"])
    plot("Rotor thrust", "Thrust", "N", series["thrust"])


TITLES = {"encoder rad": ("Encoders", "Angle"), "encoder m": ("Linear encoders", "Position"), "gyro": ("Gyroscope", "Rate"), "accel": ("Accelerometer", "Specific force"),
          "force": ("Measured force", "Force"), "moment": ("Measured torque", "Torque"), "gps": ("GPS", "Position"), "altitude": ("Barometer", "Altitude"), "range": ("Nearest range", "Range")}


def sensors(s, rec, t, names, plot, column, out):
    if not s.sensors:
        return
    R, a, groups = np.array(rec.sense, dtype=float), 0, {}
    for x in s.sensors.values():
        n = len(x.channels)
        for i, (name, unit, group) in enumerate(x.channels):
            read, true = R[:, a + i], R[:, a + n + i]
            column("sensor " + name, unit, read)
            groups.setdefault((group, unit), []).extend([line(name, t, read), line(name + " (true)", t, true, "dashed")])
        a += 2 * n
        k = names(x.name)
        e = np.sqrt(x.sq / x.n) if x.n else None
        if e is None:
            continue
        if x.type in ("imu", "force-torque"):
            two = (("gyro", "rad/s"), ("accel", "m/s^2")) if x.type == "imu" else (("force", "N"), ("torque", "N*m"))
            for i, (part, unit) in enumerate(two):
                out.metric(f"{k}_{part}_rms_error", rms(e[3 * i:3 * i + 3]), unit, f"RMS error of one axis of {x.name}")
        else:
            out.metric(f"{k}_rms_error", rms(e), x.channels[0][1], f"RMS error of {x.name} against the true value, per " + ("axis" if x.type == "gps" else "reading"))
    for (group, unit), lines in groups.items():
        title, label = TITLES[group]
        plot(title, label, unit, lines)
    for x in s.sensors.values():
        if x.type == "lidar" and x.value is not None:
            good = np.isfinite(x.value)
            out.plot(f"Last scan of {x.name}", axis("Forward", "m"), axis("Left", "m"),
                     [line("hits", (x.value * np.cos(x.angles))[good], (x.value * np.sin(x.angles))[good], "points")], equal=True)


def run(p, out):
    with open(p["compiled"], encoding="utf-8") as f:
        c = json.load(f)
    for a in c.get("assumptions") or []:
        out.assume(a)
    for w in c.get("warnings") or []:
        out.warn(w)
    sim = Sim(c, out, p["code"] is True)
    print(f"MuJoCo {mujoco.__version__}: bodies: {sim.m.nbody - 1}, {sim.m.nv} degrees of freedom, {sim.steps} steps of {sim.dt:g} s", flush=True)
    sim.run()
    print("@@progress 0.96 writing the results", flush=True)
    report(sim, c, out)


if __name__ == "__main__":
    main(run)
