# Runs inside freecadcmd. Reads typed parameters from the JSON file named by
# CRIMSON_IN and writes a result to CRIMSON_OUT. Nothing from the parameters is
# ever evaluated as code, and no .FCStd document is opened.
import json
import math
import os
import sys
import traceback

import FreeCAD as App
import Import
import MeshPart
import Part

V = App.Vector
MAX_VIEW_TRIANGLES = 150000


class Bad(Exception):
    """A problem to show the user without a traceback."""


def progress(f, msg):
    print("@@progress %g %s" % (f, msg))
    sys.stdout.flush()


# --- building -------------------------------------------------------------

def primitive(p):
    """Returns a solid centred on x=y=0 and standing on z=0, with half extents."""
    k = p["kind"]
    if k == "box":
        w, d, h = p["width"], p["depth"], p["height"]
        return Part.makeBox(w, d, h, V(-w / 2, -d / 2, 0)), (w / 2, d / 2, h)
    if k == "cylinder":
        r, h = p["diameter"] / 2, p["height"]
        return Part.makeCylinder(r, h), (r, r, h)
    if k == "tube":
        r, ri, h = p["diameter"] / 2, p["inner_diameter"] / 2, p["height"]
        return Part.makeCylinder(r, h).cut(Part.makeCylinder(ri, h)), (r, r, h)
    if k == "sphere":
        r = p["diameter"] / 2
        return Part.makeSphere(r, V(0, 0, r)), (r, r, 2 * r)
    if k == "cone":
        r1, r2, h = p["diameter"] / 2, p.get("top_diameter", 0) / 2, p["height"]
        return Part.makeCone(r1, r2, h), (max(r1, r2), max(r1, r2), h)
    raise Bad("unknown kind " + str(k))


def shape_of(p):
    if p["kind"] == "step":
        s = read_step(p["file"])
        anchor_shift = V(0, 0, 0)
    else:
        s, (hx, hy, h) = primitive(p)
        anchor_shift = {"center": V(0, 0, -h / 2), "base": V(0, 0, 0), "corner": V(hx, hy, 0)}[p["anchor"]]
    s = Part.Compound([s])  # keep the inner placement and transform the whole
    x, y, z = p["position"]
    rx, ry, rz = p["rotation"]
    rot = App.Rotation(rz, ry, rx)  # turn about x, then y, then z (fixed axes)
    place = App.Placement(V(x, y, z), rot).multiply(App.Placement(anchor_shift, App.Rotation()))
    s.transformShape(place.toMatrix(), True)
    return s


def bracket(p):
    L, W, H, t = p["base_length"], p["width"], p["wall_height"], p["thickness"]
    r = p["fillet_radius"]
    prof = [V(0, 0, 0), V(L, 0, 0), V(L, 0, t), V(t + r, 0, t)]
    edges = [Part.makeLine(a, b) for a, b in zip(prof, prof[1:])]
    end = V(t, 0, t)
    if r > 0:
        c = V(t + r, 0, t + r)
        mid = c + V(-r * math.sqrt(0.5), 0, -r * math.sqrt(0.5))
        end = V(t, 0, t + r)
        edges.append(Part.Arc(prof[-1], mid, end).toShape())
    rest = [end, V(t, 0, H), V(0, 0, H), V(0, 0, 0)]
    edges += [Part.makeLine(a, b) for a, b in zip(rest, rest[1:])]
    s = Part.Face(Part.Wire(edges)).extrude(V(0, W, 0))
    for x, y in p["base_centers"]:
        s = s.cut(Part.makeCylinder(p["base_hole_diameter"] / 2, 3 * t, V(x, y, -t)))
    for y, z in p["wall_centers"]:
        s = s.cut(Part.makeCylinder(p["wall_hole_diameter"] / 2, 3 * t, V(-t, y, z), V(1, 0, 0)))
    return s


