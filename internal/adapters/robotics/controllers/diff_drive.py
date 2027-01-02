"""Drives a robot with two driven wheels.

Control object:

    {"type": "diff-drive", "rate": "100 Hz",
     "left": "left_wheel", "right": "right_wheel",     actuators; positive turns roll forwards
     "wheel_radius": "4 cm", "track": "20 cm",         what the robot believes
     "mode": "waypoints",                              or "cruise" or "voltage"
     "waypoints": [["1 m", "0 m"], ["1 m", "2 m"]], "arrive": "10 cm",
     "max_speed": "0.4 m/s", "max_turn_rate": 2.5, "max_accel": "0.5 m/s^2",
     "kp": 0.3, "ki": 3,                               wheel speed loop: V/(rad/s), V/rad
     "gyro_weight": 0.98, "calibrate": "1 s",          heading: share of the gyro; standstill that measures its bias
     "clearance": "20 cm", "lookahead": "80 cm",       lidar avoidance: half width and length of the free lane
     "bumper": {"width": "27 cm", "reach": "17 cm"},   never drives forwards with anything in this box ahead of the lidar
     "voltage": {"left": 6, "right": 6}, "start": 0,   mode "voltage": open loop, in V, from that time
     "settle": "1 s"}                                  the last part of the run is averaged for steady_* metrics

"cruise" holds the estimated starting heading at max_speed.

What is estimated, and from what:

- Distance: wheel encoders times the believed wheel radius.
- Heading: the gyro's z rate minus the bias seen while standing still, mixed
  with the yaw rate that the encoders give. Nothing measures the heading
  itself, so its error grows with time. That is what odometry does.
- Position: dead reckoning from a known start pose. The lidar is used only to
  steer around things, not to correct the position (this is not SLAM).

Avoidance looks at the latest scan alone: of many directions it takes the one
closest to the waypoint whose lane is free. It has no memory and no map, so a
dead end can trap it. The bumper is what keeps it from touching anything there:
it slows down and stops for what is straight ahead, wherever it wants to go. The
lidar sees only what its plane crosses and only as often as it scans, so nothing
lower than it and nothing fast is avoided.
"""
import math

import mujoco
import numpy as np
from base import quat_to_rpy, wrap

HEADING = 3.0  # 1/s, turn rate per heading error in "cruise"
FIELDS = {"type", "rate", "state", "left", "right", "wheel_radius", "track", "mode", "waypoints", "arrive", "max_speed", "max_turn_rate",
          "max_accel", "kp", "ki", "gyro_weight", "calibrate", "clearance", "lookahead", "voltage", "start", "settle", "bumper"}


def number(v, what, low=-math.inf):
    if isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v) or v < low:
        raise ValueError(f"diff-drive: {what} must be a number{'' if low == -math.inf else f' of at least {low:g}'}, got {v!r}")
    return float(v)


class Wheel:
    """One wheel: its encoder, and a PI loop on its speed."""

    def __init__(self, ctx, name, side, kp, ki):
        if name not in ctx.actuators or not ctx.actuators[name].joint:
            raise ValueError(f'diff-drive: "{side}" must name an actuator on the {side} wheel\'s joint, got {name!r}')
        self.act = ctx.actuators[name]
        self.joint = self.act.joint
        self.encoder = ctx.encoder_of(self.joint)
        if self.encoder is None:
            raise ValueError(f"diff-drive: the {side} wheel {self.joint!r} has no encoder")
        self.dt, self.kp, self.ki = ctx.control_dt, kp, ki
        self.last, self.speed, self.sum, self.step = None, 0.0, 0.0, 0.0

    def read(self, obs):
        q = obs[self.encoder]
        self.step = 0.0 if self.last is None else q - self.last
        self.last = q
        self.speed += (self.step - self.speed * self.dt) / (3 * self.dt)  # two-sample filter

    def drive(self, want):
        err = want - self.speed
        v = self.act.command_for(0.0, want) + self.kp * err + self.ki * (self.sum + err * self.dt)
        if abs(v) <= self.act.limit or err * v < 0:
            self.sum += err * self.dt
        return v


