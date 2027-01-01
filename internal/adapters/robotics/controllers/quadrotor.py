"""Flies a multirotor: take off, visit waypoints, land.

Control object:

    {"type": "quadrotor", "rate": "500 Hz",
     "waypoints": [["0 m", "0 m", "1.5 m"], ["2 m", "0 m", "1.5 m"]],
     "hold": "1 s", "land": true, "land_speed": "0.3 m/s",
     "max_speed": "1.5 m/s", "max_accel": "2 m/s^2", "max_tilt": "25 deg", "heading": "0 deg",
     "position_bandwidth": 1.8, "attitude_bandwidth": 8, "rate_bandwidth": 22,      rad/s
     "integral": 0.5,                 rad/s, removes the steady error that wind and a wrong mass cause
     "calibrate": "1 s",              standing still before take-off
     "mass_error": 0,                 share by which the believed mass is too high
     "settle": "3 s"}                 the last part of the run is averaged for the hover_* metrics

The first waypoint should be above the start: it is the take-off. Each leg is a
straight line flown with a quintic profile, at rest at both ends.

Without "state": "truth" the vehicle knows only its imu, gps and barometer. An
extended Kalman filter estimates

- position and velocity,
- roll, pitch and heading,
- the gyro's and the accelerometer's bias, and the barometer's offset.

Roll and pitch are seen because tilting accelerates the vehicle, which the GPS
notices. The heading has no sensor of its own (there is no compass): it starts
from a known value, drifts with the gyro's remaining bias and is corrected only
while the vehicle accelerates sideways. Wind, battery voltage and rotor speeds
are not estimated; the controller's integral term absorbs a steady wind.

Control is cascaded: position and speed give a wanted acceleration, that gives
thrust and a wanted attitude, that gives wanted body rates, those give torques,
and the mixer turns thrust and torques into rotor speeds. If the rotors cannot
give all of it, yaw torque is dropped first.
"""
import math

import numpy as np
from base import quat_to_mat, quat_to_rpy, rpy_to_quat

FIELDS = {"type", "rate", "state", "waypoints", "hold", "land", "land_speed", "max_speed", "max_accel", "max_tilt", "heading", "position_bandwidth",
          "attitude_bandwidth", "rate_bandwidth", "integral", "calibrate", "mass_error", "settle"}


def number(v, what, low=-math.inf):
    if isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v) or v < low:
        raise ValueError(f"quadrotor: {what} must be a number{'' if low == -math.inf else f' of at least {low:g}'}, got {v!r}")
    return float(v)


def skew(a):
    return np.array([[0, -a[2], a[1]], [a[2], 0, -a[0]], [-a[1], a[0], 0]])


def turn(v):
    """Rotation matrix of a rotation vector."""
    angle = math.sqrt(float(v @ v))
    k = skew(v)
    if angle < 1e-9:
        return np.eye(3) + k
    return np.eye(3) + math.sin(angle) / angle * k + (1 - math.cos(angle)) / angle**2 * k @ k


def tilt(r):
    """Angle between the body's z axis and the vertical."""
    return math.acos(max(-1.0, min(1.0, r[2, 2])))