def features(p):
    out = None
    for i, f in enumerate(p["features"]):
        s = shape_of(f)
        if out is None:
            out = s
            continue
        out = {"add": out.fuse, "cut": out.cut, "intersect": out.common}[f["operation"]](s)
        if not out.Solids:
            raise Bad("nothing is left after feature %d (%s %s)" % (i + 1, f["operation"], f["kind"]))
    out = out.removeSplitter()
    r = p.get("fillet_radius", 0)
    if r > 0:
        edges = out.Edges
        if p["fillet_edges"] == "vertical":
            edges = [e for e in edges if isinstance(e.Curve, Part.Line) and abs(abs(e.Curve.Direction.z) - 1) < 1e-9]
        if not edges:
            raise Bad("there are no %s edges to fillet" % p["fillet_edges"])
        try:
            out = solid_of(out).makeFillet(r, edges)
        except Exception as e:
            raise Bad("a %g mm fillet does not fit these edges (%s)" % (r, e))
    return out


# --- reading --------------------------------------------------------------

def read_step(path):
    try:
        s = Part.read(path)
    except Exception as e:
        raise Bad("%s could not be read as STEP: %s" % (os.path.basename(path), first_line(e)))
    if s.isNull() or not s.Faces:
        raise Bad("%s holds no surfaces" % os.path.basename(path))
    return s


def first_line(e):
    return (str(e).strip().splitlines() or [type(e).__name__])[0]


def solid_of(s):
    return s.Solids[0] if len(s.Solids) == 1 else s


# --- measuring ------------------------------------------------------------

def mass_props(solids):
    """Volume, centroid and the inertia matrix about the centroid (density 1)."""
    vol = sum(s.Volume for s in solids)
    if vol <= 0:
        return 0.0, V(0, 0, 0), [[0.0] * 3 for _ in range(3)]
    c = V(0, 0, 0)
    for s in solids:
        c += s.CenterOfMass * (s.Volume / vol)
    I = [[0.0] * 3 for _ in range(3)]
    for s in solids:
        m = s.MatrixOfInertia
        a = [[m.A11, m.A12, m.A13], [m.A21, m.A22, m.A23], [m.A31, m.A32, m.A33]]
        d = s.CenterOfMass - c
        dv = (d.x, d.y, d.z)
        d2 = d.x * d.x + d.y * d.y + d.z * d.z
        for i in range(3):
            for j in range(3):
                I[i][j] += a[i][j] + s.Volume * ((d2 if i == j else 0) - dv[i] * dv[j])
    return vol, c, I


def cylinders(shape):
    """Groups cylindrical faces by axis and radius; says whether each is a hole."""
    groups = []
    for f in shape.Faces:
        s = f.Surface
        if not isinstance(s, Part.Cylinder):
            continue
        u0, u1, v0, v1 = f.ParameterRange
        pt, n = f.valueAt((u0 + u1) / 2, (v0 + v1) / 2), f.normalAt((u0 + u1) / 2, (v0 + v1) / 2)
        ax = V(s.Axis).normalize()
        if (ax.x, ax.y, ax.z) < (0, 0, 0):
            ax = ax * -1
        foot = s.Center - ax * (s.Center.dot(ax))
        radial = (pt - s.Center) - ax * ((pt - s.Center).dot(ax))
        concave = n.dot(radial) < 0
        for g in groups:
            if g["concave"] == concave and abs(g["r"] - s.Radius) < 1e-6 * max(1, s.Radius) and (g["axis"] - ax).Length < 1e-6 and (g["foot"] - foot).Length < 1e-4:
                g["sweep"] += (u1 - u0) * (v1 - v0)
                g["lo"], g["hi"] = min(g["lo"], pt.dot(ax) - (v1 - v0) / 2), max(g["hi"], pt.dot(ax) + (v1 - v0) / 2)
                break
        else:
            half = (v1 - v0) / 2
            groups.append({"r": s.Radius, "axis": ax, "foot": foot, "concave": concave, "sweep": (u1 - u0) * (v1 - v0), "lo": pt.dot(ax) - half, "hi": pt.dot(ax) + half})
    for g in groups:
        turn = g["sweep"] / max(1e-12, g["hi"] - g["lo"])
        full = turn > 2 * math.pi * 0.98
        g["turn"] = turn
        g["type"] = ("hole" if full else "fillet") if g["concave"] else ("boss" if full else "round")
        g["at"] = g["foot"] + g["axis"] * g["lo"]
    return groups


def metric(res, name, value, unit, desc):
    res["metrics"][name] = {"value": value, "unit": unit, "description": desc}


