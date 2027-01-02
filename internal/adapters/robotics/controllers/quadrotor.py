"""Flies a multirotor: take off, visit waypoints, land. Or it steps the attitude.

Control object:

    {"type": "quadrotor", "rate": "500 Hz", "state": "sensors",
     "waypoints": [["0 m", "0 m", "1.5 m"], ["2 m", "0 m", "1.5 m"]],
     "hold": "1 s", "land": true, "land_speed": "0.3 m/s",
     "max_speed": "1.5 m/s", "max_accel": "2 m/s^2", "max_tilt": "25 deg", "heading": "0 deg",
     "position_bandwidth": 1.8, "attitude_bandwidth": 8, "rate_bandwidth": 22,      rad/s
     "integral": 0.5,                 rad/s, removes the steady error that wind and a wrong mass cause
     "calibrate": "1 s",              standing still before take-off
     "accel_bias_sd": "0.1 m/s^2",    how wrong the accelerometer may be, for the estimator
     "mass_error": 0,                 share by which the believed mass is too high
     "attitude_steps": [{"at": "4 s", "roll": "5 deg"}, {"at": "6 s", "roll": "0 deg"}],
     "settle": "3 s"}                 the last part of the run is averaged for the hover_* metrics

The first waypoint should be above the start: it is the take-off. Each leg is a
straight line flown with a quintic profile, at rest at both ends. From the first
of the attitude_steps on, the position is no longer controlled: the vehicle
holds its height and the last roll, pitch and yaw that were given. That is for
comparing the attitude loop with its linear design.

Estimator
---------
Without "state": "truth" the vehicle knows only its imu, gps (or indoor
positioning) and barometer. An error-state extended Kalman filter with 16
states estimates

- position and velocity of the imu,
- the attitude,
- the gyro's and the accelerometer's bias, and the barometer's offset.

The imu drives the prediction at the control rate; the other two correct it when
they have a new reading. Roll and pitch are seen because tilting accelerates
the vehicle, which the position sensor notices. In a steady hover an
accelerometer bias and a tilt look the same, so the estimated tilt keeps an error
of about bias/g; the integral of the position loop flies the vehicle level all
the same. The heading has no sensor of its own (there is no compass): it starts
from a known value, drifts with what is left of the gyro's bias and is corrected
only while the vehicle accelerates sideways.

Control
-------
Cascaded, with wp, wa, wr the three bandwidths:

    a = a_ref + wp^2 (p_ref - p) + 2 wp (v_ref - v) + integral of ki wp^2 (p_ref - p)
    force = m (a - g), which gives the thrust and the wanted direction of z
    rate = -wa * attitude error,  torque = J wr (rate - w) + w x J w

Yaw runs at 0.4 times wa and wr, as it has far less torque. For small angles
roll and pitch follow  tau s^3 + s^2 + wr s + wr wa = 0  with tau the lag of the
rotors, which is stable while tau < 1/wa. linear_* and *_growth metrics come from
that design.

The mixer turns thrust and torques into rotor speeds. If the rotors cannot give
all of it, roll and pitch come first, then thrust, then yaw.
"""
import math

import numpy as np
from base import find, quat_to_mat, quat_to_rpy, rpy_to_quat, wrap

FIELDS = {"type", "rate", "state", "waypoints", "hold", "land", "land_speed", "max_speed", "max_accel", "max_tilt", "heading", "position_bandwidth",
          "attitude_bandwidth", "rate_bandwidth", "integral", "calibrate", "mass_error", "settle", "accel_bias_sd", "attitude_steps"}
YAW = 0.4                 # bandwidth of yaw over that of roll and pitch
NEAR = 0.1                # m, close enough to a waypoint to count as settled
LOST = math.radians(60)   # tilt at which the rotors are switched off, as flight controllers do
AXES = ("roll", "pitch", "yaw")


def number(v, what, low=-math.inf):
    if isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v) or v < low:
        raise ValueError(f"quadrotor: {what} must be a number{'' if low == -math.inf else f' of at least {low:g}'}, got {v!r}")
    return float(v)


