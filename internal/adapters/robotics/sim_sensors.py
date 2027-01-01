"""Sensor models: what an instrument would read, from the simulated state.

Each sensor has its own rate and its own random stream (from the seed and its
name), so adding one sensor does not change the noise of another.
"""
import math
import zlib

import mujoco
import numpy as np

S = mujoco.mjtSensor
SITE = mujoco.mjtObj.mjOBJ_SITE
TWO_PI = 2 * math.pi
NORMALS = "normal:" in (mujoco.mj_multiRay.__doc__ or "")


def cast(model, data, origin, dirs, exclude, reach):
    """Distances along unit rays from one point, inf where nothing is hit."""
    n = len(dirs)
    geom, dist = np.zeros(n, np.int32), np.zeros(n)
    kw = {"normal": None} if NORMALS else {}
    mujoco.mj_multiRay(m=model, d=data, pnt=origin, vec=dirs.ravel(), geomgroup=None, flg_static=1,
                       bodyexclude=exclude, geomid=geom, dist=dist, nray=n, cutoff=reach, **kw)
    dist[(dist < 0) | (dist > reach)] = math.inf
    return dist


class Sensor:
    def __init__(self, cfg, seed):
        self.cfg, self.name, self.type = cfg, cfg["name"], cfg["type"]
        self.joint, self.body = cfg.get("joint"), cfg.get("body")
        self.rng = np.random.default_rng([seed, 1, zlib.crc32(self.name.encode())])
        self.time, self.new = -1.0, False
        self.value = None
        self.n = 0
        self.sq = None

    def get(self, key):
        return self.cfg.get(key) or 0.0

    def site_name(self):
        return "sensor:" + self.name

    def attach(self, spec):
        """Adds what the model needs for this sensor, before it is compiled."""

    def bind(self, model, data, joints):
        self.m, self.d = model, data
        if self.body:
            self.id = mujoco.mj_name2id(model, mujoco.mjtObj.mjOBJ_BODY, self.body)
            if self.id < 0:
                raise ValueError(f"sensor {self.name!r}: the model has no body {self.body!r}")
            self.site = mujoco.mj_name2id(model, SITE, self.site_name())
            if self.site < 0:
                raise ValueError(f"sensor {self.name!r}: its site is missing from the compiled model")

    def slot(self, suffix):
        s = self.m.sensor(f"crimson:{suffix}:{self.name}")
        a = int(s.adr[0])
        return slice(a, a + int(s.dim[0]))

    def noisy(self, v, sigma):
        return v + sigma * self.rng.standard_normal(np.shape(v)) if sigma else v

    def sample(self, t):
        true, value = self.read()
        self.time, self.new, self.value = t, True, value
        if true is not None:
            e = np.atleast_1d(np.asarray(self.flat(value)) - np.asarray(self.flat(true)))
            self.sq = e * e if self.sq is None else self.sq + e * e
            self.n += 1
            self.true = true

    def flat(self, v):
        """The reading as a list of numbers, named by channels."""
        return v

    channels = []  # (label, unit, group)


class Encoder(Sensor):
    def bind(self, model, data, joints):
        super().bind(model, data, joints)
        if self.joint not in joints:
            raise ValueError(f"sensor {self.name!r}: the model has no hinge or slide joint {self.joint!r}")
        j = joints[self.joint]
        self.adr = j.qpos
        self.res = TWO_PI / self.cfg["countsPerRev"] if self.get("countsPerRev") else self.get("resolution")
        self.channels = [(self.name, j.unit, "encoder " + j.unit)]

    def read(self):
        q = float(self.d.qpos[self.adr])
        return q, (round(q / self.res) * self.res if self.res else q)

    def flat(self, v):
        return [v]


class Imu(Sensor):
    def attach(self, spec):
        for suffix, kind in (("gyro", S.mjSENS_GYRO), ("accel", S.mjSENS_ACCELEROMETER)):
            spec.add_sensor(name=f"crimson:{suffix}:{self.name}", type=kind, objtype=SITE, objname=self.site_name())

    def bind(self, model, data, joints):
        super().bind(model, data, joints)
        self.g, self.a = self.slot("gyro"), self.slot("accel")
        self.channels = [(f"{self.name} gyro {c}", "rad/s", "gyro") for c in "xyz"] + [(f"{self.name} accel {c}", "m/s^2", "accel") for c in "xyz"]

    def read(self):
        g, a = self.d.sensordata[self.g].copy(), self.d.sensordata[self.a].copy()
        return {"gyro": g, "accel": a}, {"gyro": self.noisy(g, self.get("gyroNoise")) + self.get("gyroBias"),
                                         "accel": self.noisy(a, self.get("accelNoise")) + self.get("accelBias")}

    def flat(self, v):
        return np.concatenate([v["gyro"], v["accel"]])


class ForceTorque(Sensor):
    def attach(self, spec):
        for suffix, kind in (("force", S.mjSENS_FORCE), ("torque", S.mjSENS_TORQUE)):
            spec.add_sensor(name=f"crimson:{suffix}:{self.name}", type=kind, objtype=SITE, objname=self.site_name())

    def bind(self, model, data, joints):
        super().bind(model, data, joints)
        self.f, self.t = self.slot("force"), self.slot("torque")
        self.channels = [(f"{self.name} F{c}", "N", "force") for c in "xyz"] + [(f"{self.name} M{c}", "N*m", "moment") for c in "xyz"]

    def read(self):
        f, t = self.d.sensordata[self.f].copy(), self.d.sensordata[self.t].copy()
        return {"force": f, "torque": t}, {"force": self.noisy(f, self.get("noiseForce")), "torque": self.noisy(t, self.get("noiseTorque"))}

    def flat(self, v):
        return np.concatenate([v["force"], v["torque"]])