def report(res, shape, density, mass_from=None):
    """Metrics shared by every operation. mass_from is [(solids, density)]."""
    solids = shape.Solids
    bb = shape.optimalBoundingBox(False, False)
    for a, lo, hi in (("x", bb.XMin, bb.XMax), ("y", bb.YMin, bb.YMax), ("z", bb.ZMin, bb.ZMax)):
        metric(res, "size_" + a, hi - lo, "mm", "bounding box along " + a)
        metric(res, "min_" + a, lo, "mm", "lowest " + a)
    metric(res, "solids", len(solids), "", "number of solids")
    metric(res, "faces", len(shape.Faces), "", "number of faces")
    metric(res, "area", shape.Area, "mm^2", "surface area")
    metric(res, "valid", 1 if shape.isValid() else 0, "", "1 when the kernel's topology check passes")
    if not shape.isValid():
        res["warnings"].append("The geometry kernel reports topology errors in this shape; treat its measurements with care.")
    if not solids:
        res["warnings"].append("The file holds surfaces but no closed solid, so it has no volume or mass.")
        return
    parts = mass_from or [(solids, density)]
    vol = 0.0
    mass, com, I = 0.0, V(0, 0, 0), None
    props = []
    for ss, rho in parts:
        v, c, i = mass_props(ss)
        vol += v
        props.append((v * rho * 1e-9, c, [[x * rho * 1e-9 for x in row] for row in i]))
    mass = sum(m for m, _, _ in props)
    for m, c, _ in props:
        com += c * (m / mass)
    I = [[0.0] * 3 for _ in range(3)]
    for m, c, i in props:
        d = c - com
        dv, d2 = (d.x, d.y, d.z), d.Length ** 2
        for a in range(3):
            for b in range(3):
                I[a][b] += i[a][b] + m * ((d2 if a == b else 0) - dv[a] * dv[b])
    metric(res, "volume", vol, "mm^3", "volume of the solids")
    metric(res, "mass", mass, "kg", "volume times density")
    for a, c in zip("xyz", (com.x, com.y, com.z)):
        metric(res, "com_" + a, c, "mm", "centre of mass " + a)
    for n, a, b in (("ixx", 0, 0), ("iyy", 1, 1), ("izz", 2, 2), ("ixy", 0, 1), ("ixz", 0, 2), ("iyz", 1, 2)):
        metric(res, n, I[a][b], "kg*mm^2", "inertia matrix element about the centre of mass")


def report_cylinders(res, shape):
    cyl = cylinders(shape)
    holes = [g for g in cyl if g["type"] == "hole"]
    metric(res, "holes", len(holes), "", "full round holes found on the solid")
    if holes:
        metric(res, "hole_diameter_min", min(2 * g["r"] for g in holes), "mm", "smallest hole diameter measured on the solid")
        metric(res, "hole_diameter_max", max(2 * g["r"] for g in holes), "mm", "largest hole diameter measured on the solid")
    gaps = [(a["foot"] - b["foot"]).Length for i, a in enumerate(holes) for b in holes[i + 1:] if (a["axis"] - b["axis"]).Length < 1e-6]
    if gaps:
        metric(res, "hole_pitch_min", min(gaps), "mm", "smallest distance between parallel hole axes")
    f = [g["r"] for g in cyl if g["type"] == "fillet"]
    if f:
        metric(res, "fillet_radius_min", min(f), "mm", "smallest inside radius measured on the solid")
    if cyl:
        rows = [[g["type"], 2 * g["r"], g["hi"] - g["lo"], math.degrees(g["turn"]), g["at"].x, g["at"].y, g["at"].z, g["axis"].x, g["axis"].y, g["axis"].z] for g in cyl[:500]]
        cols = [("type", ""), ("diameter", "mm"), ("length", "mm"), ("sweep", "deg"), ("x", "mm"), ("y", "mm"), ("z", "mm"), ("axis x", ""), ("axis y", ""), ("axis z", "")]
        res["views"].append({"type": "table", "title": "Cylindrical faces", "table": {"columns": [{"name": n, "unit": u} for n, u in cols], "rows": [[clean(x) for x in r] for r in rows]}})
    return cyl


def clean(x):
    return round(x, 9) + 0.0 if isinstance(x, float) else x