def skew(a):
    return np.array([[0, -a[2], a[1]], [a[2], 0, -a[0]], [-a[1], a[0], 0]])


def cross(a, b):  # np.cross is slow for one pair
    return np.array([a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]])


def turn(v):
    """Rotation matrix of a rotation vector."""
    angle = math.sqrt(float(v @ v))
    k = skew(v)
    if angle < 1e-9:
        return np.eye(3) + k
    return np.eye(3) + math.sin(angle) / angle * k + (1 - math.cos(angle)) / angle**2 * k @ k


def tilt(r):
    """Angle between the body's z axis and the vertical, exact for small angles too."""
    return math.atan2(math.hypot(r[0, 2], r[1, 2]), r[2, 2])


class Filter:
    """Error-state extended Kalman filter. Error: position, velocity, attitude
    (body axes), gyro bias, accelerometer bias, barometer offset. Position and
    velocity are those of the imu, so that turning about the body's origin is
    not taken for an acceleration."""

    def __init__(self, ctx, body, gravity, dt, bias):
        def one(kind):
            s = [s for s in ctx.sensors.values() if s.type == kind and s.body == body]
            return s[0] if s else None

        self.imu, self.gps, self.baro = one("imu"), one("gps"), one("barometer")
        if self.imu is None or self.gps is None:
            raise ValueError(f'quadrotor: needs an imu and a gps sensor on {body!r} (a barometer helps), or "state": "truth"')
        if self.imu.cfg.get("rate") and abs(self.imu.cfg["rate"] * dt - 1) > 0.01:
            raise ValueError(f"quadrotor: the imu must run at the control rate of {1 / dt:g} Hz")
        import mujoco
        where = lambda s: np.array(ctx.model.site_pos[find(ctx.model, mujoco.mjtObj.mjOBJ_SITE, s.site_name(), "site")])  # noqa: E731
        self.at = where(self.imu)
        self.lg, self.lb = where(self.gps) - self.at, where(self.baro) - self.at if self.baro else None
        c = self.imu.cfg
        # The filter knows the noise that the data sheets state, and assumes a little for an ideal sensor. It does not know the biases.
        self.ga, self.aa = max(c.get("gyroNoise", 0), 1e-4), max(c.get("accelNoise", 0), 1e-3)
        c = self.gps.cfg
        self.rg = np.array([max(c.get("noise", 0), 1e-3)] * 2 + [max(c.get("verticalNoise", 0), 1e-3)]) ** 2
        self.rb = max(self.baro.cfg.get("noise", 0), 1e-3) ** 2 if self.baro else None
        self.g, self.dt, self.bias = gravity, dt, bias
        self.p, self.v, self.r = np.zeros(3), np.zeros(3), np.eye(3)
        self.bg, self.ba, self.bb = np.zeros(3), np.zeros(3), 0.0
        self.sums, self.counts = {k: 0.0 for k in ("gyro", "accel", "gps", "baro")}, {k: 0 for k in ("gyro", "accel", "gps", "baro")}
        self.P = np.zeros((16, 16))
        self.before = None             # the gyro's last reading
        self.surprise = np.zeros(3)    # sum of the normalised squared innovations of the gps
        self.fixes = 0
        # Random walk of each state per step. The simulated biases are constant; a little lets the filter stay open.
        self.walk = np.repeat([1e-10 * dt, (self.aa * dt) ** 2, (self.ga * dt) ** 2, 1e-12 * dt, 1e-7 * dt, 1e-7 * dt], [3, 3, 3, 3, 3, 1])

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
        self.p = np.array([*(mean["gps"] - self.r @ self.lg)[:2], height + (self.r @ self.at)[2]])
        g = float(np.linalg.norm(self.g))
        self.ba = np.array([0.0, 0.0, float(np.linalg.norm(a)) - g])  # the only part of the bias that a standstill shows
        self.bb = float(mean["baro"]) - (self.p + self.r @ self.lb)[2] if self.baro else 0.0
        # The levelling took the accelerometer's bias b for a tilt of (-by, bx)/g, so those errors go together.
        J = np.eye(16)
        J[6, 13], J[7, 12] = -1 / g, 1 / g
        level, accel = (self.aa / g) ** 2 / n["accel"] + 1e-8, self.aa**2 / n["accel"] + 1e-6
        d = [self.rg[0] / n["gps"]] * 2 + [1e-6] + [1e-8] * 3 + [level] * 2 + [1e-6] + [self.ga**2 / n["gyro"] + 1e-12] * 3 + [self.bias**2] * 2 + [accel]
        self.P = J @ np.diag(d + [(self.rb or 0) / n["baro"] + 1e-6]) @ J.T

    def predict(self, imu):
        dt = self.dt
        now = imu["gyro"]
        w = (now if self.before is None else (now + self.before) / 2) - self.bg  # the mean rate since the last step
        self.before = now
        f = imu["accel"] - self.ba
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
        self.P[i, i] += self.walk

    def correct(self, H, error, noise):
        S = H @ self.P @ H.T + np.diag(noise)
        K = np.linalg.solve(S, H @ self.P).T
        x = K @ error
        A = np.eye(16) - K @ H
        self.P = A @ self.P @ A.T + K @ np.diag(noise) @ K.T
        self.p, self.v = self.p + x[0:3], self.v + x[3:6]
        self.r = self.r @ turn(x[6:9])
        self.bg, self.ba, self.bb = self.bg + x[9:12], self.ba + x[12:15], self.bb + x[15]
        return S

    def update(self, obs):
        self.predict(obs[self.imu.name])
        if self.gps.new:
            H = np.zeros((3, 16))
            H[:, :3] = np.eye(3)
            H[:, 6:9] = -self.r @ skew(self.lg)
            e = obs[self.gps.name] - self.p - self.r @ self.lg
            S = self.correct(H, e, self.rg)
            self.surprise += e * e / np.diag(S)
            self.fixes += 1
        if self.baro and self.baro.new:
            H = np.zeros((1, 16))
            H[0, 2] = H[0, 15] = 1
            H[0, 6:9] = (-self.r @ skew(self.lb))[2]
            self.correct(H, np.array([obs[self.baro.name] - (self.p + self.r @ self.lb)[2] - self.bb]), [self.rb])

    def body(self, gyro):
        """Position and velocity of the body's origin, attitude, and rate."""
        w = gyro - self.bg
        return self.p - self.r @ self.at, self.v - self.r @ cross(w, self.at), self.r, w


