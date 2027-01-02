"""Actuator models. Each works in three parts per time step:

  before(w)      forces to apply over the step, from the joint speed w at its start
  after(w1)      the internal state at the end of the step, from both speeds

Within a step the joint speed is taken as the mean of both ends, and every
internal equation (current, temperature, rotor speed) is integrated exactly for
that constant speed, so a step much longer than L/R is still stable and right.
"""
import math

import mujoco
import numpy as np

UNITS = {"dc-motor": "V", "torque": "N*m", "rotor": "rad/s"}


def decay(dt, tau):
    """exp(-dt/tau), its mean over the step, and the mean of its square."""
    if tau <= 0:
        return 0.0, 0.0, 0.0
    x = dt / tau
    return math.exp(-x), -math.expm1(-x) / x, -math.expm1(-2 * x) / (2 * x)


class Actuator:
    """Common part: the command, its limits and the energy it took."""

    def __init__(self, cfg, dt):
        self.cfg, self.dt = cfg, dt
        self.name, self.type = cfg["name"], cfg["type"]
        self.joint, self.body = cfg.get("joint"), cfg.get("body")
        self.unit = UNITS[self.type]
        self.command = None        # applied, None when off
        self.asked = None          # before clipping
        self.clipped = 0           # control steps at the limit
        self.torque = 0.0          # mean over the last step, at the joint
        self.work = 0.0            # J delivered to the joint

    def set(self, value):
        """Take a command from the controller."""
        if value is None:
            self.command = self.asked = None
            return
        try:
            v = float(value)
        except (TypeError, ValueError):
            raise ValueError(f"the command for {self.name!r} is not a number: {value!r}"[:200]) from None
        if not math.isfinite(v):
            raise ValueError(f"the command for {self.name!r} is {v}")
        self.asked = v
        self.command = max(self.low, min(self.limit, v))
        self.clipped += v != self.command

    def damping(self):
        return 0.0


class Torque(Actuator):
    def __init__(self, cfg, dt):
        super().__init__(cfg, dt)
        self.limit = cfg["limit"]
        self.low = -self.limit
        self.effort = self.limit

    def command_for(self, torque, speed=0.0):
        return torque

    def before(self, w):
        self.w = w
        self.torque = self.command or 0.0
        return self.torque, 0.0

    def after(self, w):
        self.work += self.torque * (self.w + w) / 2 * self.dt


