"""What a controller sees of the simulation. README.md states the interface."""
import math

import mujoco
import numpy as np

OBJ_XBODY = mujoco.mjtObj.mjOBJ_XBODY


# Plain numbers: NumPy integers do not compare equal to MuJoCo's enums.
FREE, HINGE, SLIDE = (int(k) for k in (mujoco.mjtJoint.mjJNT_FREE, mujoco.mjtJoint.mjJNT_HINGE, mujoco.mjtJoint.mjJNT_SLIDE))


def rpy_to_quat(rpy):
    """w, x, y, z of roll, pitch, yaw about fixed x, y, z axes (as in URDF)."""
    cr, sr = math.cos(rpy[0] / 2), math.sin(rpy[0] / 2)
    cp, sp = math.cos(rpy[1] / 2), math.sin(rpy[1] / 2)
    cy, sy = math.cos(rpy[2] / 2), math.sin(rpy[2] / 2)
    return np.array([cr * cp * cy + sr * sp * sy, sr * cp * cy - cr * sp * sy,
                     cr * sp * cy + sr * cp * sy, cr * cp * sy - sr * sp * cy])


def quat_to_mat(q):
    """Rotation matrix, body to world."""
    w, x, y, z = (float(c) for c in q)
    n = w * w + x * x + y * y + z * z
    s = 2 / n if n else 0
    return np.array([[1 - s * (y * y + z * z), s * (x * y - w * z), s * (x * z + w * y)],
                     [s * (x * y + w * z), 1 - s * (x * x + z * z), s * (y * z - w * x)],
                     [s * (x * z - w * y), s * (y * z + w * x), 1 - s * (x * x + y * y)]])


def quat_to_rpy(q):
    """Roll, pitch, yaw of a quaternion."""
    r = quat_to_mat(q)
    return np.array([math.atan2(r[2, 1], r[2, 2]), math.asin(max(-1.0, min(1.0, -r[2, 0]))), math.atan2(r[1, 0], r[0, 0])])


def wrap(a):
    """An angle in (-pi, pi]."""
    return math.pi - (math.pi - a) % (2 * math.pi)


def find(model, kind, name, what):
    i = mujoco.mj_name2id(model, kind, str(name))
    if i < 0:
        raise ValueError(f"the model has no {what} {name!r}")
    return i


class Joint:
    """A hinge or slide joint."""

    def __init__(self, model, data, i):
        self.id = i
        self.name = model.joint(i).name
        self.type = "hinge" if model.jnt_type[i] == HINGE else "slide"
        self.body = model.body(int(model.jnt_bodyid[i])).name
        self.qpos, self.dof = int(model.jnt_qposadr[i]), int(model.jnt_dofadr[i])
        self.range = tuple(float(v) for v in model.jnt_range[i]) if model.jnt_limited[i] else None
        self.initial = float(data.qpos[self.qpos])

    @property
    def unit(self):
        return "rad" if self.type == "hinge" else "m"


class Truth:
    """The true state at the time of the call."""

    def __init__(self, model, data, joints):
        self._m, self._d, self._j = model, data, joints
        self._ids = {}

    def _body(self, name):
        i = self._ids.get(name)
        if i is None:
            i = self._ids[name] = find(self._m, mujoco.mjtObj.mjOBJ_BODY, name, "body")
        return i

    def _joint(self, name):
        if name not in self._j:
            raise ValueError(f"the model has no hinge or slide joint {name!r}")
        return self._j[name]

    def q(self, joint):
        return float(self._d.qpos[self._joint(joint).qpos])

    def qd(self, joint):
        return float(self._d.qvel[self._joint(joint).dof])

    def pos(self, body):
        return self._d.xpos[self._body(body)].copy()

    def quat(self, body):
        return self._d.xquat[self._body(body)].copy()

    def mat(self, body):
        return self._d.xmat[self._body(body)].reshape(3, 3).copy()

    def com(self, body):
        return self._d.xipos[self._body(body)].copy()

    def _velocity(self, body, local):
        v = np.zeros(6)
        mujoco.mj_objectVelocity(self._m, self._d, OBJ_XBODY, self._body(body), v, local)
        return v

    def vel(self, body):
        return self._velocity(body, 0)[3:]

    def omega(self, body):
        return self._velocity(body, 1)[:3]


class NoTruth:
    """Stands in for the truth when the experiment did not ask for it."""

    def __getattr__(self, name):
        raise ValueError('the controller reads the true state; that needs "state": "truth" in the experiment\'s control, or sensors instead')


