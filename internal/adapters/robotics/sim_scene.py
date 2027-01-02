"""The 3-D playback (op.Scene) of a simulation: shapes, poses, contacts, rays
and camera images at up to MAX_FRAMES times, kept to a few megabytes."""
import math

import mujoco
import numpy as np

MAX_FRAMES = 1500
MAX_POSES = 60000      # body poses in all frames together
MAX_CONTACTS = 40000   # contact points in all frames together
MAX_RAYS = 30000
MAX_PIXELS = 1500000
MAX_TRIANGLES = 60000  # of all meshes together

G = mujoco.mjtGeom
SHAPES = {G.mjGEOM_PLANE: ("plane", 2), G.mjGEOM_SPHERE: ("sphere", 1), G.mjGEOM_CAPSULE: ("capsule", 2),
          G.mjGEOM_ELLIPSOID: ("ellipsoid", 3), G.mjGEOM_CYLINDER: ("cylinder", 2), G.mjGEOM_BOX: ("box", 3), G.mjGEOM_MESH: ("mesh", 0)}
SHAPES = {int(k): v for k, v in SHAPES.items()}
MESH = int(G.mjGEOM_MESH)
J = mujoco.mjtJoint
JOINTS = {J.mjJNT_HINGE: "hinge", J.mjJNT_SLIDE: "slide", J.mjJNT_BALL: "ball", J.mjJNT_FREE: "free"}
JOINTS = {int(k): v for k, v in JOINTS.items()}


def nums(a, digits=6):
    a = np.round(np.asarray(a, dtype=float).ravel(), digits) + 0.0  # no -0
    return [x if math.isfinite(x) else None for x in a.tolist()]


def simplify(vert, tri, target):
    """Fewer triangles by merging vertices on a grid that is made coarser until
    target is met. For drawing only."""
    lo, span = vert.min(0), float(np.ptp(vert, axis=0).max()) or 1.0
    cells = max(4, int(math.sqrt(target)))
    while True:
        key = np.floor((vert - lo) / span * cells).astype(np.int64)
        _, first, index = np.unique(key[:, 0] * (cells + 1) ** 2 + key[:, 1] * (cells + 1) + key[:, 2], return_index=True, return_inverse=True)
        t = index.ravel()[tri]
        t = t[(t[:, 0] != t[:, 1]) & (t[:, 1] != t[:, 2]) & (t[:, 0] != t[:, 2])]
        t = np.unique(t, axis=0)
        if len(t) <= target or cells <= 4:
            return vert[first], t
        cells = int(cells * 0.8)