class Motor(Actuator):
    """Brushed DC motor (or a brushless one seen from its DC side) with a gear.

      L di/dt = v - R(T) i - kT G w        joint torque = f G kT i
      C dT/dt = R(T) i^2 - (T - Ta)/Rth    R(T) = R (1 + a (T - Tref))

    The gear loses the share 1 - eff of the power that goes through it: f = eff
    when the motor drives the load, 1/eff when the load drives the motor. f goes
    smoothly from one to the other while the load turns the motor backwards at
    up to BAND of the no-load speed; at standstill it is eff.

    Friction and rotor inertia are in the MuJoCo model of the joint.
    """

    BAND = 0.01

    def __init__(self, cfg, dt):
        super().__init__(cfg, dt)
        g = cfg.get
        self.R0, self.L, self.kt = cfg["resistance"], g("inductance", 0.0), cfg["torqueConstant"]
        self.gear = cfg["gear"]
        self.eff = g("efficiency") or 1.0
        self.limit = cfg["voltage"]
        self.low = -self.limit
        self.imax = g("currentLimit") or 0.0
        for k, v in (("resistance", self.R0), ("torque constant", self.kt), ("voltage", self.limit)):
            if not v > 0:
                raise ValueError(f"motor {self.name!r}: the {k} must be positive")
        if not self.gear:
            raise ValueError(f"motor {self.name!r}: the gear ratio must not be zero")
        self.kg = self.kt * self.gear      # V s/rad and, times eff, N m/A at the joint
        self.th = cfg.get("thermal")
        if self.th:
            self.th = {"copperTempco": 0.0, "referenceTemp": 20.0, "ambient": 0.0, "max": 0.0, **self.th}
        self.temp = self.th["ambient"] if self.th else None
        self.peak_temp = self.temp
        self.current = 0.0
        self.volts = 0.0                   # mean over the step, at the terminals
        self.peak_current = self.sum_i2 = 0.0
        self.electrical = self.heat = self.gear_loss = 0.0
        self.band = self.BAND * self.limit / abs(self.kg)
        self.limited = self.over = 0       # steps at the current limit, steps past it
        stall = self.limit / self.R0
        self.effort = abs(self.eff * self.kg) * (min(stall, self.imax) if self.imax else stall)

    def resistance(self):
        if not self.th:
            return self.R0
        r = self.R0 * (1 + self.th["copperTempco"] * (self.temp - self.th["referenceTemp"]))
        if r <= 0:
            raise ValueError(f"motor {self.name!r}: the winding resistance became zero or negative at {self.temp:.0f} degC; check the temperature data")
        return r

    def voltage_for(self, torque, speed=0.0):
        f, _ = self.gearing(torque / self.kg, speed)
        return self.R0 * torque / (f * self.kg) + self.kg * speed

    command_for = voltage_for

    def gearing(self, i, w):
        """The gear's factor on the torque, and the damping that it causes."""
        if self.eff == 1:
            return 1.0, 0.0
        x = -w * math.copysign(1.0, self.kg * i) / self.band if i else 0.0
        if x <= 0:
            return self.eff, 0.0
        if x >= 1:
            return 1 / self.eff, 0.0
        gap = 1 / self.eff - self.eff
        return self.eff + gap * x * x * (3 - 2 * x), abs(self.kg * i) * gap * 6 * x * (1 - x) / self.band

    def before(self, w):
        self.w = w
        self.R = self.resistance()
        self.e, self.m1, self.m2 = decay(self.dt, self.L / self.R)
        self.mode = "off"
        if self.command is None:
            self.current = self.mean = 0.0
            return 0.0, 0.0
        v, beyond = self.command, 0
        end = (v - self.kg * w) / self.R
        if self.e:
            end += (self.current - end) * self.e
        if self.imax and abs(end) > self.imax:
            # The drive lowers (or raises) its voltage so that the current ends at the limit.
            goal = math.copysign(self.imax, end)
            steady = (goal - self.current * self.e) / (1 - self.e)
            if abs(self.R * steady + self.kg * w) <= self.limit * (1 + 1e-9):
                self.mode, self.steady = "current", steady
                self.mean = steady + (self.current - steady) * self.m1
                return self.push(w, 0.0)
            # Back-EMF beyond the supply: no voltage within reach holds the limit.
            v = math.copysign(self.limit, -end)
            beyond = 1
        self.mode, self.v, self.beyond = "voltage", v, beyond
        steady = (v - self.kg * w) / self.R
        self.mean = steady + (self.current - steady) * self.m1
        return self.push(w, self.kg ** 2 / self.R * (1 - self.m1))

    def push(self, w, emf):
        """Torque over the step at the speed w, and how much it falls for each
        rad/s that the joint is faster at the end: half the slope, as the speed
        in the step is the mean of both ends."""
        f, rub = self.gearing(self.mean, w)
        self.first, self.slope = f * self.kg * self.mean, 0.5 * (f * emf + rub)
        return self.first, self.slope

    def after(self, w1):
        w, dt, i0 = (self.w + w1) / 2, self.dt, self.current
        if self.mode == "off":
            self.torque = self.volts = 0.0
            i2 = 0.0
        else:
            if self.mode == "voltage":
                self.volts = self.v
                self.over += self.beyond
                self.steady = (self.v - self.kg * w) / self.R
                self.mean = self.steady + (i0 - self.steady) * self.m1
            else:
                self.volts = self.R * self.steady + self.kg * w
                self.limited += 1
            s, d = self.steady, i0 - self.steady
            self.current = s + d * self.e
            i2 = s * s + 2 * s * d * self.m1 + d * d * self.m2
            self.torque = self.first - self.slope * (w1 - self.w)  # what was applied
            self.peak_current = max(self.peak_current, abs(self.current))
            self.electrical += self.volts * self.mean * dt
            shaft = self.kg * self.mean * w * dt
            self.work += self.torque * w * dt
            self.gear_loss += shaft - self.torque * w * dt
        self.sum_i2 += i2 * dt
        loss = self.R * i2
        self.heat += loss * dt
        if self.th:
            goal = self.th["ambient"] + self.th["resistance"] * loss
            self.temp = goal + (self.temp - goal) * math.exp(-dt / (self.th["resistance"] * self.th["capacitance"]))
            self.peak_temp = max(self.peak_temp, self.temp)


class Rotor(Actuator):
    """Propeller: thrust kT w^2 along the axis, reaction torque -spin kQ w^2
    about it, and a first-order lag of the speed behind the command."""

    def __init__(self, cfg, dt):
        super().__init__(cfg, dt)
        self.limit, self.low = cfg["maxSpeed"], 0.0
        self.kt, self.kq = cfg["thrustCoefficient"], cfg.get("torqueCoefficient", 0.0)
        self.spin = cfg.get("spin") or 1.0
        self.e, self.m1, self.m2 = decay(dt, cfg.get("timeConstant", 0.0))
        self.pos = np.array(cfg.get("pos") or [0, 0, 0], dtype=float)
        self.axis = np.array(cfg.get("axis") or [0, 0, 1], dtype=float)
        self.axis /= np.linalg.norm(self.axis)
        self.speed = self.thrust = self.peak_thrust = self.peak_speed = 0.0
        self.effort = self.kt * self.limit ** 2

    def attach(self, model):
        self.id = mujoco.mj_name2id(model, mujoco.mjtObj.mjOBJ_BODY, self.body)
        if self.id < 0:
            raise ValueError(f"rotor {self.name!r}: the model has no body {self.body!r}")
        # Force at pos = the same force at the centre of mass plus a torque.
        arm = np.cross(self.pos - model.body_ipos[self.id], self.axis)
        self.wrench = np.concatenate([self.kt * self.axis, self.kt * arm - self.spin * self.kq * self.axis])

    def apply(self, data):
        """Adds the mean force over the step to xfrc_applied."""
        goal = self.command or 0.0
        d = self.speed - goal
        w2 = goal * goal + 2 * goal * d * self.m1 + d * d * self.m2
        self.next = goal + d * self.e
        self.thrust = self.kt * w2
        self.peak_thrust = max(self.peak_thrust, self.thrust)
        r = data.xmat[self.id].reshape(3, 3)
        f = self.wrench * w2
        out = data.xfrc_applied[self.id]
        out[:3] += r @ f[:3]
        out[3:] += r @ f[3:]

    def advance(self):
        self.speed = self.next
        self.peak_speed = max(self.peak_speed, self.speed)