class Controller:
    def __init__(self, ctx):
        self.ctx, cfg = ctx, ctx.cfg
        unknown = set(cfg) - FIELDS
        if unknown:
            raise ValueError(f"diff-drive: unknown field {sorted(unknown)[0]!r}")
        if cfg.get("state") == "truth":
            raise ValueError('diff-drive: "state": "truth" is not supported; its point is the odometry')
        self.mode = cfg.get("mode", "waypoints")
        if self.mode not in ("waypoints", "cruise", "voltage"):
            raise ValueError(f'diff-drive: mode {self.mode!r} is not "waypoints", "cruise" or "voltage"')
        self.dt = ctx.control_dt
        self.radius = number(cfg.get("wheel_radius"), "wheel_radius", 1e-6)
        self.track = number(cfg.get("track"), "track", 1e-6)
        kp, ki = number(cfg.get("kp", 0), "kp", 0), number(cfg.get("ki", 0), "ki", 0)
        self.left, self.right = (Wheel(ctx, cfg.get(s), s, kp, ki) for s in ("left", "right"))
        self.settle = number(cfg.get("settle", 1), "settle", 0)
        if self.mode == "voltage":
            volts = cfg.get("voltage") or {}
            self.volts = [number(volts.get(s), f"voltage of {s}") for s in ("left", "right")]
            self.start = number(cfg.get("start", 0), "start", 0)
        else:
            self.vmax = number(cfg.get("max_speed"), "max_speed", 1e-6)
            self.wmax = number(cfg.get("max_turn_rate"), "max_turn_rate", 1e-6)
            self.accel = number(cfg.get("max_accel"), "max_accel", 1e-6)
        self.base = self.root_of(self.left.joint)
        self.imu = next((s.name for s in ctx.sensors.values() if s.type == "imu"), None)
        self.lidar = next((s.name for s in ctx.sensors.values() if s.type == "lidar"), None)
        self.weight = number(cfg.get("gyro_weight", 0.98 if self.imu else 0), "gyro_weight", 0)
        if self.weight > 1 or self.weight and self.imu is None:
            raise ValueError("diff-drive: gyro_weight is a share from 0 to 1 and needs an imu sensor")
        self.calibrate = number(cfg.get("calibrate", 0), "calibrate", 0)
        self.bias, self.samples = 0.0, []
        self.goals = []
        if self.mode == "waypoints":
            self.goals = [np.array([number(c, f"waypoint {i + 1}") for c in w]) for i, w in enumerate(cfg.get("waypoints") or []) if self.pair(w, i)]
            if not self.goals:
                raise ValueError("diff-drive: give at least one waypoint [x, y]")
            self.arrive = number(cfg.get("arrive"), "arrive", 1e-6)
            if self.lidar:
                self.half = number(cfg.get("clearance"), "clearance", 1e-6)
                self.look = number(cfg.get("lookahead"), "lookahead", 1e-6)
        box = cfg.get("bumper")
        if box is not None:
            if not isinstance(box, dict) or set(box) != {"width", "reach"} or self.lidar is None:
                raise ValueError('diff-drive: bumper needs {"width": a length, "reach": a length} and a lidar sensor')
            self.bumper = number(box["width"], "width of bumper", 1e-6) / 2, number(box["reach"], "reach of bumper", 1e-6)
        else:
            self.bumper = None
        # Dead reckoning starts from a surveyed pose.
        p = ctx.truth.pos(self.base)
        self.pose = [float(p[0]), float(p[1]), float(quat_to_rpy(ctx.truth.quat(self.base))[2])]
        self.start_pose, self.start_xyz = list(self.pose), p
        ctx.assume("The robot knows its starting pose exactly; from there its position is dead reckoning and drifts.")
        self.reached, self.times, self.v, self.w, self.turn = 0, [], 0.0, 0.0, 0.0
        self.log = {k: [] for k in ("t", "est", "true", "gap", "wheels")}
        self.solids()
        for i, g in enumerate(self.goals):
            ctx.markers(f"waypoint {i + 1}", [g[0], g[1], 0.02], 0.04)
        if self.goals:
            ctx.path("straight lines between the waypoints", [[*self.start_pose[:2], 0.01]] + [[*g, 0.01] for g in self.goals])

    @staticmethod
    def pair(w, i):
        if not isinstance(w, list) or len(w) != 2:
            raise ValueError(f"diff-drive: waypoint {i + 1} must be [x, y]")
        return True

    def root_of(self, joint):
        m = self.ctx.model
        b = int(m.jnt_bodyid[self.ctx.joints[joint].id])
        while m.body_parentid[b]:
            b = int(m.body_parentid[b])
        return m.body(b).name

    def solids(self):
        """Shapes of the robot and of everything else but the floor, for the true clearance."""
        m = self.ctx.model
        root = m.body(self.base).id
        solid = [g for g in range(m.ngeom) if m.geom_contype[g] or m.geom_conaffinity[g]]
        self.own = [g for g in solid if m.body_rootid[m.geom_bodyid[g]] == root]
        self.others = [g for g in solid if m.body_rootid[m.geom_bodyid[g]] != root and m.geom_type[g] != mujoco.mjtGeom.mjGEOM_PLANE]
        self.clock = 0

    def clearance(self):
        """True distance between the robot and the nearest thing, as placed at the start."""
        c = self.ctx
        c.set_state({}, bodies={self.base: (c.truth.pos(self.base), c.truth.quat(self.base))})
        return min((mujoco.mj_geomDistance(c.model, c.data, a, b, 5.0, None) for a in self.own for b in self.others), default=math.inf)

    def estimate(self, t, obs):
        for w in (self.left, self.right):
            w.read(obs)
        dl, dr = self.left.step * self.radius, self.right.step * self.radius
        ahead, turn = (dl + dr) / 2, (dr - dl) / self.track
        if self.weight:
            rate = float(obs[self.imu]["gyro"][2])
            if t < self.calibrate:
                self.samples.append(rate)
                self.bias = sum(self.samples) / len(self.samples)
                rate = self.bias  # standing still: no turn
            turn = self.weight * (rate - self.bias) * (self.dt if self.log["t"] else 0) + (1 - self.weight) * turn
        x, y, h = self.pose
        self.pose = [x + ahead * math.cos(h + turn / 2), y + ahead * math.sin(h + turn / 2), h + turn]

    def points(self, scan):
        """Where the scan hit something, x ahead of the lidar and y to its left."""
        s = self.ctx.sensors[self.lidar]
        r = np.array(scan, dtype=float)
        low = s.cfg.get("minRange", 0.0)
        gone = np.isnan(r)
        if gone.any():  # a lost ray counts as its nearest neighbour
            both = np.fmin(np.roll(r, 1), np.roll(r, -1))
            r[gone] = np.where(np.isnan(both[gone]), low, both[gone])
        r[r == -np.inf] = low
        hit = np.isfinite(r)
        return r[hit] * np.cos(s.angles[hit]), r[hit] * np.sin(s.angles[hit])

    def lanes(self, x, y):
        """Directions (rad from straight ahead) and how far each lane is free."""
        ways = np.radians(np.arange(-120, 121, 5))
        c, n = np.cos(ways)[:, None], np.sin(ways)[:, None]
        along, side = c * x + n * y, np.abs(c * y - n * x)
        blocked = (along > 0) & (side < self.half)
        return ways, np.where(blocked, along, np.inf).min(1, initial=np.inf)

    def steer(self, obs):
        """Wanted speed and turn rate towards the current waypoint."""
        x, y, h = self.pose
        while self.goals[self.reached:]:
            d = self.goals[self.reached] - (x, y)
            away = float(np.hypot(*d))
            if away > self.arrive:
                break
            self.reached += 1
            self.times.append(self.ctx.now)
        else:
            return 0.0, 0.0
        way = wrap(math.atan2(d[1], d[0]) - h)
        free = math.inf
        if self.lidar:
            px, py = self.points(obs[self.lidar])
            ways, open_to = self.lanes(px, py)
            need = min(away, self.look)
            short = np.clip(need - open_to, 0, None) / self.look
            k = int(np.argmin(np.abs(ways - way) + 6 * short + 0.3 * np.abs(ways - self.turn)))
            if short[k] > 0 or abs(ways[k] - way) > math.radians(4):
                way = float(ways[k])
            free = float(open_to[k])
            self.turn = way
        turn = max(-self.wmax, min(self.wmax, 2.5 * way))
        v = self.vmax * max(0.0, math.cos(way)) ** 2
        v = min(v, math.sqrt(2 * self.accel * 0.5 * away) + 0.05, max(0.05, 0.8 * (free - 0.1)))
        if self.bumper:
            half, reach = self.bumper
            v = min(v, max(0.0, 2 * float(np.min(px[(px > 0) & (np.abs(py) < half)], initial=np.inf) - reach)))
        return v, turn

    def update(self, t, obs):
        self.estimate(t, obs)
        if self.mode == "voltage":
            cmd = self.volts if t >= self.start - 1e-12 else (0.0, 0.0)
        else:
            if t < self.calibrate:
                v = turn = 0.0
            elif self.mode == "cruise":
                v, turn = self.vmax, max(-self.wmax, min(self.wmax, HEADING * wrap(self.start_pose[2] - self.pose[2])))
            else:
                v, turn = self.steer(obs)
            step = self.accel * self.dt
            self.v += max(-2 * step, min(step, v - self.v))
            spin = 8 * self.dt  # rad/s^2, the most the turn rate may change
            self.w += max(-spin, min(spin, turn - self.w))
            cmd = [w.drive((self.v + s * self.w * self.track / 2) / self.radius) for w, s in ((self.left, -1), (self.right, 1))]
        truth, log = self.ctx.truth, self.log
        p = truth.pos(self.base)
        log["t"].append(t)
        log["est"].append(list(self.pose))
        log["true"].append([p[0], p[1], quat_to_rpy(truth.quat(self.base))[2]])
        log["wheels"].append([truth.qd(self.left.joint), truth.qd(self.right.joint)])
        if self.clock % max(1, round(0.05 / self.dt)) == 0 and self.others:
            log["gap"].append((t, self.clearance()))
        self.clock += 1
        return {self.left.act.name: cmd[0], self.right.act.name: cmd[1]}

    def finish(self, out):
        from crimson_out import axis, line

        t, est, true = (np.array(self.log[k]) for k in ("t", "est", "true"))
        true[:, 2] = np.unwrap(true[:, 2])
        T, drift = axis("Time", "s"), np.hypot(est[:, 0] - true[:, 0], est[:, 1] - true[:, 1])
        turn = (est[:, 2] - true[:, 2] + math.pi) % (2 * math.pi) - math.pi
        gone = float(np.hypot(*np.diff(true[:, :2], axis=0).T).sum())
        lines = [line("true", true[:, 0], true[:, 1]), line("odometry", est[:, 0], est[:, 1], "dashed")]
        if self.goals:
            lines.append(line("waypoints", [g[0] for g in self.goals], [g[1] for g in self.goals], "points"))
        out.plot("Course from above", axis("x", "m"), axis("y", "m"), lines, equal=True)
        out.plot("Odometry drift", T, axis("Distance between estimate and truth", "m"), [line("position", t, drift)])
        out.plot("Heading error", T, axis("Estimate minus truth", "rad"), [line("heading", t, turn)])
        self.ctx.path("true path", np.column_stack([true[:, :2], np.full(len(t), 0.015)]), (0.85, 0.33, 0.20, 1))
        self.ctx.path("odometry", np.column_stack([est[:, :2], np.full(len(t), 0.015)]), (0.25, 0.45, 0.75, 1))
        out.metric("distance_travelled", gone, "m", "true length of the path")
        out.metric("odometry_drift", drift[-1], "m", "distance between the estimated and the true position at the end")
        out.metric("odometry_drift_max", drift.max(), "m", "largest distance between the estimated and the true position")
        out.metric("heading_drift", abs(turn[-1]), "rad", "size of the heading error at the end")
        if gone > 0.1:
            out.metric("odometry_drift_share", drift[-1] / gone, "", "drift at the end over the distance travelled")
        if self.log["gap"]:
            g = np.array(self.log["gap"])
            out.plot("Distance to the nearest object", T, axis("True clearance", "m"), [line("clearance", g[:, 0], g[:, 1])])
            out.metric("min_clearance", g[:, 1].min(), "m", "smallest true distance between the robot and any object or wall (20 readings a second)")
        late = t >= self.ctx.duration - self.settle
        if self.mode != "waypoints" and late.sum() > 2:
            span = t[late][-1] - t[late][0]
            step = float(np.hypot(*np.diff(true[late][:, :2], axis=0).T).sum())
            wheels = np.array(self.log["wheels"])[late].mean(0) * self.radius
            believed = wheels.mean(), (wheels[1] - wheels[0]) / self.track
            out.metric("steady_wheel_speed", np.array(self.log["wheels"])[late].mean(), "rad/s", f"mean true speed of the two wheels over the last {self.settle:g} s")
            out.metric("steady_speed", step / span, "m/s", f"mean true ground speed over the last {self.settle:g} s")
            out.metric("steady_turn_rate", (true[late][-1, 2] - true[late][0, 2]) / span, "rad/s", f"mean true turn rate over the last {self.settle:g} s")
            if believed[0] > 1e-3:
                out.metric("steady_speed_ratio", step / span / believed[0], "", "true ground speed over what rolling wheels give: radius times their mean speed")
            if abs(believed[1]) > 1e-3:
                out.metric("steady_turn_ratio", (true[late][-1, 2] - true[late][0, 2]) / span / believed[1], "", "true turn rate over what rolling wheels give: radius times their difference over the track")
                out.metric("steady_radius", abs(step / (true[late][-1, 2] - true[late][0, 2])), "m", "radius of the true circle")
        if self.mode == "cruise":
            x, y, h = self.start_pose
            out.metric("lateral_drift", abs(-(true[-1, 0] - x) * math.sin(h) + (true[-1, 1] - y) * math.cos(h)), "m", "true distance from the straight line at the end")
            far = np.hypot(true[:, 0] - x, true[:, 1] - y)
            pick = far > far[-1] / 3
            if drift[-1] > 1e-4 and (drift[pick] > 0).all():
                out.metric("odometry_drift_growth", float(np.polyfit(np.log(far[pick]), np.log(drift[pick]), 1)[0]), "", "power of the distance with which the drift grows: 1 for a wrong scale, 2 for a wrong heading rate")
        if self.goals:
            away = float(np.hypot(*(true[-1, :2] - self.goals[-1])))
            out.metric("waypoints_reached", self.reached, "", f"waypoints reached by the robot's own estimate, of {len(self.goals)}")
            out.metric("final_goal_error", away, "m", "true distance to the last waypoint at the end")
            if self.reached == len(self.goals):
                out.metric("course_time", self.times[-1], "s", "time at which the last waypoint was reached")
            else:
                out.warn(f"The robot reached only {self.reached} of {len(self.goals)} waypoints.")
