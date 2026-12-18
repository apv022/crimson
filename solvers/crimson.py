"""Tiny helper available to scripts run from the Crimson workbench.

    import crimson
    crimson.plot(t, y, label="response", unit="V")

Plots appear in the workbench's plot pane and are saved with the run.
Outside Crimson the calls are harmless no-ops that just collect data.
"""
import math

_signals = []


def _floats(values, name):
    try:
        import numpy as np  # optional
        if isinstance(values, np.ndarray):
            values = values.ravel().tolist()
    except ImportError:
        pass
    out = []
    for v in values:
        f = float(v)
        out.append(f if math.isfinite(f) else None)
    if not out:
        raise ValueError(f"crimson.plot: {name} is empty")
    return out


def plot(x, y=None, label=None, unit="", xlabel="x", xunit=""):
    """Add a line to the run's plot. With one argument, x is the index."""
    if y is None:
        y = x
        x = range(len(_floats(y, "y")))
        xlabel = "index"
    xs = _floats(x, "x")
    ys = _floats(y, "y")
    if len(xs) != len(ys):
        raise ValueError(f"crimson.plot: x has {len(xs)} points but y has {len(ys)}")
    keep = [(a, b) for a, b in zip(xs, ys) if a is not None and b is not None]
    _signals.append({
        "label": label or f"series {len(_signals) + 1}",
        "unit": unit,
        "xlabel": xlabel,
        "xunit": xunit,
        "time": [a for a, _ in keep],
        "values": [b for _, b in keep],
    })


def metric(name, value):
    """Print a named scalar in a form the console highlights."""
    print(f"[crimson] {name} = {value}")