KINDS = {"dc-motor": Motor, "torque": Torque, "rotor": Rotor}


def build(cfgs, dt):
    out = {}
    for c in cfgs or []:
        if c["type"] not in KINDS:
            raise ValueError(f"actuator {c['name']!r}: unknown type {c['type']!r}")
        if c["name"] in out:
            raise ValueError(f"two actuators are named {c['name']!r}")
        out[c["name"]] = KINDS[c["type"]](c, dt)
    return out


class Air:
    """Quadratic drag of the bodies that the experiment names, in a steady wind
    that may start and end. Explicit in the speed: its rate rho C A u/m is far
    below 1/dt for anything that flies."""

    def __init__(self, cfg, model):
        self.wind = np.array(cfg["wind"], dtype=float)
        self.start, self.end = cfg.get("from", 0.0), cfg.get("until") or math.inf
        self.still = np.zeros(3)
        self.model, self.v = model, np.zeros(6)
        self.drag = []
        for d in cfg["drag"]:
            b = mujoco.mj_name2id(model, mujoco.mjtObj.mjOBJ_BODY, d["body"])
            if b < 0:
                raise ValueError(f"air: the model has no body {d['body']!r}")
            self.drag.append((b, cfg["density"] * d["coefficient"] * d["area"] / 2))
        self.peak = {b: 0.0 for b, _ in self.drag}
        self.force = {b: 0.0 for b, _ in self.drag}

    def apply(self, data):
        wind = self.wind if self.start - 1e-9 <= data.time < self.end - 1e-9 else self.still
        for b, k in self.drag:
            mujoco.mj_objectVelocity(self.model, data, mujoco.mjtObj.mjOBJ_BODY, b, self.v, 0)
            u = wind - self.v[3:]
            size = math.sqrt(float(u @ u))
            data.xfrc_applied[b, :3] += k * size * u
            self.force[b] = k * size * size
            self.peak[b] = max(self.peak[b], self.force[b])


class Drive:
    """Applies all actuators, and the air, to the simulation."""

    def __init__(self, actuators, model, joints, air=None):
        self.air = Air(air, model) if air else None
        self.rotors, self.joint = [], []
        self.model = model
        self.implicit = int(model.opt.integrator) != int(mujoco.mjtIntegrator.mjINT_RK4)
        self.base = np.array(model.dof_damping)
        self.extra = {}
        for a in actuators.values():
            if a.type == "rotor":
                a.attach(model)
                self.rotors.append(a)
            else:
                if a.joint not in joints:
                    raise ValueError(f"actuator {a.name!r}: the model has no hinge or slide joint {a.joint!r}")
                dof = joints[a.joint].dof
                self.joint.append((a, dof))
                self.extra[dof] = 0.0
                a.unit = UNITS[a.type] if a.type == "dc-motor" or joints[a.joint].type == "hinge" else "N"
        self.bodies = sorted({r.id for r in self.rotors} | ({b for b, _ in self.air.drag} if self.air else set()))

    def before(self, data, last=False):
        """Sets the forces for the coming step, or for the last instant."""
        q = data.qfrc_applied
        v = data.qvel
        # MuJoCo already took the old extra damping times the speed off the
        # passive forces; give it back, so that only its implicit part is left.
        for dof, d in self.extra.items():
            q[dof] = 0.0 if last else d * v[dof]
            self.extra[dof] = 0.0
        for a, dof in self.joint:
            f, d = a.before(float(v[dof]))
            q[dof] += f
            if not self.implicit:
                a.slope = 0.0
            elif not last:
                self.extra[dof] += d
        for dof, d in self.extra.items():
            self.model.dof_damping[dof] = self.base[dof] + d
        for b in self.bodies:
            data.xfrc_applied[b] = 0
        for r in self.rotors:
            r.apply(data)
        if self.air:
            self.air.apply(data)

    def after(self, data):
        for a, dof in self.joint:
            a.after(float(data.qvel[dof]))
        for r in self.rotors:
            r.advance()
