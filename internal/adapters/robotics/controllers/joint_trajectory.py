"""Joint trajectories for an arm.

Control object:

    {"type": "joint-trajectory", "rate": "500 Hz",
     "mode": "computed-torque",        or "gravity-pd" or "pid"
     "waypoints": [{"time": "0 s", "joints": {"shoulder": "0 deg"}},
                   {"time": "2 s", "joints": {"shoulder": "60 deg"}}],
     "repeat": false,                  start again after the last waypoint
     "bandwidth": "6 Hz",              of the error dynamics (computed-torque, gravity-pd)
     "kp": {"shoulder": 200}, "ki": {}, "kd": {},   N*m/rad, N*m/(rad*s), N*m*s/rad (pid)
     "mass_error": 0.1,                the controller believes every mass is 10 % higher than it is
     "tool": "payload",                the body whose path is drawn and measured
     "settle": "1 s",                  the last part of the run is averaged for the hold_* metrics
     "equivalent_load": {"joint": "shoulder", "lever": "0.3 m"},
                                       reports the joint's peak torque as a force at that lever
                                       arm, for a stress check of the link
     "grip": {"from": "1.5 s", "lift": "1.9 s", "to": "6.4 s",
              "force": {"right_finger": "-15 N"}, "load": "0.5 kg", "object": "block"}}

Add "state": "truth" to skip the encoders.

A grip drives the joints named in "force" with that force or torque (positive
along the joint's axis) from "from" to "to" instead of along the plan; the
others keep to it, so one finger says where the object is and the other presses.
From "lift" on, a model-based mode counts "load" as a point mass at the tool.
Only friction at the fingers holds the object. "object" is the body whose
movement in the tool's frame between "lift" and "to" is reported as slip.

Between waypoints each joint follows the quintic polynomial that starts and
ends at rest with zero acceleration. A joint that a waypoint leaves out keeps
its last value.

Feedback is the joint encoders only. Where a model is used, an observer turns
them into position and speed: it predicts both from the acceleration that was
asked for and corrects them with the reading. Differencing the encoder instead
would turn every count into a kick of the drive, and the arm would never stand
still. "pid" has no model, so there the speed is the filtered difference.

The model is used for feedforward: inverse dynamics of the reference
("computed-torque") or gravity at the reference ("gravity-pd"). "pid" uses no
model at all.

A command in N*m is turned into volts for a DC motor with its nominal
resistance, torque constant, gear and efficiency. The controller does not know
that the winding warms up; the feedback has to make up for it.
"""
import math

import mujoco
import numpy as np
from base import find


def quintic(s):
    """Position, first and second derivative of the unit quintic at s in 0..1."""
    return (s**3 * (10 + s * (-15 + 6 * s)), 30 * s**2 * (1 - s) ** 2, 60 * s * (1 - s) * (1 - 2 * s))


FIELDS = {"type", "rate", "state", "mode", "waypoints", "repeat", "bandwidth", "kp", "ki", "kd", "mass_error", "tool", "settle", "equivalent_load", "grip"}


def number(v, what, low=-math.inf):
    if isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v) or v < low:
        raise ValueError(f"joint-trajectory: {what} must be a number{'' if low == -math.inf else f' of at least {low:g}'}, got {v!r}")
    return float(v)


class Observer:
    """Position and speed from a quantised position. Both poles of its error
    dynamics lie at exp(-w T) (the critically damped alpha-beta filter)."""

    def __init__(self, w, dt):
        b = math.exp(-w * dt)
        self.dt, self.l1, self.l2 = dt, 1 - b * b, (1 - b) ** 2 / dt
        self.q = self.v = self.a = None

    def update(self, q):
        """a is the acceleration expected since the last reading."""
        if self.q is None:
            self.q, self.v = q.copy(), np.zeros_like(q)
            return
        miss = q - (self.q + self.v * self.dt + self.a * self.dt**2 / 2)
        self.v = self.v + self.a * self.dt + self.l2 * miss
        self.q = q - (1 - self.l1) * miss