def growth(poly):
    """Largest real part of the roots."""
    return float(np.roots(poly).real.max())


def steps_of(cfg):
    """[(time, [roll, pitch, yaw]), ...]; what a step leaves out stays as it was."""
    raw, out, now = cfg.get("attitude_steps") or [], [], [0.0, 0.0, number(cfg.get("heading", 0), "heading")]
    if not isinstance(raw, list):
        raise ValueError("quadrotor: attitude_steps must be a list")
    for i, s in enumerate(raw):
        what = f"attitude_steps[{i}]"
        if not isinstance(s, dict) or set(s) - {"at", *AXES} or "at" not in s or len(s) < 2:
            raise ValueError(f'quadrotor: {what} must be like {{"at": "2 s", "roll": "5 deg"}}')
        t = number(s["at"], what + ".at", out[-1][0] + 1e-9 if out else 0)
        now = [number(s.get(a, v), f"{what}.{a}") for a, v in zip(AXES, now)]
        if max(abs(now[0]), abs(now[1])) > math.radians(45):
            raise ValueError(f"quadrotor: {what} tilts by more than 45 deg")
        out.append((t, now))
    return out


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
        self.com, inertia = com, _ = ctx.inertia(self.body)
        scale = 1 + number(cfg.get("mass_error", 0), "mass_error", -0.9)
        self.true_mass = ctx.body_mass(self.body)
        self.mass, self.J, self.g = self.true_mass * scale, inertia * scale, ctx.gravity
        if not (self.g[2] < 0 and abs(self.g[0]) + abs(self.g[1]) < 1e-9):
            raise ValueError("quadrotor: gravity must act along -z")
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
        if self.unmix[:, 0].min() <= 0:
            raise ValueError("quadrotor: the centre of mass must lie between the rotors")
        self.kt = np.array([a.cfg["thrustCoefficient"] for a in self.rotors])
        self.kq = np.array([a.cfg.get("torqueCoefficient", 0.0) for a in self.rotors])
        self.top = self.kt * np.array([a.limit for a in self.rotors]) ** 2
        if self.top.sum() < 1.2 * self.weight:
            raise ValueError(f"quadrotor: full thrust is {self.top.sum():.3g} N for a weight of {self.weight:.3g} N; it needs at least 1.2 times the weight")
        get = lambda k, low=1e-6: number(cfg.get(k), k, low)  # noqa: E731
        self.wp, self.wa, self.wr = get("position_bandwidth"), get("attitude_bandwidth"), get("rate_bandwidth")
        self.ki = number(cfg.get("integral", 0), "integral", 0)
        self.vmax, self.amax, self.tilt = get("max_speed"), get("max_accel"), get("max_tilt")
        if self.tilt > math.radians(50):
            raise ValueError("quadrotor: max_tilt must be at most 50 deg")
        self.yaw = number(cfg.get("heading", 0), "heading")
        self.calibrate = number(cfg.get("calibrate", 1), "calibrate", 10 * self.dt)
        self.settle = number(cfg.get("settle", 0), "settle", 0)
        self.land, self.sink = bool(cfg.get("land", False)), number(cfg.get("land_speed", 0.3), "land_speed", 1e-3)
        points = cfg.get("waypoints")
        if not isinstance(points, list) or not points or not all(isinstance(w, list) and len(w) == 3 for w in points):
            raise ValueError("quadrotor: give waypoints as [[x, y, z], ...]")
        points = [np.array([number(c, f"waypoint {i + 1}") for c in w]) for i, w in enumerate(points)]
        self.steps = steps_of(cfg)
        if self.steps and self.land:
            raise ValueError("quadrotor: attitude_steps give up the position, so the vehicle cannot land afterwards; leave out one of them")
        if self.steps and self.steps[0][0] < self.calibrate:
            raise ValueError("quadrotor: the first of the attitude_steps comes before the end of the calibration")
        start = ctx.truth.pos(self.body)
        self.legs(start, points, number(cfg.get("hold", 1), "hold", 0))
        if cfg.get("state", "sensors") not in ("sensors", "truth"):
            raise ValueError('quadrotor: state must be "sensors" or "truth"')
        self.truth = cfg.get("state") == "truth"
        bias = number(cfg.get("accel_bias_sd", 0.1), "accel_bias_sd", 1e-6)
        self.filter = None if self.truth else Filter(ctx, self.body, self.g, self.dt, bias)
        self.pad = float(start[2])
        self.yaw0 = float(quat_to_rpy(ctx.truth.quat(self.body))[2])
        self.design()
        if self.filter:
            ctx.assume("The vehicle stands still while it calibrates, and knows its heading and the height and place of its pad; there is no compass, so the heading may drift in flight.")
            ctx.assume("The estimator knows the noise of its sensors and where they sit, but not their biases.")
        ctx.assume("The controller knows the inertia and the rotor coefficients exactly" + (f" and the mass with an error of {100 * (scale - 1):+g} %." if scale != 1 else ", and the mass."))
        ctx.assume(f"The controller switches the rotors off for good when it believes the vehicle tilts by more than {math.degrees(LOST):.0f} degrees.")
        self.sum = np.zeros(3)
        self.ready = self.done = self.lost = False
        self.light = 0.0        # s with little thrust needed while landing
        self.down = None        # t, speed at touchdown as seen by the controller
        self.short = 0          # control steps with saturated rotors
        self.high = None        # height to hold during attitude_steps
        self.log = {k: [] for k in ("t", "ref", "true", "est", "att", "rpy", "speed", "fly", "vz")}
        for i, p in enumerate(points):
            ctx.markers(f"waypoint {i + 1}", p, 0.05)
        ctx.path("planned path", [start, *points] + ([[*points[-1][:2], self.pad]] if self.land else []))

    def design(self):
        """Poles of the linear design, with the rotors' lag."""
        self.lag = max(a.cfg.get("timeConstant", 0.0) for a in self.rotors)
        fast = [self.lag, 1, self.wr, self.wr * self.wa]
        gain = self.wr * self.wa
        outer = np.polyadd(np.polymul(fast, [1, 0, 0, 0]), np.multiply(gain, [2 * self.wp, self.wp**2, self.ki * self.wp**2]))
        if self.ki == 0:
            outer = outer[:-1]
        trim = lambda p: np.trim_zeros(p, "f")  # noqa: E731
        self.growth = growth(trim(fast)), growth(trim(outer))
        worst = self.growth[0 if self.steps else 1]
        if worst > 0:
            self.ctx.warn(f"The linear design is unstable with a rotor lag of {self.lag * 1000:.3g} ms: small motions grow as exp({worst:.3g} t). Lower the bandwidths or use faster rotors.")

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
        return f.body(obs[f.imu.name]["gyro"])

    def wanted(self, t):
        """The attitude step in force at t, or None."""
        now = None
        for at, rpy in self.steps:
            if t >= at - self.dt / 2:
                now = rpy
        return now

    def update(self, t, obs):
        p, v, r, w = self.state(t, obs)
        ref, vref, aref = self.reference(t)
        flying = t >= self.calibrate - self.dt / 2 and not self.done
        self.record(t, p, r, ref, flying)
        off = {a.name: 0.0 for a in self.rotors}
        if not flying:
            return off
        if r[2, 2] < math.cos(LOST):
            self.done = self.lost = True
            return off
        # The loop holds the centre of mass, as the force acts there; the plan is for
        # the body's origin with the vehicle level.
        p, v = p + r @ self.com - self.com, v + r @ cross(w, self.com)
        angles = self.wanted(t)
        if angles and self.high is None:
            self.high = float(ref[2])
        if angles:
            ref, vref, aref = np.array([p[0], p[1], self.high]), np.array([v[0], v[1], 0.0]), np.zeros(3)

        # Position and speed to a wanted force.
        err = ref - p
        acc = aref + self.wp**2 * err + 2 * self.wp * (vref - v) + self.sum
        landing = self.land and t >= self.end
        force = self.mass * (acc - self.g)
        force[2] = max(force[2], 0.15 * self.weight)
        side = math.hypot(force[0], force[1])
        most = math.tan(self.tilt) * force[2]
        if side > most:
            force[:2] *= most / side
        if landing:
            self.light = self.light + self.dt if force[2] < 0.6 * self.weight else 0.0
            if self.light > 0.25:  # the ground carries the vehicle
                self.done, self.down = True, t
                return off

        # Force to attitude, rates and torque.
        if angles:
            goal = quat_to_mat(rpy_to_quat(angles))
            thrust = float(force[2]) / max(r[2, 2], 0.5)
        else:
            z = force / math.sqrt(float(force @ force))
            y = cross(z, [math.cos(self.yaw), math.sin(self.yaw), 0.0])
            y /= math.sqrt(float(y @ y))
            goal = np.column_stack([cross(y, z), y, z])
            thrust = float(force @ r[:, 2])
        m = goal.T @ r
        lean = 0.5 * np.array([m[2, 1] - m[1, 2], m[0, 2] - m[2, 0], m[1, 0] - m[0, 1]])
        slow = np.array([1, 1, YAW])
        torque = self.J @ (self.wr * slow * (-self.wa * slow * lean - w)) + cross(w, self.J @ w)
        f, full = self.allot(thrust, torque)
        self.short += not full
        # The integral waits while the vehicle cannot follow, or it would wind up.
        if not landing and full and side <= most:
            self.sum = np.clip(self.sum + self.ki * self.wp**2 * err * self.dt, -4, 4)
        return {a.name: math.sqrt(x / k) for a, x, k in zip(self.rotors, f, self.kt)}

    def allot(self, thrust, torque):
        """Rotor thrusts for a wanted thrust and torque, and whether that was
        possible. What does not fit goes in the order yaw, thrust, roll and pitch."""
        u, top = self.unmix, self.top
        f = u @ np.array([thrust, *torque])
        if f.min() >= 0 and (f <= top).all():
            return f, True
        lift = u[:, 0]
        lean = u[:, 1:3] @ torque[:2]
        # Some thrust T must satisfy 0 <= T lift + lean <= top for every rotor.
        for share in (1.0, 0.75, 0.5, 0.25, 0.0):
            low, high = (-share * lean / lift).max(), ((top - share * lean) / lift).min()
            if low <= high:
                break
        base = min(max(thrust, low, 0.0), high) * lift + share * lean
        turn_ = u[:, 3] * torque[2]
        with np.errstate(divide="ignore", invalid="ignore"):
            room = np.where(turn_ > 0, (top - base) / turn_, np.where(turn_ < 0, -base / turn_, np.inf))
        return np.clip(base + max(0.0, min(1.0, float(room.min()))) * turn_, 0, top), False

    def record(self, t, p, r, ref, flying):
        """What the plots need. The truth goes nowhere else."""
        truth, log, ctx = self.ctx.truth, self.log, self.ctx
        place, true = truth.pos(self.body), truth.mat(self.body)
        off = true.T @ r
        ref = np.array([ref[0], ref[1], max(ref[2], min(self.pad, self.last[2]))])  # the landing aims below the ground to press the vehicle down
        for k, x in (("t", t), ("ref", ref), ("true", place), ("est", np.array(p)), ("speed", [a.speed for a in self.rotors]), ("fly", flying), ("vz", truth.vel(self.body)[2]),
                     ("rpy", quat_to_rpy(truth.quat(self.body))), ("att", [tilt(true), tilt(off), math.atan2(off[1, 0], off[0, 0])])):
            log[k].append(x)
        for i, c in enumerate("xyz"):
            if not self.steps:
                ctx.log("planned " + c, ref[i], "m", "Planned and estimated position")
            if self.filter and t >= self.calibrate:
                ctx.log("estimated " + c, p[i], "m", "Planned and estimated position")

    def finish(self, out):
        from crimson_out import axis, line

        t, ref, true, est, att, speed, fly = (np.array(self.log[k]) for k in ("t", "ref", "true", "est", "att", "speed", "fly"))
        fly = fly & (t < self.end) if self.land else fly  # the landing has its own numbers
        if self.steps:
            self.response(t, out)
        aim = fly & (t < self.steps[0][0]) if self.steps else fly  # while there is a planned position
        T = axis("Time", "s")
        gap, miss = np.linalg.norm(ref - true, axis=1), np.linalg.norm(est - true, axis=1)
        out.plot("Course from above", axis("x", "m"), axis("y", "m"), [line("planned", ref[:, 0], ref[:, 1], "dashed"), line("true", true[:, 0], true[:, 1])], equal=True)
        sees = [line("estimated to true", t[fly], miss[fly])] if self.filter else []
        out.plot("Position error", T, axis("Distance", "m"), [line("planned to true", t[aim], gap[aim])] + sees)
        out.plot("Tilt", T, axis("Angle from the vertical", "rad"), [line("true", t, att[:, 0])])
        self.ctx.path("true path", true, (0.85, 0.33, 0.20, 1))
        rms = lambda a: float(np.sqrt(np.mean(np.square(a)))) if len(a) else math.nan  # noqa: E731
        out.metric("control_lost", int(self.lost), "", f"1 when the vehicle tipped over by more than {math.degrees(LOST):.0f} degrees and its rotors were switched off")
        out.metric("attitude_growth", self.growth[0], "1/s", "largest real part of the poles of the linear design for roll and pitch; above zero a disturbance grows")
        out.metric("position_growth", self.growth[1], "1/s", "the same with the position loop closed around it")
        if not fly.any():
            return
        if aim.any():
            out.metric("position_error_rms", rms(gap[aim]), "m", "RMS distance between the planned and the true position, take-off to the end of the last hold")
            out.metric("position_error_max", gap[aim].max(), "m", "largest such distance")
        if not self.steps and not self.lost:
            self.settling(out, t, gap)
        out.metric("max_tilt", att[fly, 0].max(), "rad", "largest true angle from the vertical in flight")
        out.metric("saturated", self.short / max(1, int(fly.sum())), "", "share of the flight in which the rotors could not give all that was asked")
        if self.filter:
            f = self.filter
            out.plot("Attitude estimate", T, axis("Error", "rad"), [line("roll and pitch", t[fly], att[fly, 1]), line("heading", t[fly], att[fly, 2])])
            out.metric("position_estimate_rms", rms(miss[fly]), "m", "RMS distance between the estimated and the true position")
            out.metric("position_estimate_max", miss[fly].max(), "m", "largest such distance")
            out.metric("tilt_estimate_rms", rms(att[fly, 1]), "rad", "RMS error of the estimated roll and pitch together")
            out.metric("heading_estimate_max", np.abs(att[fly, 2]).max(), "rad", "largest error of the estimated heading")
            # What the calibration leaves of the bias grows with t, the noise itself with its square root.
            span, n = float(t[fly][-1] - t[fly][0]), max(1, f.counts["gyro"])
            out.metric("heading_drift_expected", f.ga * math.sqrt(span**2 / n + span * self.dt), "rad", "standard deviation that the gyro's noise gives the heading at the end: what the calibration misses, and the random walk")
            if f.fixes:
                out.metric("innovation_ratio", float(f.surprise.mean() / f.fixes), "", "mean square of the position sensor's surprises over what the filter expects; 1 for a consistent filter")
        power = (self.kq * speed**3).sum(1)
        out.metric("rotor_energy", float(power[:-1].sum() * self.dt), "J", "work of the rotors against their air torque")
        late = fly & (t >= (self.end if self.land else self.ctx.duration) - self.settle)
        if self.settle > 0 and late.any():
            out.metric("hover_rotor_speed", rms(speed[late].ravel()), "rad/s", f"RMS rotor speed over the last {self.settle:g} s of hovering")
            out.metric("hover_speed_ripple", float(speed[late].std(0).max()), "rad/s", "standard deviation of the busiest rotor's speed, same time")
            out.metric("hover_power", float(power[late].mean()), "W", "mean power of all rotors against their air torque, same time")
            away = np.array(self.log["rpy"])[late].mean(0)
            out.metric("hover_tilt", math.hypot(away[0], away[1]), "rad", "angle of the mean attitude from the vertical, same time")
            out.metric("hover_offset", float(np.linalg.norm((true - ref)[late].mean(0))), "m", "distance of the mean true position from the plan, same time")
            out.metric("hover_error_rms", rms(gap[late]), "m", "RMS distance from the plan, same time")
        if self.land:
            self.landing(out, t, true)

    def settling(self, out, t, gap):
        """How long after the planned arrival the vehicle is near each waypoint and stays there."""
        waits = []
        for i, (_, arrive, _, _) in enumerate(self.plan):
            leave = self.plan[i + 1][0] if i + 1 < len(self.plan) else self.end if self.land else math.inf
            k = np.nonzero((t >= arrive) & (t < leave))[0]
            if len(k) < 2:
                continue
            out_ = np.nonzero(gap[k] > NEAR)[0]
            if len(out_) and out_[-1] == len(k) - 1:
                out.warn(f"The vehicle is not within {100 * NEAR:g} cm of waypoint {i + 1} at the end of its hold.")
                return
            waits.append(float(t[k[out_[-1] + 1]] - arrive) if len(out_) else 0.0)
        if waits:
            out.metric("settling_time", max(waits), "s", f"longest time from the planned arrival at a waypoint until the vehicle stays within {100 * NEAR:g} cm of it")

    def landing(self, out, t, true):
        landed = self.done and not self.lost
        out.metric("landed", int(landed), "", "1 when the vehicle found the ground and stopped its rotors")
        if landed:
            low = np.nonzero((t >= self.end) & (true[:, 2] < self.pad + 0.005))[0]
            hit = max(0, (low[0] if len(low) else -1) - 1)
            out.metric("landing_error", math.hypot(*(true[-1, :2] - self.last[:2])), "m", "true distance from the landing point at the end")
            out.metric("touchdown_speed", abs(self.log["vz"][hit]), "m/s", "true vertical speed just before the ground")
            out.metric("flight_time", self.down - self.calibrate, "s", "take-off to rotors off")
        elif not self.lost:
            out.warn("The run ended before the vehicle had landed.")

    def linear(self, axis_, time):
        """Unit step response of the linear design at evenly spaced times, by the exact solution of its state equation."""
        k = YAW if axis_ == 2 else 1.0
        wr, wa = self.wr * k, self.wa * k
        lag = max(self.lag, 1e-6)
        # States: angle, rate, torque over inertia. The input is the wanted angle, 1.
        A = np.array([[0, 1, 0, 0], [0, 0, 1, 0], [-wr * wa / lag, -wr / lag, -1 / lag, wr * wa / lag], [0, 0, 0, 0]])
        h = self.dt
        n = max(0, math.ceil(math.log2(max(1e-9, np.abs(A).sum(1).max() * h)))) + 1
        step = term = np.eye(4)
        for i in range(1, 16):
            term = term @ A * (h / 2**n / i)
            step = step + term
        for _ in range(n):
            step = step @ step
        x, out = np.array([0.0, 0, 0, 1]), np.zeros(len(time))
        for i in range(len(time)):
            out[i] = x[0]
            x = step @ x
        return out

    def response(self, t, out):
        """Compares the true angles after the first attitude step with the linear design."""
        from crimson_out import axis, line

        rpy = np.array(self.log["rpy"])
        at, goal = self.steps[0]
        until = self.steps[1][0] if len(self.steps) > 1 else math.inf
        i = np.nonzero((t >= at - self.dt / 2) & (t < until - self.dt / 2))[0]
        if len(i) < 3:
            out.warn("The run ends before the first attitude step has an answer.")
            return
        from_ = rpy[i[0]]
        move = [wrap(g - f) for g, f in zip(goal, from_)]
        k = int(np.argmax(np.abs(move)))
        y = np.unwrap(rpy[i, k]) - from_[k]
        time, model = t[i] - t[i[0]], self.linear(k, t[i])
        want = move[k] * model
        scale = max(abs(move[k]), float(np.abs(want).max()))
        out.plot(f"Step in {AXES[k]}", axis("Time after the step", "s"), axis("Angle", "rad"),
                 [line("simulated", time, y), line("linear design", time, want, "dashed"), line("wanted", [0, time[-1]], [move[k]] * 2, "dashed")])
        plot = []
        for j, name in enumerate(AXES):
            sent = np.array([(self.wanted(x) or [math.nan] * 3)[j] for x in t])
            plot += [line(name, t, rpy[:, j]), line(name + " wanted", t, sent, "dashed")]
        out.plot("Attitude", axis("Time", "s"), axis("Angle", "rad"), plot)
        out.metric("linear_step_error", float(np.abs(y - want).max() / scale), "", "largest difference between the simulated step and the linear design, as a share of the step (or of the design's largest excursion, if that is more)")

        def timing(a):
            if a.max() < 0.9:
                return None
            cut = lambda v: np.interp(v, a[:np.argmax(a >= v) + 1][-2:], time[:np.argmax(a >= v) + 1][-2:])  # noqa: E731
            return cut(0.9) - cut(0.1), max(0.0, a.max() - 1), time[int(a.argmax())]

        for name, a, what in (("step", y / move[k], "simulated"), ("linear", model, "linear design's")):
            r = timing(a)
            if r:
                out.metric(name + "_rise_time", r[0], "s", f"10 to 90 % rise time of the {what} step")
                out.metric(name + "_overshoot", r[1], "", f"overshoot of the {what} step as a share of it")
                out.metric(name + "_peak_time", r[2], "s", f"time of the {what} highest point")