class Scene:
    def __init__(self, model, sensors, times, warn):
        """times: how many record frames there will be."""
        self.m, self.warn = model, warn
        self.moving = [i for i in range(model.nbody) if model.body_weldid[i] != 0]
        most = min(MAX_FRAMES, max(2, MAX_POSES // max(1, len(self.moving))))
        self.every = max(1, math.ceil((times - 1) / (most - 1)))
        self.frames = (times - 1) // self.every + 2
        self.time, self.pos, self.quat, self.q = [], [], [], []
        self.contact_index, self.contacts = [0], []
        self.lidars = [s for s in sensors.values() if s.type == "lidar"]
        self.rays = {s.name: {"stride": max(1, math.ceil(len(s.angles) * self.frames * len(self.lidars) / MAX_RAYS)), "index": [0], "seg": [], "hit": []} for s in self.lidars}
        self.cameras = {s.name: {"s": s, "times": [], "data": [], "last": -1.0} for s in sensors.values() if s.type == "depth"}
        self.image_every = {}
        for name, c in self.cameras.items():
            most = max(2, MAX_PIXELS // (len(self.cameras) * c["s"].shape[0] * c["s"].shape[1]))
            self.image_every[name] = max(1, math.ceil(self.frames / most))

    def due(self, record, last):
        return record % self.every == 0 or last

    def pose(self, t, d, q):
        self.time.append(t)
        self.pos.append(d.xpos[self.moving].copy())
        self.quat.append(d.xquat[self.moving].copy())
        self.q.append(q)
        for s in self.lidars:
            r = self.rays[s.name]
            if s.scan is not None:
                a, b, hit = s.scan
                b, hit = b[::r["stride"]], hit[::r["stride"]]
                r["seg"].append(np.column_stack([np.broadcast_to(a, b.shape), b]))
                r["hit"].append(hit.astype(int))
                r["index"].append(r["index"][-1] + len(b))
            else:
                r["index"].append(r["index"][-1])
        for name, c in self.cameras.items():
            s = c["s"]
            if s.value is not None and s.time > c["last"] and (len(self.time) - 1) % self.image_every[name] == 0:
                c["last"] = s.time
                far = s.cfg["maxRange"]
                img = np.nan_to_num(s.value, nan=far, posinf=far, neginf=0.0)
                c["times"].append(round(s.time, 6))
                c["data"].append(np.clip(np.round(img / far * 255), 0, 255).astype(int).ravel().tolist())

    def contact(self, points):
        """points: rows of position and world force of the frame just added."""
        self.contacts.append(points)

    def joint_list(self, effort, force):
        m, out = self.m, []
        q = np.array(self.q)
        for i in range(m.njnt):
            kind = JOINTS[int(m.jnt_type[i])]
            body = m.body(int(m.jnt_bodyid[i])).name
            j = {"name": m.joint(i).name or body + " joint", "type": kind, "body": body, "anchor": nums(m.jnt_pos[i]), "axis": nums(m.jnt_axis[i])}
            if kind in ("hinge", "slide"):
                j["q"] = nums(q[:, m.jnt_qposadr[i]])
                if m.jnt_limited[i]:
                    j["range"] = nums(m.jnt_range[i])
                if j["name"] in force:
                    j["force"] = nums(force[j["name"]], 5)
                    j["limit"] = round(effort[j["name"]], 6)
            out.append(j)
        return out

    def geoms(self):
        m = self.m
        by_body, total = {}, int(sum(m.mesh_facenum[m.geom_dataid[i]] for i in range(m.ngeom) if m.geom_type[i] == MESH))
        for i in range(m.ngeom):
            by_body.setdefault(int(m.geom_bodyid[i]), []).append(i)
        keep = min(1.0, MAX_TRIANGLES / total) if total else 1.0
        if keep < 1:
            self.warn(f"The meshes have {total} triangles; the 3-D view draws a simplified version. The simulation uses the full meshes.")
        out, skipped = {}, 0
        for body, ids in by_body.items():
            # Shapes that collide are seen too, except in MuJoCo's hidden
            # groups above 2. If a body has only those, they are all there is.
            roles = ["visual" if not (m.geom_contype[i] or m.geom_conaffinity[i]) else "collision" if m.geom_group[i] > 2 else "both" for i in ids]
            if all(r == "collision" for r in roles):
                roles = ["both"] * len(ids)
            out[body] = []
            for i, role in zip(ids, roles):
                shape = SHAPES.get(int(m.geom_type[i]))
                if shape is None:
                    skipped += 1
                    continue
                kind, n = shape
                rgba = m.geom_rgba[i]
                if m.geom_matid[i] >= 0 and np.allclose(rgba, 0.5 * np.array([1, 1, 1, 2])):
                    rgba = m.mat_rgba[m.geom_matid[i]]
                g = {"type": kind, "pos": nums(m.geom_pos[i]), "quat": nums(m.geom_quat[i]), "rgba": nums(rgba, 4),
                     "role": role}
                if n:
                    g["size"] = nums(m.geom_size[i][:n])
                else:
                    k = int(m.geom_dataid[i])
                    v = np.array(m.mesh_vert[m.mesh_vertadr[k]:m.mesh_vertadr[k] + m.mesh_vertnum[k]], dtype=float)
                    f = np.array(m.mesh_face[m.mesh_faceadr[k]:m.mesh_faceadr[k] + m.mesh_facenum[k]])
                    if keep < 1:
                        v, f = simplify(v, f, max(100, int(len(f) * keep)))
                    g["mesh"] = {"positions": nums(v), "triangles": f.ravel().tolist(), "unit": "m"}
                out[body].append(g)
        if skipped:
            self.warn(f"{skipped} shape(s) such as height fields are simulated but not drawn.")
        return out

    def view(self, d, bodies, effort, force, ctx):
        m = self.m
        pos, quat = np.array(self.pos), np.array(self.quat)
        geoms, out = self.geoms(), []
        moving = {b: k for k, b in enumerate(self.moving)}
        for i in range(m.nbody):
            name = m.body(i).name or ("world" if i == 0 else f"body {i}")
            b = {"name": name}
            if i:
                p = int(m.body_parentid[i])
                b["parent"] = m.body(p).name or ("world" if p == 0 else f"body {p}")
                b["mass"] = round(float(m.body_mass[i]), 9)
                b["inertia"] = [float(f"{v:.6g}") for v in m.body_inertia[i]]
                b["com"] = nums(m.body_ipos[i])
            info = bodies.get(name) or {}
            notes = {k: v for k, v in (("mass", info.get("massSource")), ("material", info.get("material"))) if v}
            if notes:
                b["info"] = notes
            k = moving.get(i)
            b["pos"] = nums(d.xpos[i] if k is None else pos[:, k])
            b["quat"] = nums(d.xquat[i] if k is None else quat[:, k])
            if geoms.get(i):
                b["geoms"] = geoms[i]
            out.append(b)
        s = {"unit": "m", "time": nums(self.time), "bodies": out}
        joints = self.joint_list(effort, force)
        if joints:
            s["joints"] = joints
        n = sum(len(c) for c in self.contacts)
        if n:
            most = max(1, MAX_CONTACTS // len(self.contacts)) if n > MAX_CONTACTS else n
            kept = [c if len(c) <= most else c[np.sort(np.argsort(-np.linalg.norm(c[:, 3:], axis=1), kind="stable")[:most])] for c in self.contacts]
            if n > MAX_CONTACTS:
                self.warn(f"Only the {most} strongest contact points of a frame are kept in the 3-D view.")
            s["contacts"] = {"index": np.concatenate([[0], np.cumsum([len(c) for c in kept])]).astype(int).tolist(), "points": nums(np.concatenate(kept), 4)}
        rays = [{"name": k, "index": r["index"], "segments": nums(np.concatenate(r["seg"]), 4), "hit": np.concatenate(r["hit"]).tolist()} for k, r in self.rays.items() if r["seg"]]
        images = [{"name": k, "width": c["s"].shape[1], "height": c["s"].shape[0], "times": c["times"], "data": c["data"], "min": 0, "max": c["s"].cfg["maxRange"], "unit": "m"}
                  for k, c in self.cameras.items() if c["data"]]
        for key, v in (("rays", rays), ("images", images), ("markers", ctx._markers), ("paths", ctx._paths)):
            if v:
                s[key] = v
        return {"type": "scene", "title": "Motion", "scene": s}


def contact_rows(m, d):
    """Position and world force (on the second body) of each contact point."""
    rows, f = [], np.zeros(6)
    for i in range(d.ncon):
        c = d.contact[i]
        if c.efc_address < 0:
            continue
        mujoco.mj_contactForce(m, d, i, f)
        rows.append(np.concatenate([c.pos, c.frame.reshape(3, 3).T @ f[:3]]))
    return np.array(rows).reshape(-1, 6)