# --- output ---------------------------------------------------------------

def mesh_view(title, shapes, tol, scalar=None):
    pos, tri, edge, val = [], [], [], []
    for i, s in enumerate(shapes):
        pts, facets = s.tessellate(tol)
        base = len(pos) // 3
        for q in pts:
            pos += [round(q.x, 6), round(q.y, 6), round(q.z, 6)]
        val += [i + 1] * len(pts)
        for f in facets:
            tri += [base + k for k in f]
        for e in s.Edges:
            if e.Degenerated:
                continue
            n = 2 if isinstance(e.Curve, Part.Line) else 25
            try:
                line = e.discretize(n)
            except Exception:
                continue
            b = len(pos) // 3
            for q in line:
                pos += [round(q.x, 6), round(q.y, 6), round(q.z, 6)]
            val += [i + 1] * len(line)
            for k in range(len(line) - 1):
                edge += [b + k, b + k + 1]
    if len(tri) // 3 > MAX_VIEW_TRIANGLES:
        return None
    m = {"positions": pos, "triangles": tri, "edges": edge, "unit": "mm"}
    if scalar:
        m["scalars"] = [{"name": scalar, "values": val}]
    return {"type": "mesh", "title": title, "mesh": m}


def add_mesh_view(res, title, shapes, tol, scalar=None):
    v = mesh_view(title, shapes, tol, scalar)
    for _ in range(3):
        if v:
            break
        tol *= 4
        v = mesh_view(title, shapes, tol, scalar)
    if v:
        res["views"].append(v)
    else:
        res["warnings"].append("The model has too many triangles to draw; open the exported files instead.")


def export(res, stem, named, tol, formats=("step", "stl", "glb")):
    doc = App.newDocument("crimson")
    objs = []
    for name, s in named:
        s.tessellate(tol)  # the glTF writer skips shapes without triangles
        o = doc.addObject("Part::Feature", "Part")
        o.Shape, o.Label = s, name
        objs.append(o)
    doc.recompute()
    if "step" in formats:
        Import.export(objs, stem + ".step")
        if abs(sum(s.Volume for s in Part.read(stem + ".step").Solids) - sum(x.Volume for _, s in named for x in s.Solids)) > 1e-6 * max(1.0, sum(s.Volume for _, s in named)):
            raise Bad("the exported STEP file does not read back with the same volume")
    if "glb" in formats:
        Import.export(objs, stem + ".glb")
        if os.path.getsize(stem + ".glb") < 500:
            raise Bad("FreeCAD wrote an empty glTF file")
    if "stl" in formats:
        whole = named[0][1] if len(named) == 1 else Part.Compound([s for _, s in named])
        m = MeshPart.meshFromShape(Shape=whole, LinearDeflection=tol, AngularDeflection=0.2)
        m.write(stem + ".stl")
        if m.CountFacets == 0:
            raise Bad("FreeCAD wrote an empty STL file")


# --- tasks ----------------------------------------------------------------

def task_bracket(p, res):
    s = solid_of(bracket(p))
    progress(0.4, "bracket built")
    report(res, s, p["density"])
    add_mesh_view(res, "Bracket", [s], p["tolerance"])
    cyl = report_cylinders(res, s)
    ends = {"base": [], "wall": []}
    for g in cyl:
        if g["type"] != "hole":
            continue
        if abs(g["axis"].z) > 0.99:
            x, y = g["foot"].x, g["foot"].y
            ends["base"].append((g["r"], min(p["base_length"] - x, y, p["width"] - y)))
        else:
            y, z = g["foot"].y, g["foot"].z
            ends["wall"].append((g["r"], min(p["wall_height"] - z, y, p["width"] - y)))
    ratios = [e / (2 * r) for v in ends.values() for r, e in v]
    if ratios:
        metric(res, "edge_distance_ratio", min(ratios), "", "smallest hole-centre-to-edge distance divided by the hole diameter")
    for k, v in ends.items():
        if v:
            metric(res, k + "_hole_diameter", max(2 * r for r, _ in v), "mm", "%s hole diameter measured on the solid" % k)
    progress(0.7, "exporting")
    export(res, "bracket", [("Bracket", s)], p["tolerance"])