class Gps(Sensor):
    def bind(self, model, data, joints):
        super().bind(model, data, joints)
        self.sigma = np.array([self.get("noise"), self.get("noise"), self.get("verticalNoise")])
        self.channels = [(f"{self.name} {c}", "m", "gps") for c in "xyz"]

    def read(self):
        p = self.d.site_xpos[self.site].copy()
        return p, p + self.sigma * self.rng.standard_normal(3)


class Barometer(Sensor):
    def bind(self, model, data, joints):
        super().bind(model, data, joints)
        self.channels = [(self.name, "m", "altitude")]

    def read(self):
        z = float(self.d.site_xpos[self.site][2])
        return z, float(self.noisy(z, self.get("noise"))) + self.get("bias")

    def flat(self, v):
        return [v]


class Lidar(Sensor):
    """Rays in the site's x-y plane, centred on +x."""

    def __init__(self, cfg, seed):
        super().__init__(cfg, seed)
        n, fov = int(cfg["rays"]), cfg["fov"]
        if not 1 <= n <= 10000:
            raise ValueError(f"sensor {self.name!r}: rays must be 1 to 10000")
        if fov >= TWO_PI - 1e-9:  # a full turn: the last ray must not repeat the first
            self.angles = -math.pi + TWO_PI * np.arange(n) / n
        else:
            self.angles = np.linspace(-fov / 2, fov / 2, n) if n > 1 else np.zeros(1)
        self.local = np.column_stack([np.cos(self.angles), np.sin(self.angles), np.zeros(n)])

    def bind(self, model, data, joints):
        super().bind(model, data, joints)
        self.channels = [(f"{self.name} nearest", "m", "range")]
        self.scan = None

    def read(self):
        d = self.d
        origin, far = d.site_xpos[self.site].copy(), self.cfg["maxRange"]
        dirs = self.local @ d.site_xmat[self.site].reshape(3, 3).T
        true = cast(self.m, d, origin, dirs, self.id, far)
        hit = np.isfinite(true)
        self.scan = (origin, origin + dirs * np.where(hit, true, far)[:, None], hit)
        r = true.copy()
        if self.get("noise"):
            r += self.get("noise") * self.rng.standard_normal(len(r))
            r[r > far] = math.inf
        r[r < self.get("minRange")] = -math.inf
        if self.get("dropout"):
            r[self.rng.random(len(r)) < self.cfg["dropout"]] = math.nan
        both = hit & np.isfinite(r)
        self.sq = (self.sq if self.sq is not None else np.zeros(1)) + np.sum((r[both] - true[both]) ** 2)
        self.n += int(both.sum())
        self.truth = true
        return None, r

    def flat(self, v):
        good = v[np.isfinite(v)]
        return [float(good.min()) if len(good) else math.nan]


class Depth(Sensor):
    """Pinhole camera: looks along the site's +x with +z up. A pixel holds the
    distance along the optical axis, as depth cameras report it."""

    def __init__(self, cfg, seed):
        super().__init__(cfg, seed)
        w, h = int(cfg["width"]), int(cfg["height"])
        if not (1 <= w <= 1280 and 1 <= h <= 1024 and w * h <= 640 * 480):
            raise ValueError(f"sensor {self.name!r}: the depth image must be at most 640 x 480 pixels")
        self.shape = (h, w)
        f = h / 2 / math.tan(cfg["fovy"] / 2)  # pixels
        y = (w / 2 - 0.5 - np.arange(w)) / f
        z = (h / 2 - 0.5 - np.arange(h)) / f
        yy, zz = np.meshgrid(y, z)
        v = np.column_stack([np.ones(w * h), yy.ravel(), zz.ravel()])
        self.cos = 1 / np.linalg.norm(v, axis=1)
        self.local = v * self.cos[:, None]

    def bind(self, model, data, joints):
        super().bind(model, data, joints)
        self.channels = [(f"{self.name} nearest", "m", "range")]

    def read(self):
        d, far = self.d, self.cfg["maxRange"]
        dirs = self.local @ d.site_xmat[self.site].reshape(3, 3).T
        true = cast(self.m, d, d.site_xpos[self.site].copy(), dirs, self.id, far / float(self.cos.min())) * self.cos
        true[true > far] = math.inf
        r = self.noisy(true, self.get("noise"))
        both = np.isfinite(true)
        self.sq = (self.sq if self.sq is not None else np.zeros(1)) + np.sum((r[both] - true[both]) ** 2)
        self.n += int(both.sum())
        self.truth = true.reshape(self.shape)
        return None, r.reshape(self.shape)

    def flat(self, v):
        good = v[np.isfinite(v)]
        return [float(good.min()) if len(good) else math.nan]


KINDS = {"encoder": Encoder, "imu": Imu, "force-torque": ForceTorque, "gps": Gps, "barometer": Barometer, "lidar": Lidar, "depth": Depth}


def build(cfgs, seed):
    out = {}
    for c in cfgs or []:
        if c["type"] not in KINDS:
            raise ValueError(f"sensor {c['name']!r}: unknown type {c['type']!r}")
        if c["name"] in out or c["name"] == "truth":
            raise ValueError(f"a sensor cannot be named {c['name']!r}" + ("" if c["name"] == "truth" else " twice"))
        out[c["name"]] = KINDS[c["type"]](c, seed)
    return out