class Filter:
    """Error-state extended Kalman filter. Error: position, velocity, attitude
    (body axes), gyro bias, accelerometer bias, barometer offset."""

    def __init__(self, ctx, gravity, dt):
        def one(kind):
            s = [s for s in ctx.sensors.values() if s.type == kind]
            return s[0] if s else None

        self.imu, self.gps, self.baro = one("imu"), one("gps"), one("barometer")
        if self.imu is None or self.gps is None:
            raise ValueError('quadrotor: needs an imu and a gps sensor (a barometer helps), or "state": "truth"')
        if self.imu.cfg.get("rate") and abs(self.imu.cfg["rate"] * dt - 1) > 0.01:
            raise ValueError(f"quadrotor: the imu must run at the control rate of {1 / dt:g} Hz")
        c = self.imu.cfg
        # The filter assumes the noise that the data sheet states, and a little for an ideal sensor.
        self.ga, self.aa = max(c.get("gyroNoise", 0), 1e-4), max(c.get("accelNoise", 0), 1e-3)
        c = self.gps.cfg
        self.rg = np.array([max(c.get("noise", 0), 1e-3)] * 2 + [max(c.get("verticalNoise", 0) or c.get("noise", 0), 1e-3)]) ** 2
        self.rb = max(self.baro.cfg.get("noise", 0), 1e-3) ** 2 if self.baro else None
        self.g, self.dt = gravity, dt
        self.p, self.v, self.r = np.zeros(3), np.zeros(3), np.eye(3)
        self.bg, self.ba, self.bb = np.zeros(3), np.zeros(3), 0.0
        self.sums, self.counts = {k: 0.0 for k in ("gyro", "accel", "gps", "baro")}, {k: 0 for k in ("gyro", "accel", "gps", "baro")}
        self.P = np.zeros((16, 16))

    def stand(self, obs):
        """Collects readings while the vehicle stands still."""
        for key, value, new in (("gyro", obs[self.imu.name]["gyro"], True), ("accel", obs[self.imu.name]["accel"], True),
                                ("gps", obs[self.gps.name], self.gps.new), ("baro", obs[self.baro.name] if self.baro else 0.0, bool(self.baro) and self.baro.new)):
            if new:
                self.sums[key] = self.sums[key] + np.array(value, dtype=float)
                self.counts[key] += 1

    def align(self, yaw, height):
        """Start values from the standstill, a known heading and the known height of the pad."""
        mean = {k: self.sums[k] / max(1, self.counts[k]) for k in self.sums}
        a, n = mean["accel"], {k: max(1, c) for k, c in self.counts.items()}
        self.bg = mean["gyro"]
        self.r = quat_to_mat(rpy_to_quat([math.atan2(a[1], a[2]), math.atan2(-a[0], math.hypot(a[1], a[2])), yaw]))
        self.p = np.array([*mean["gps"][:2], height])
        self.bb = float(mean["baro"]) - height
        g = float(np.linalg.norm(self.g))
        # Level is as wrong as the accelerometer's unknown bias, 0.05 m/s^2, makes it.
        d = [self.rg[0] / n["gps"]] * 2 + [1e-4] + [1e-6] * 3 + [(0.05 / g) ** 2] * 2 + [1e-4] + [self.ga**2 / n["gyro"] + 1e-10] * 3 + [0.05**2] * 3
        self.P = np.diag(d + [(self.rb or 0) / n["baro"] + 1e-6])

    def predict(self, imu):
        dt, w, f = self.dt, imu["gyro"] - self.bg, imu["accel"] - self.ba
        a = self.r @ f + self.g
        F = np.eye(16)
        F[0:3, 3:6] = np.eye(3) * dt
        F[3:6, 6:9] = -self.r @ skew(f) * dt
        F[3:6, 12:15] = -self.r * dt
        F[6:9, 6:9] -= skew(w) * dt
        F[6:9, 9:12] = -np.eye(3) * dt
        self.p = self.p + self.v * dt + a * dt * dt / 2
        self.v = self.v + a * dt
        self.r = self.r @ turn(w * dt)
        self.P = F @ self.P @ F.T
        i = np.arange(16)
        self.P[i, i] += np.repeat([1e-10 * dt, (self.aa * dt) ** 2, (self.ga * dt) ** 2, 1e-9 * dt, 1e-7 * dt], [3, 3, 3, 3, 3]).tolist() + [1e-7 * dt]

    def correct(self, H, error, noise):
        S = H @ self.P @ H.T + np.diag(noise)
        K = np.linalg.solve(S, H @ self.P).T
        x = K @ error
        A = np.eye(16) - K @ H
        self.P = A @ self.P @ A.T + K @ np.diag(noise) @ K.T
        self.p, self.v = self.p + x[0:3], self.v + x[3:6]
        self.r = self.r @ turn(x[6:9])
        self.bg, self.ba, self.bb = self.bg + x[9:12], self.ba + x[12:15], self.bb + x[15]

    def update(self, obs):
        self.predict(obs[self.imu.name])
        if self.gps.new:
            H = np.zeros((3, 16))
            H[:, :3] = np.eye(3)
            self.correct(H, obs[self.gps.name] - self.p, self.rg)
        if self.baro and self.baro.new:
            H = np.zeros((1, 16))
            H[0, 2] = H[0, 15] = 1
            self.correct(H, np.array([obs[self.baro.name] - self.p[2] - self.bb]), [self.rb])


