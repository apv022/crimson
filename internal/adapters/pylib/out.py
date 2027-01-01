"""Builds the JSON result an operation returns (see internal/op/result.go)."""
import json
import math
import sys


def clean(v):
    """Plain JSON numbers; NaN and infinities become null."""
    if v is None or isinstance(v, (str, bool, int)):
        return v
    try:
        f = float(v)
    except (TypeError, ValueError):
        return str(v)
    return f if math.isfinite(f) else None


def numbers(a):
    import numpy as np
    a = np.asarray(a, dtype=float).ravel()
    if np.isfinite(a).all():
        return a.tolist()
    return [x if math.isfinite(x) else None for x in a.tolist()]


def thin(x, y, limit=20000):
    """Keep at most about limit points, with each bucket's extremes."""
    import numpy as np
    x, y = np.asarray(x, dtype=float), np.asarray(y, dtype=float)
    if len(x) <= limit:
        return x, y
    edges = np.linspace(0, len(x), limit // 2 + 1).astype(int)
    keep = {0, len(x) - 1}
    for a, b in zip(edges[:-1], edges[1:]):
        part = y[a:b]
        if np.isfinite(part).any():
            keep.add(a + int(np.nanargmin(part)))
            keep.add(a + int(np.nanargmax(part)))
        else:
            keep.add(a)
    i = np.array(sorted(keep))
    return x[i], y[i]


def line(name, x, y, style="", axis="", unit=""):
    x, y = thin(x, y)
    s = {"name": name, "x": numbers(x), "y": numbers(y)}
    for k, v in (("style", style), ("axis", axis), ("unit", unit)):
        if v:
            s[k] = v
    return s


def axis(label="", unit="", log=False):
    a = {"label": label}
    if unit:
        a["unit"] = unit
    if log:
        a["log"] = True
    return a


class Out:
    """Collects metrics, views and notes, then writes them."""

    def __init__(self, path):
        self.path = path
        self.r = {"metrics": {}, "views": [], "warnings": [], "assumptions": [], "diagnostics": []}

    def metric(self, name, value, unit="", description=""):
        m = {"value": clean(value)}
        if unit:
            m["unit"] = unit
        if description:
            m["description"] = description
        self.r["metrics"][name] = m

    def text_metric(self, name, text, description=""):
        self.r["metrics"][name] = {"value": None, "text": str(text)[:500], "description": description}

    def plot(self, title, x, y, series, y2=None, equal=False):
        p = {"x": x, "y": y, "series": series}
        if y2:
            p["y2"] = y2
        if equal:
            p["equal"] = True
        self.r["views"].append({"type": "plot", "title": title, "plot": p})

    def table(self, title, columns, rows):
        cols = [{"name": c} if isinstance(c, str) else ({"name": c[0], "unit": c[1]} if c[1] else {"name": c[0]}) for c in columns]
        self.r["views"].append({"type": "table", "title": title, "table": {"columns": cols, "rows": [[clean(v) for v in row] for row in rows]}})

    def field(self, title, values, x0, y0, dx, dy, name, unit="", xunit=""):
        import numpy as np
        a = np.asarray(values, dtype=float)
        self.r["views"].append({"type": "field", "title": title, "field": {
            "nx": a.shape[1], "ny": a.shape[0], "x0": x0, "y0": y0, "dx": dx, "dy": dy,
            "values": numbers(a), "name": name, "unit": unit, "xunit": xunit}})

    def text(self, title, text):
        self.r["views"].append({"type": "text", "title": title, "text": text})

    def warn(self, text):
        if text not in self.r["warnings"]:
            self.r["warnings"].append(text)

    def assume(self, text):
        if text not in self.r["assumptions"]:
            self.r["assumptions"].append(text)

    def write(self):
        with open(self.path, "w", encoding="utf-8") as f:
            f.write(json.dumps(self.r, allow_nan=False))  # dumps uses the C encoder, dump does not


def show_matrix(out, title, a, name="value"):
    """Draw a matrix as a grid with row 1 at the top."""
    import numpy as np
    a = np.asarray(a, dtype=float)
    if min(a.shape) < 2:
        return
    si, sj = -(-a.shape[0] // 200), -(-a.shape[1] // 200)
    if si > 1 or sj > 1:
        title += " (every %d rows, %d columns)" % (si, sj)
    b = a[::si, ::sj]
    out.field(title, b[::-1], 1, -float((b.shape[0] - 1) * si + 1), float(sj), float(si), name)


def write_csv(path, columns, arrays):
    """Save columns next to the run as a downloadable file."""
    import csv
    import numpy as np
    arrays = [np.asarray(a) for a in arrays]
    with open(path, "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(columns)
        for row in zip(*[a.tolist() for a in arrays]):
            w.writerow(row)


class Params(dict):
    """Parameters; one that was left empty reads as None."""

    def __missing__(self, key):
        return None


def main(run):
    """Run an adapter script: run(params, out). Expected problems become a
    diagnostic that the workbench shows as the error."""
    import warnings
    warnings.simplefilter("ignore")
    with open(sys.argv[1], encoding="utf-8") as f:
        params = Params(json.load(f))
    out = Out(sys.argv[2])
    try:
        run(params, out)
    except (ValueError, ArithmeticError, KeyError, MemoryError) as err:
        msg = str(err) or type(err).__name__
        if isinstance(err, KeyError):
            msg = "missing " + msg
        if isinstance(err, MemoryError):
            msg = "not enough memory for a problem of this size"
        print("error: " + msg)
        out.r["diagnostics"] = [{"severity": "error", "message": msg}]
        out.write()
        sys.exit(3)
    out.write()
