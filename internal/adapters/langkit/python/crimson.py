"""Helper available to Python code run by Crimson.

    import crimson
    crimson.plot(t, y, label="response", unit="V", xlabel="time", xunit="s")
    crimson.metric("peak", max(y), "V")
    crimson.table("Runs", ["n", "error"], [[10, 0.1], [20, 0.02]])

Plots with the same title share one chart. Metrics can be checked and swept.
Matplotlib figures are picked up on their own.
"""
import base64
import io
import math

MAX_POINTS = 200_000
MAX_IMAGE = 4 << 20

_views = []
_metrics = {}


def _floats(values, name):
    try:
        import numpy as np
        values = np.ma.filled(np.ma.asarray(values, dtype=float), math.nan).ravel().tolist()
    except ImportError:
        pass
    out = []
    for v in values:
        f = float(v)
        out.append(f if math.isfinite(f) else None)
    if not out:
        raise ValueError(f"crimson.plot: {name} is empty")
    if len(out) > MAX_POINTS:
        step = -(-len(out) // MAX_POINTS)
        out = out[::step]
    return out


def plot(x, y=None, label=None, unit="", xlabel="x", xunit="", title="Plot", ylabel="", style="", logx=False, logy=False):
    """Add a curve. With one argument, x is the index."""
    if y is None:
        y, xlabel = x, "index"
        x = range(len(_floats(y, "y")))
    xs, ys = _floats(x, "x"), _floats(y, "y")
    if len(xs) != len(ys):
        raise ValueError(f"crimson.plot: x has {len(xs)} points but y has {len(ys)}")
    view = next((v for v in _views if v["type"] == "plot" and v["title"] == title), None)
    if view is None:
        view = {"type": "plot", "title": str(title), "plot": {"x": {"label": xlabel, "unit": xunit, "log": bool(logx)},
                "y": {"label": ylabel or label or "", "unit": unit, "log": bool(logy)}, "series": []}}
        _views.append(view)
    series = view["plot"]["series"]
    s = {"name": str(label or f"series {len(series) + 1}"), "x": xs, "y": ys}
    if unit != view["plot"]["y"]["unit"]:
        s["unit"] = unit
    if style:
        s["style"] = style
    series.append(s)
    if len(series) > 1 and not ylabel:
        view["plot"]["y"]["label"] = ""


def metric(name, value, unit="", description=""):
    """Report a named result that checks, sweeps and comparisons can use."""
    if isinstance(value, str):
        _metrics[str(name)] = {"value": None, "text": value, "description": description}
    else:
        v = float(value)
        _metrics[str(name)] = {"value": v if math.isfinite(v) else None, "unit": unit, "description": description}
    print(f"[crimson] {name} = {value}{' ' + unit if unit else ''}")


def table(title, columns, rows):
    """Show a table. A column may be a (name, unit) pair."""
    cols = [{"name": str(c[0]), "unit": str(c[1])} if isinstance(c, (tuple, list)) else {"name": str(c)} for c in columns]
    _views.append({"type": "table", "title": str(title), "table": {"columns": cols, "rows": [[_cell(v) for v in r] for r in rows][:10000]}})


def _cell(v):
    if v is None or isinstance(v, (str, bool, int)):
        return v
    try:
        f = float(v)
    except (TypeError, ValueError):
        return str(v)
    return f if math.isfinite(f) else None


def _take():
    """Views and metrics since the last call."""
    views, metrics = list(_views), dict(_metrics)
    _views.clear()
    _metrics.clear()
    return views, metrics


def _native(ax):
    """An axes made only of lines and point clouds as a Crimson plot."""
    from matplotlib.collections import PathCollection
    from matplotlib.lines import Line2D
    if getattr(ax, "name", "") != "rectilinear" or ax.images or ax.patches or ax.texts:
        return None
    if ax.get_xscale() not in ("linear", "log") or ax.get_yscale() not in ("linear", "log"):
        return None
    if any(not isinstance(c, PathCollection) for c in ax.collections) or ax.containers:
        return None
    import numpy as np
    series, total = [], 0
    for i, art in enumerate(list(ax.lines) + list(ax.collections)):
        if isinstance(art, Line2D):
            if art.get_transform() != ax.transData:
                return None  # axvline and friends
            x, y = art.get_xdata(orig=False), art.get_ydata(orig=False)
            points = art.get_linestyle() in ("None", "", " ")
            style = "points" if points else ("dashed" if art.get_linestyle() in ("--", ":", "-.") else "line")
        else:
            off = np.ma.asarray(art.get_offsets())
            x, y, style = off[:, 0], off[:, 1], "points"
        if len(x) == 0:
            continue
        total += len(x)
        name = str(art.get_label())
        series.append({"name": f"series {i + 1}" if name.startswith("_") else name, "x": _floats(x, "x"), "y": _floats(y, "y"), "style": style})
    if not series or total > MAX_POINTS:
        return None
    return {"x": {"label": ax.get_xlabel(), "log": ax.get_xscale() == "log"}, "y": {"label": ax.get_ylabel(), "log": ax.get_yscale() == "log"}, "series": series}


def _figures(sink):
    """Turn open matplotlib figures into views and close them. sink(name, png)
    stores a picture and returns what View.file should say."""
    import sys
    plt = sys.modules.get("matplotlib.pyplot")
    if plt is None:
        return []
    views = []
    for num in plt.get_fignums()[:20]:
        fig = plt.figure(num)
        head = fig._suptitle.get_text() if getattr(fig, "_suptitle", None) else ""
        native = [_native(ax) for ax in fig.axes]
        buf = io.BytesIO()
        fig.savefig(buf, format="png", dpi=110, bbox_inches="tight")
        if native and all(native) and len(native) <= 8:
            sink(f"figure-{num}.png", buf.getvalue())
            for i, (ax, p) in enumerate(zip(fig.axes, native)):
                title = ax.get_title() or head or f"Figure {num}" + (f", part {i + 1}" if len(native) > 1 else "")
                views.append({"type": "plot", "title": title, "plot": p})
        elif native:
            title = head or next((ax.get_title() for ax in fig.axes if ax.get_title()), "") or f"Figure {num}"
            views.append({"type": "image", "title": title, "file": sink(f"figure-{num}.png", buf.getvalue())})
        plt.close(fig)
    return views


def _data_uri(_name, png):
    if len(png) > MAX_IMAGE:
        raise ValueError("the figure is larger than 4 MB")
    return "data:image/png;base64," + base64.b64encode(png).decode("ascii")


def _variables(ns, hide=()):
    """Summaries of the names a program left behind."""
    out = []
    for name, value in list(ns.items()):
        kind = type(value).__name__
        if name.startswith("_") or name in hide or kind in ("module", "function", "builtin_function_or_method", "type", "method", "ufunc", "ABCMeta"):
            continue
        try:
            shape = getattr(value, "shape", None)
            if isinstance(shape, tuple):
                size = "×".join(str(s) for s in shape) or "scalar"
            elif hasattr(value, "__len__"):
                size = f"len {len(value)}"
            else:
                size = ""
            big = isinstance(value, (list, tuple, dict, set)) and len(value) > 1000
            text = f"<{kind} with {len(value)} items>" if big else (repr(value[:200]) if isinstance(value, (str, bytes)) else repr(value))
            text = " ".join(text.split())
        except Exception as err:
            size, text = "", f"<{kind}: {type(err).__name__}>"
        out.append({"name": name, "type": kind, "shape": size, "summary": text if len(text) <= 160 else text[:157] + "..."})
        if len(out) >= 300:
            break
    return out