class Plan:
    """Quintic segments through the waypoints, at rest in each of them."""

    def __init__(self, waypoints, start, repeat):
        if not isinstance(waypoints, list) or not waypoints:
            raise ValueError("joint-trajectory: give at least one waypoint")
        self.names = sorted(start)
        self.times, rows, last = [], [], dict(start)
        for i, w in enumerate(waypoints):
            if not isinstance(w, dict) or set(w) - {"name", "time", "joints"}:
                raise ValueError(f"joint-trajectory: waypoint {i + 1} needs a time and joints, nothing else")
            at = number(w.get("time"), f"time of waypoint {i + 1}", 0)
            if self.times and at <= self.times[-1]:
                raise ValueError("joint-trajectory: waypoint times must increase")
            for j, v in (w.get("joints") or {}).items():
                if j not in last:
                    raise ValueError(f"joint-trajectory: joint {j!r} has no actuator")
                last[j] = number(v, f"{j} of waypoint {i + 1}")
            self.times.append(at)
            rows.append([last[j] for j in self.names])
        if self.times[0] > 0:  # from where the arm starts
            self.times.insert(0, 0.0)
            rows.insert(0, [start[j] for j in self.names])
        self.rows = np.array(rows)
        self.repeat = repeat
        if repeat and np.abs(self.rows[0] - self.rows[-1]).max() > 1e-9:
            raise ValueError("joint-trajectory: a repeated trajectory must end where it starts")

    def at(self, t):
        """Position, speed and acceleration arrays at time t, in the order of names."""
        zero = np.zeros(len(self.names))
        if self.repeat and self.times[-1] > 0:
            t %= self.times[-1]
        if t >= self.times[-1]:
            return self.rows[-1], zero, zero
        k = int(np.searchsorted(self.times, t, side="right")) - 1
        span = self.times[k + 1] - self.times[k]
        p, v, a = quintic((t - self.times[k]) / span)
        d = self.rows[k + 1] - self.rows[k]
        return self.rows[k] + d * p, d * v / span, d * a / span**2