class Ctx:
    """Passed to Controller(ctx)."""

    def __init__(self, cfg, model, data, actuators, sensors, sim):
        self.cfg = cfg
        self.dt, self.control_dt, self.duration = sim["dt"], sim["control_dt"], sim["duration"]
        self.seed = sim["seed"]
        self.rng = np.random.default_rng([self.seed, 0])
        self.gravity = np.array(model.opt.gravity)
        self.actuators, self.sensors = actuators, sensors
        self.joints = joints_of(model, data)
        self.truth = Truth(model, data, self.joints)
        self.now = 0.0
        # Private copies: nothing a controller does to them reaches the simulation.
        import copy
        self.model = copy.copy(model)
        self.model.opt.disableflags |= int(mujoco.mjtDisableBit.mjDSBL_CONTACT)
        self.data = mujoco.MjData(self.model)
        self.data.qpos[:] = data.qpos
        mujoco.mj_forward(self.model, self.data)
        self._q0 = np.array(data.qpos)
        self._markers, self._paths, self._log = [], [], {}
        self.assumptions, self.warnings = [], []

    # What the 3-D view and the plots show.

    def markers(self, name, pos, radius=0.03, rgba=(0.2, 0.7, 0.3, 0.8)):
        if len(self._markers) < 500:
            self._markers.append({"name": str(name), "pos": vector(pos, 3), "radius": float(radius), "rgba": vector(rgba, 4)})

    def path(self, name, points, rgba=(0.5, 0.5, 0.5, 1)):
        p = np.asarray(points, dtype=float).reshape(-1, 3)
        if len(p) > 2000:
            p = p[np.linspace(0, len(p) - 1, 2000).astype(int)]
        if len(self._paths) < 100:
            self._paths.append({"name": str(name), "points": vector(p, p.size), "rgba": vector(rgba, 4)})

    def log(self, name, value, unit="", group=""):
        s = self._log.get(name)
        if s is None:
            if len(self._log) >= 200:
                raise ValueError("the controller logs more than 200 signals")
            s = self._log[name] = {"unit": unit, "group": group or "Controller signals", "t": [], "v": []}
        s["t"].append(self.now)
        s["v"].append(float(value))

    def assume(self, text):
        if text not in self.assumptions:
            self.assumptions.append(str(text))

    def warn(self, text):
        if text not in self.warnings and len(self.warnings) < 100:
            self.warnings.append(str(text))

    # Lookups.

    def encoder_of(self, joint):
        return next((s.name for s in self.sensors.values() if s.type == "encoder" and s.joint == joint), None)

    def actuator_of(self, joint):
        return next((a.name for a in self.actuators.values() if a.joint == joint), None)

    def _joint(self, name):
        if name not in self.joints:
            raise ValueError(f"the model has no hinge or slide joint {name!r}")
        return self.joints[name]

    # Dynamics on the scratch copy.

    def set_state(self, q, qd=None, bodies=None):
        d = self.data
        d.qpos[:] = self._q0
        d.qvel[:] = 0
        for name, v in q.items():
            d.qpos[self._joint(name).qpos] = v
        for name, v in (qd or {}).items():
            d.qvel[self._joint(name).dof] = v
        for name, (pos, quat) in (bodies or {}).items():
            a = free_address(self.model, name)
            d.qpos[a:a + 3] = pos
            d.qpos[a + 3:a + 7] = quat
        mujoco.mj_fwdPosition(self.model, d)
        mujoco.mj_fwdVelocity(self.model, d)

    def inverse_dynamics(self, q, qd, qdd):
        self.set_state(q, qd)
        m, d = self.model, self.data
        acc, out = np.zeros(m.nv), np.zeros(m.nv)
        for name, v in qdd.items():
            acc[self._joint(name).dof] = v
        mujoco.mj_mulM(m, d, out, acc)
        out += d.qfrc_bias - d.qfrc_passive
        return {name: float(out[j.dof]) for name, j in self.joints.items()}

    def jacobian(self, body, point=None):
        m, d = self.model, self.data
        b = find(m, mujoco.mjtObj.mjOBJ_BODY, body, "body")
        jp, jr = np.zeros((3, m.nv)), np.zeros((3, m.nv))
        mujoco.mj_jac(m, d, jp, jr, np.array(d.xpos[b] if point is None else point, dtype=float), b)
        return jp, jr

    def _subtree(self, body):
        m = self.model
        root = find(m, mujoco.mjtObj.mjOBJ_BODY, body, "body")
        inside = {root}
        for i in range(root + 1, m.nbody):
            if int(m.body_parentid[i]) in inside:
                inside.add(i)
        return root, sorted(inside)

    def body_mass(self, body):
        return float(sum(self.model.body_mass[i] for i in self._subtree(body)[1]))

    def inertia(self, body):
        m, d = self.model, self.data
        root, ids = self._subtree(body)
        mass = sum(m.body_mass[i] for i in ids)
        if mass <= 0:
            raise ValueError(f"body {body!r} has no mass")
        com = sum(m.body_mass[i] * d.xipos[i] for i in ids) / mass
        total = np.zeros((3, 3))
        for i in ids:
            r = d.ximat[i].reshape(3, 3)
            s = d.xipos[i] - com
            total += r @ np.diag(m.body_inertia[i]) @ r.T + m.body_mass[i] * (s @ s * np.eye(3) - np.outer(s, s))
        r = d.xmat[root].reshape(3, 3)
        return r.T @ (com - d.xpos[root]), r.T @ total @ r


def vector(v, n):
    a = np.asarray(v, dtype=float).ravel()
    if a.size != n or not np.isfinite(a).all():
        raise ValueError(f"expected {n} finite numbers, got {v!r}"[:200])
    return np.round(a, 6).tolist()


def joints_of(model, data):
    return {j.name: j for j in (Joint(model, data, i) for i in range(model.njnt) if model.jnt_type[i] in (HINGE, SLIDE))}


def free_address(model, body):
    """Where the 7 numbers of a free body's pose start in qpos."""
    b = find(model, mujoco.mjtObj.mjOBJ_BODY, body, "body")
    j = int(model.body_jntadr[b])
    if j < 0 or model.jnt_type[j] != FREE:
        raise ValueError(f"body {body!r} is not free to move, so its pose cannot be set")
    return int(model.jnt_qposadr[j])