class Controller:
    def __init__(self, ctx):
        self.ctx, cfg = ctx, ctx.cfg
        unknown = set(cfg) - FIELDS
        if unknown:
            raise ValueError(f"quadrotor: unknown field {sorted(unknown)[0]!r}")
        self.rotors = [a for a in ctx.actuators.values() if a.type == "rotor"]
        bodies = {a.body for a in self.rotors}
        if len(self.rotors) < 4 or len(bodies) != 1:
            raise ValueError("quadrotor: needs at least four rotors on one body")
        self.body, self.dt = bodies.pop(), ctx.control_dt
        ctx.set_state({})
        com, inertia = ctx.inertia(self.body)
        scale = 1 + number(cfg.get("mass_error", 0), "mass_error", -0.9)
        self.true_mass = ctx.body_mass(self.body)
        self.mass, self.J, self.g = self.true_mass * scale, inertia * scale, ctx.gravity
        self.weight = self.mass * float(np.linalg.norm(self.g))
        columns = []
        for a in self.rotors:
            axis = np.array(a.cfg.get("axis") or [0, 0, 1], dtype=float)
            if axis[2] < 0.99:
                raise ValueError(f"quadrotor: rotor {a.name!r} must push along the body's z axis")
            ratio = a.cfg.get("torqueCoefficient", 0.0) / a.cfg["thrustCoefficient"]
            columns.append([1.0, *(np.cross(np.array(a.cfg.get("pos") or [0, 0, 0]) - com, axis) - (a.cfg.get("spin") or 1) * ratio * axis)])
        self.mix = np.array(columns).T  # rotor thrusts to total thrust and torque
        if np.linalg.matrix_rank(self.mix, tol=1e-6) < 4:
            raise ValueError("quadrotor: these rotors cannot control thrust, roll, pitch and yaw independently; check their places, spins and torque coefficients")
        self.unmix = np.linalg.pinv(self.mix)
        self.kt = np.array([a.cfg["thrustCoefficient"] for a in self.rotors])
        self.kq = np.array([a.cfg.get("torqueCoefficient", 0.0) for a in self.rotors])
        self.top = self.kt * np.array([a.limit for a in self.rotors]) ** 2
        if self.top.sum() < 1.2 * self.weight:
            raise ValueError(f"quadrotor: full thrust is {self.top.sum():.3g} N for a weight of {self.weight:.3g} N; it needs at least 1.2 times the weight")
        get = lambda k, low=1e-6: number(cfg.get(k), k, low)  # noqa: E731
        self.wp, self.wa, self.wr = get("position_bandwidth"), get("attitude_bandwidth"), get("rate_bandwidth")
        self.ki = number(cfg.get("integral", 0), "integral", 0)
        self.vmax, self.amax, self.tilt = get("max_speed"), get("max_accel"), get("max_tilt")
        self.yaw = number(cfg.get("heading", 0), "heading")
        self.calibrate = number(cfg.get("calibrate", 1), "calibrate", 10 * self.dt)
        self.settle = number(cfg.get("settle", 0), "settle", 0)
        self.land, self.sink = bool(cfg.get("land", False)), number(cfg.get("land_speed", 0.3), "land_speed", 1e-3)
        points = cfg.get("waypoints")
        if not isinstance(points, list) or not points or not all(isinstance(w, list) and len(w) == 3 for w in points):
            raise ValueError("quadrotor: give waypoints as [[x, y, z], ...]")
        points = [np.array([number(c, f"waypoint {i + 1}") for c in w]) for i, w in enumerate(points)]
        start = ctx.truth.pos(self.body)
        self.legs(start, points, number(cfg.get("hold", 1), "hold", 0))
        self.truth = cfg.get("state") == "truth"
        self.filter = None if self.truth else Filter(ctx, self.g, self.dt)
        self.pad = float(start[2])
        self.yaw0 = float(quat_to_rpy(ctx.truth.quat(self.body))[2])
        if self.filter:
            ctx.assume("The vehicle knows its heading and the height of its pad before take-off; there is no compass, so the heading may drift in flight.")
        ctx.assume("The controller knows the inertia and the rotor coefficients exactly" + (f" and the mass with an error of {100 * (scale - 1):+g} %." if scale != 1 else ", and the mass."))
        self.sum = np.zeros(3)
        self.ready = self.done = False
        self.light = 0.0        # s with little thrust needed while landing
        self.down = None        # t, speed at touchdown as seen by the controller
        self.short = 0          # control steps with saturated rotors
        self.log = {k: [] for k in ("t", "ref", "true", "est", "att", "speed", "fly", "vz")}
        for i, p in enumerate(points):
            ctx.markers(f"waypoint {i + 1}", p, 0.05)
        ctx.path("planned path", [start, *points] + ([[*points[-1][:2], self.pad]] if self.land else []))

    def legs(self, start, points, hold):
        """[(begin, end, from, to), ...]; standing at a point is the gap between legs."""
        self.plan, t, last = [], self.calibrate, start
        for p in points:
            d = float(np.linalg.norm(p - last))
            # Peak speed of the quintic is 1.875 d/T, peak acceleration 5.7735 d/T^2.
            span = max(1.875 * d / self.vmax, math.sqrt(5.7735 * d / self.amax), self.dt)
            self.plan.append((t, t + span, last, p))
            t, last = t + span + hold, p
        self.end, self.last = t, last

    def reference(self, t):
        if self.land and t >= self.end:
            s = t - self.end
            return self.last - [0, 0, self.sink * s], np.array([0, 0, -self.sink]), np.zeros(3)
        now = self.plan[0]
        for leg in self.plan:
            if t >= leg[0]:
                now = leg
        a, b, p, q = now
        s = min(1.0, max(0.0, (t - a) / (b - a)))
        d, span = q - p, b - a
        return (p + d * s**3 * (10 - 15 * s + 6 * s * s), d * 30 * s**2 * (1 - s) ** 2 / span, d * 60 * s * (1 - s) * (1 - 2 * s) / span**2)

    def state(self, t, obs):
        if self.truth:
            k = obs["truth"]
            return k.pos(self.body), k.vel(self.body), k.mat(self.body), k.omega(self.body)
        f = self.filter
        if t < self.calibrate - self.dt / 2:
            f.stand(obs)
        elif not self.ready:
            f.align(self.yaw0, self.pad)
            self.ready = True
        else:
            f.update(obs)
        return f.p, f.v, f.r, obs[f.imu.name]["gyro"] - f.bg

    def update(self, t, obs):
        p, v, r, w = self.state(t, obs)
        ref, vref, aref = self.reference(t)
        flying = t >= self.calibrate - self.dt / 2 and not self.done
        truth, log = self.ctx.truth, self.log
        for k, x in (("t", t), ("ref", ref), ("true", truth.pos(self.body)), ("est", np.array(p)), ("speed", [a.speed for a in self.rotors]), ("fly", flying), ("vz", truth.vel(self.body)[2])):
            log[k].append(x)
        true = truth.mat(self.body)
        off = true.T @ r
        log["att"].append([tilt(true), tilt(off), math.atan2(off[1, 0], off[0, 0])])
        if not flying:
            return {a.name: 0.0 for a in self.rotors}

        # Position and speed to a wanted force.
        err = ref - p
        acc = aref + self.wp**2 * err + 2 * self.wp * (vref - v) + self.sum
        landing = self.land and t >= self.end
        if not landing:
            self.sum = np.clip(self.sum + self.ki * self.wp**2 * err * self.dt, -4, 4)
        force = self.mass * (acc - self.g)
        force[2] = max(force[2], 0.15 * self.weight)
        side = float(np.hypot(force[0], force[1]))
        most = math.tan(self.tilt) * force[2]
        if side > most:
            force[:2] *= most / side
        if landing:
            self.light = self.light + self.dt if force[2] < 0.6 * self.weight else 0.0
            if self.light > 0.25:  # the ground carries the vehicle
                self.done, self.down = True, t
                return {a.name: 0.0 for a in self.rotors}

        # Force to attitude, rates and torque.
        z = force / np.linalg.norm(force)
        y = np.cross(z, [math.cos(self.yaw), math.sin(self.yaw), 0.0])
        y /= np.linalg.norm(y)
        goal = np.column_stack([np.cross(y, z), y, z])
        m = goal.T @ r
        lean = 0.5 * np.array([m[2, 1] - m[1, 2], m[0, 2] - m[2, 0], m[1, 0] - m[0, 1]])
        rate = -self.wa * lean * [1, 1, 0.4]
        torque = self.J @ (self.wr * (rate - w) * [1, 1, 0.4]) + np.cross(w, self.J @ w)
        thrust = float(force @ r[:, 2])

        # Mixer.
        for share in (1.0, 0.5, 0.0):
            f = self.unmix @ [thrust, torque[0], torque[1], share * torque[2]]
            if f.min() >= 0 and (f <= self.top).all():
                break
        self.short += share < 1 or f.min() < 0 or (f > self.top).any()
        speed = np.sqrt(np.clip(f, 0, self.top) / self.kt)
        return {a.name: s for a, s in zip(self.rotors, speed)}

    def finish(self, out):
        from crimson_out import axis, line

        t, ref, true, est, att, speed, fly = (np.array(self.log[k]) for k in ("t", "ref", "true", "est", "att", "speed", "fly"))
        fly = fly & (t < self.end) if self.land else fly  # the landing has its own numbers
        T = axis("Time", "s")
        gap, miss = np.linalg.norm(ref - true, axis=1), np.linalg.norm(est - true, axis=1)
        out.plot("Course from above", axis("x", "m"), axis("y", "m"), [line("planned", ref[:, 0], ref[:, 1], "dashed"), line("true", true[:, 0], true[:, 1])], equal=True)
        height = [line("planned", t[t < self.end], ref[t < self.end, 2], "dashed"), line("true", t, true[:, 2])]
        if self.filter:
            height.append(line("estimated", t[t >= self.calibrate], est[t >= self.calibrate, 2]))
        out.plot("Height", T, axis("z", "m"), height)
        out.plot("Position error", T, axis("Distance", "m"), [line("planned to true", t[fly], gap[fly])] + ([line("estimated to true", t[fly], miss[fly])] if self.filter else []))
        out.plot("Tilt", T, axis("Angle from the vertical", "rad"), [line("true", t, att[:, 0])])
        self.ctx.path("true path", true, (0.85, 0.33, 0.20, 1))
        rms = lambda a: float(np.sqrt(np.mean(np.square(a)))) if len(a) else math.nan  # noqa: E731
        if not fly.any():
            return
        out.metric("position_error_rms", rms(gap[fly]), "m", "RMS distance between the planned and the true position, take-off to the end of the last hold")
        out.metric("position_error_max", gap[fly].max(), "m", "largest such distance")
        out.metric("max_tilt", att[fly, 0].max(), "rad", "largest true angle from the vertical in flight")
        out.metric("saturated", self.short / max(1, int(fly.sum())), "", "share of the flight in which the rotors could not give all that was asked")
        if self.filter:
            out.plot("Attitude estimate", T, axis("Error", "rad"), [line("roll and pitch", t[fly], att[fly, 1]), line("heading", t[fly], att[fly, 2])])
            out.metric("position_estimate_rms", rms(miss[fly]), "m", "RMS distance between the estimated and the true position")
            out.metric("tilt_estimate_rms", rms(att[fly, 1]), "rad", "RMS error of the estimated roll and pitch together")
            out.metric("heading_estimate_max", np.abs(att[fly, 2]).max(), "rad", "largest error of the estimated heading")
        power = (self.kq * speed**3).sum(1)
        out.metric("rotor_energy", float(power[:-1].sum() * self.dt), "J", "work of the rotors against their air torque")
        late = fly & (t >= (self.end if self.land else self.ctx.duration) - self.settle)
        if self.settle > 0 and late.any():
            out.metric("hover_rotor_speed", rms(speed[late].ravel()), "rad/s", f"RMS rotor speed over the last {self.settle:g} s of hovering")
            out.metric("hover_power", float(power[late].mean()), "W", "mean power of all rotors against their air torque, same time")
            out.metric("hover_tilt", math.acos(min(1.0, float(np.cos(att[late, 0]).mean()))), "rad", "mean true angle from the vertical, same time")
            out.metric("hover_offset", float(np.linalg.norm((true - ref)[late].mean(0))), "m", "distance of the mean true position from the plan, same time")
        if self.land:
            out.metric("landed", 1 if self.done else 0, "", "1 when the vehicle found the ground and stopped its rotors")
            if self.done:
                low = np.nonzero((t >= self.end) & (true[:, 2] < self.pad + 0.005))[0]
                hit = max(0, (low[0] if len(low) else -1) - 1)
                out.metric("landing_error", float(np.hypot(*(true[-1, :2] - self.last[:2]))), "m", "true distance from the landing point at the end")
                out.metric("touchdown_speed", abs(self.log["vz"][hit]), "m/s", "true vertical speed just before the ground")
                out.metric("flight_time", self.down - self.calibrate, "s", "take-off to rotors off")
            else:
                out.warn("The run ended before the vehicle had landed.")