class Controller:
    def __init__(self, ctx):
        self.ctx, cfg = ctx, ctx.cfg
        unknown = set(cfg) - FIELDS
        if unknown:
            raise ValueError(f"joint-trajectory: unknown field {sorted(unknown)[0]!r}")
        self.mode = cfg.get("mode", "computed-torque")
        if self.mode not in ("computed-torque", "gravity-pd", "pid"):
            raise ValueError(f'joint-trajectory: mode {self.mode!r} is not "computed-torque", "gravity-pd" or "pid"')
        self.acts = {a.joint: a for a in ctx.actuators.values() if a.joint}
        if not self.acts:
            raise ValueError("joint-trajectory: no joint has an actuator")
        self.truth = cfg.get("state") == "truth"
        self.sensor = {} if self.truth else {j: ctx.encoder_of(j) for j in self.acts}
        for j, s in self.sensor.items():
            if s is None:
                raise ValueError(f'joint-trajectory: joint {j!r} has no encoder; add one, or set "state": "truth"')
        self.plan = Plan(cfg.get("waypoints"), {j: ctx.joints[j].initial for j in self.acts}, bool(cfg.get("repeat")))
        self.names = self.plan.names
        n, self.dt = len(self.names), ctx.control_dt
        self.friction = np.array([self.acts[j].cfg.get("coulombFriction", 0.0) for j in self.names])
        if self.mode == "pid":
            self.kp, self.ki, self.kd = (self.gains(cfg, k) for k in ("kp", "ki", "kd"))
            if not self.kp.any():
                raise ValueError('joint-trajectory: mode "pid" needs kp, as one number or one per joint')
        else:
            if any(cfg.get(k) for k in ("kp", "ki", "kd")):
                raise ValueError('joint-trajectory: kp, ki and kd belong to mode "pid"; the other modes take a bandwidth')
            w = 2 * math.pi * number(cfg.get("bandwidth"), "bandwidth", 1e-6)
            # Error dynamics (s + w)^3 = 0 for computed torque, (s + w)^2 = 0 without an integral.
            self.w, integral = w, self.mode == "computed-torque"
            self.kp, self.ki, self.kd = (3 * w * w, w**3, 3 * w) if integral else (w * w, 0.0, 2 * w)
        error = number(cfg.get("mass_error", 0), "mass_error", -0.99)
        ctx.model.body_mass[:] *= 1 + error
        ctx.model.body_inertia[:] *= 1 + error
        if self.mode != "pid":
            ctx.assume("The controller knows the arm's geometry and friction exactly and " + (f"every mass with an error of {100 * error:+g} %." if error else "every mass exactly, the payload included."))
        self.tool = cfg.get("tool")
        if self.tool is not None:
            ctx.truth.pos(self.tool)  # fails now if there is no such body
        self.settle = number(cfg.get("settle", 0), "settle", 0)
        self.load = cfg.get("equivalent_load")
        if self.load is not None:
            if not isinstance(self.load, dict) or self.load.get("joint") not in self.acts:
                raise ValueError('joint-trajectory: equivalent_load needs {"joint": one with an actuator, "lever": a length}')
            number(self.load.get("lever"), "lever of equivalent_load", 1e-6)
        self.grip = self.read_grip(cfg.get("grip"))
        self.last, self.speed, self.sum = None, np.zeros(n), np.zeros(n)
        self.tau = 2 * self.dt  # filter on the speed estimate of "pid"
        # Three times faster than the loop: fast enough to leave it alone, slow enough to smooth the counts.
        self.observer = Observer(3 * self.w, self.dt) if self.mode != "pid" else None
        self.force = [s.name for s in ctx.sensors.values() if s.type == "force-torque"]
        self.log = {k: [] for k in ("t", "ref", "true", "torque", "tool", "goal", "force")}
        self.draw()

    def gains(self, cfg, key):
        v = cfg.get(key, 0)
        if isinstance(v, dict) and set(v) - set(self.names):
            raise ValueError(f"joint-trajectory: {key} names {sorted(set(v) - set(self.names))[0]!r}, which has no actuator")
        return np.array([number(v.get(j, 0) if isinstance(v, dict) else v, f"{key} of {j}", 0) for j in self.names])

    def read_grip(self, g):
        if g is None:
            return None
        if not isinstance(g, dict) or set(g) - {"from", "lift", "to", "force", "load", "object"}:
            raise ValueError("joint-trajectory: grip takes from, lift, to, force, load and object, nothing else")
        out = {k: number(g.get(k), f"{k} of grip", 0) for k in ("from", "lift", "to")}
        if not out["from"] <= out["lift"] < out["to"]:
            raise ValueError("joint-trajectory: a grip needs from <= lift < to")
        force = g.get("force")
        if not isinstance(force, dict) or not force or set(force) - set(self.names):
            raise ValueError("joint-trajectory: the force of grip needs one value per joint that presses, and each needs an actuator")
        out["force"] = np.array([number(force[j], f"force of {j} in grip") if j in force else math.nan for j in self.names])
        out["load"] = number(g.get("load", 0), "load of grip", 0)
        if out["load"] and (self.tool is None or self.mode == "pid"):
            raise ValueError("joint-trajectory: the load of grip needs a tool and a mode that uses a model")
        if out["load"]:
            out["tool"] = find(self.ctx.model, mujoco.mjtObj.mjOBJ_BODY, self.tool, "body")
            out["empty"] = float(self.ctx.model.body_mass[out["tool"]])
        out["object"], out["track"] = g.get("object"), []
        if out["object"] is not None:
            if self.tool is None:
                raise ValueError("joint-trajectory: the object of grip needs a tool")
            self.ctx.truth.pos(out["object"])
        return out

    def where(self, q):
        """The tool's position for joint positions q."""
        self.ctx.set_state(dict(zip(self.names, q)))
        return self.ctx.data.body(self.tool).xpos.copy()

    def draw(self):
        if self.tool is None:
            return
        end = min(self.plan.times[-1], self.ctx.duration)
        if end > 0:
            self.ctx.path("planned tool path", [self.where(self.plan.at(t)[0]) for t in np.linspace(0, end * (1 - 1e-9), 400)])
        for i, q in enumerate(self.plan.rows[1:] if len(self.plan.rows) > 1 else self.plan.rows):
            self.ctx.markers(f"waypoint {i + 1}", self.where(q), 0.012)

    def update(self, t, obs):
        true = np.array([self.ctx.truth.q(j) for j in self.names])
        q = true if self.truth else np.array([obs[self.sensor[j]] for j in self.names])
        ref, vref, aref = self.plan.at(t)
        press, g = np.zeros(len(self.names), dtype=bool), self.grip
        if g:
            now = t + 1e-9
            if g["load"]:
                self.ctx.model.body_mass[g["tool"]] = g["empty"] + (g["load"] if g["lift"] <= now < g["to"] else 0.0)
            if g["from"] <= now < g["to"]:
                press = np.isfinite(g["force"])
                self.sum[press] = 0.0
            if g["object"] is not None and g["lift"] <= now <= g["to"] + self.dt:
                truth = self.ctx.truth
                g["track"].append(truth.mat(self.tool).T @ (truth.pos(g["object"]) - truth.pos(self.tool)))
        err = ref - q
        if self.observer:
            o = self.observer
            o.update(q)
            self.speed = o.v
            fb = np.where(press, 0.0, self.kp * (ref - o.q) + self.kd * (vref - o.v))
            # The integral stands for what the model has wrong, so it causes no acceleration.
            o.a = fb + aref if self.mode == "computed-torque" else fb
        else:
            if self.last is not None:
                self.speed += (q - self.last - self.speed * self.dt) / (self.tau + self.dt)
            fb = self.kp * err + self.kd * (vref - self.speed)
        self.last = q.copy()
        fb = np.where(press, 0.0, fb + self.ki * (self.sum + err * self.dt))
        if self.mode == "pid":
            torque = fb
        else:
            if self.mode == "computed-torque":
                # Dynamics at the measured pose, along the reference's speed.
                tau = self.ctx.inverse_dynamics(dict(zip(self.names, q)), dict(zip(self.names, vref)), dict(zip(self.names, aref + fb)))
            else:
                # Gravity at the reference, and a spring-damper scaled by each joint's own inertia.
                tau = self.ctx.inverse_dynamics(dict(zip(self.names, ref)), {}, {})
                full = np.zeros((self.ctx.model.nv, self.ctx.model.nv))
                mujoco.mj_fullM(self.ctx.model, self.ctx.data, full)
                for j, a in zip(self.names, fb):
                    i = self.ctx.joints[j].dof
                    tau[j] += full[i, i] * a
            # Dry friction along the planned motion; a smooth step avoids chatter at rest.
            torque = np.array([tau[j] for j in self.names]) + self.friction * np.tanh(vref / 0.02)
        if press.any():
            torque = np.where(press, g["force"], torque)
        out = {}
        for i, j in enumerate(self.names):
            a = self.acts[j]
            out[a.name] = cmd = a.command_for(torque[i], self.speed[i])
            if not press[i] and (abs(cmd) <= a.limit or err[i] * torque[i] < 0):  # no wind-up at the limit
                self.sum[i] += err[i] * self.dt
        log = self.log
        log["t"].append(t)
        log["ref"].append(ref.copy())
        log["true"].append(true)
        log["torque"].append([self.acts[j].torque for j in self.names])
        if self.force:
            log["force"].append([np.concatenate([obs[s]["force"], obs[s]["torque"]]) for s in self.force])
        if self.tool is not None:
            log["tool"].append(self.ctx.truth.pos(self.tool))
            log["goal"].append(self.where(ref))
        return out

    def finish(self, out):
        from crimson_out import axis, line

        t, ref, true, torque = (np.array(self.log[k]) for k in ("t", "ref", "true", "torque"))
        e = ref - true
        T = axis("Time", "s")
        out.plot("Tracking", T, axis("Angle", "rad"), [s for i, j in enumerate(self.names) for s in (line(j, t, true[:, i]), line(j + " planned", t, ref[:, i], "dashed"))])
        out.plot("Tracking error", T, axis("Planned minus true", "rad"), [line(j, t, e[:, i]) for i, j in enumerate(self.names)])
        out.metric("tracking_rms", float(np.sqrt((e**2).mean(0)).max()), "rad", "RMS error of the worst joint, planned minus true")
        out.metric("tracking_max", float(np.abs(e).max()), "rad", "largest error of any joint at any time")
        out.metric("final_tracking_error", float(np.abs(e[-1]).max()), "rad", "largest joint error at the end")
        if self.tool is not None:
            gap = np.linalg.norm(np.array(self.log["tool"]) - np.array(self.log["goal"]), axis=1)
            out.plot("Tool error", T, axis("Distance from the plan", "m"), [line(self.tool, t, gap)])
            out.metric("tool_error_rms", float(np.sqrt((gap**2).mean())), "m", f"RMS distance of {self.tool} from its planned position")
            out.metric("tool_error_max", float(gap.max()), "m", f"largest distance of {self.tool} from its planned position")
            self.ctx.path("true tool path", self.log["tool"], (0.85, 0.33, 0.20, 1))
        if self.settle > 0:
            late = t >= self.ctx.duration - self.settle
            for i, j in enumerate(self.names):
                out.metric(f"hold_{j}_torque", float(torque[late, i].mean()), "N*m", f"mean drive torque at {j} over the last {self.settle:g} s")
                out.metric(f"hold_{j}_ripple", float(torque[late, i].std()), "N*m", f"standard deviation of that torque; large when the drive chatters")
                out.metric(f"hold_{j}_error", float(e[late, i].mean()), "rad", f"mean error of {j} over the last {self.settle:g} s")
            for i, s in enumerate(self.force):
                f = np.array(self.log["force"])[late, i].mean(0)
                out.metric(f"hold_{s}", float(np.linalg.norm(f[:3])), "N", f"size of the mean force that {s} measured over the last {self.settle:g} s")
                out.metric(f"hold_{s}_torque", float(np.linalg.norm(f[3:])), "N*m", f"size of the mean torque that {s} measured, same time")
        if self.grip and self.grip["track"]:
            p = np.array(self.grip["track"])
            slip = np.linalg.norm(p - p[0], axis=1)
            out.metric("grip_slip", float(slip.max()), "m", f"largest movement of {self.grip['object']} in the fingers between lifting and letting go")
        if self.load:
            j, lever = self.load["joint"], self.load["lever"]
            peak = float(np.abs(torque[:, self.names.index(j)]).max())
            out.metric("equivalent_tip_load", peak / lever, "N", f"force that, {lever:g} m from {j}, gives the peak drive torque of {j} ({peak:.4g} N*m)")