def task_part(p, res):
    s = solid_of(features(p))
    progress(0.4, "part built")
    report(res, s, p["density"])
    add_mesh_view(res, "Part", [s], p["tolerance"])
    report_cylinders(res, s)
    progress(0.7, "exporting")
    export(res, "part", [("Part", s)], p["tolerance"])


def task_assembly(p, res):
    named, masses = [], []
    for q in p["parts"]:
        s = shape_of(q)
        named.append((q["name"], s))
        masses.append((s.Solids, q["density"]))
        if not s.Solids:
            raise Bad("part %s has no closed solid" % q["name"])
    whole = Part.Compound([s for _, s in named])
    report(res, whole, 0, masses)
    rows = []
    for (name, s), (ss, rho) in zip(named, masses):
        v, c, _ = mass_props(ss)
        rows.append([name, v, v * rho * 1e-9, c.x, c.y, c.z])
    res["views"].append({"type": "table", "title": "Parts", "table": {"columns": [{"name": n, "unit": u} for n, u in (("part", ""), ("volume", "mm^3"), ("mass", "kg"), ("x", "mm"), ("y", "mm"), ("z", "mm"))], "rows": [[clean(x) for x in r] for r in rows]}})
    progress(0.4, "checking interference")
    pairs, clash, total, gap = [], 0, 0.0, None
    for i, (na, a) in enumerate(named):
        for nb, b in named[i + 1:]:
            # The distance is between surfaces, so a part inside another looks
            # clear; only the common volume tells.
            d = a.distToShape(b)[0]
            v = sum(x.Volume for x in a.common(b).Solids) if a.BoundBox.intersect(b.BoundBox) else 0.0
            if v > 0:
                d = 0.0
            state = "clear"
            if v > p["interference_tolerance"]:
                clash, total, state = clash + 1, total + v, "interferes"
            elif d <= 1e-7:
                state = "touching"
            gap = d if gap is None else min(gap, d)
            pairs.append([na, nb, state, v, d])
    if pairs:
        metric(res, "interferences", clash, "", "pairs of parts that overlap by more than the tolerance")
        metric(res, "interference_volume", total, "mm^3", "summed overlap volume")
        metric(res, "clearance_min", gap, "mm", "smallest gap between any two parts")
        order = {"interferes": 0, "touching": 1, "clear": 2}
        pairs.sort(key=lambda r: (order[r[2]], r[4]))
        res["views"].append({"type": "table", "title": "Interference check", "table": {"columns": [{"name": "part"}, {"name": "other part"}, {"name": "result"}, {"name": "overlap", "unit": "mm^3"}, {"name": "gap", "unit": "mm"}], "rows": [[clean(x) for x in r] for r in pairs[:1000]]}})
    if clash:
        res["warnings"].append("%d pair(s) of parts overlap." % clash)
    tables, res["views"] = res["views"], []
    add_mesh_view(res, "Assembly", [s for _, s in named], p["tolerance"], "part number")
    res["views"] += tables
    progress(0.7, "exporting")
    export(res, "assembly", named, p["tolerance"])


def task_measure(p, res):
    s = read_step(p["file"])
    progress(0.3, "file read")
    report(res, s, p["density"])
    add_mesh_view(res, "Imported part", [s], p["tolerance"])
    report_cylinders(res, s)
    if p["convert"]:
        progress(0.7, "converting")
        export(res, "converted", [("Imported", s)], p["tolerance"], ("stl", "glb"))


def main():
    out = os.environ["CRIMSON_OUT"]
    with open(os.environ["CRIMSON_IN"]) as f:
        job = json.load(f)
    res = {"metrics": {}, "views": [], "warnings": []}
    code = 0
    try:
        globals()["task_" + job["task"]](job["params"], res)
    except Bad as e:
        res, code = {"error": str(e)}, 3
    except BaseException as e:
        traceback.print_exc()
        res, code = {"error": "FreeCAD: %s" % first_line(e)}, 3
    with open(out + ".tmp", "w") as f:
        json.dump(res, f)
    os.replace(out + ".tmp", out)
    sys.stdout.flush()
    sys.stderr.flush()
    os._exit(code)  # freecadcmd turns an uncaught exception into exit code 0


main()
