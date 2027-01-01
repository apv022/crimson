"""Loads or generates a uniformly sampled signal."""
import numpy as np

import crimson_expr as ex
from crimson_data import load


def get(p, out):
    """name, unit, sampling rate, time and values of the signal."""
    if p.get("file"):
        table = load(p["file"])
        tcol = str(p.get("time_column") or "").strip()
        ycol = str(p.get("column") or "").strip()
        if not tcol:
            named = [n for n in table.numeric if n.lower() in ("t", "time", "time_s", "seconds")]
            tcol = named[0] if named else ""
        if not tcol:
            if not p.get("rate"):
                raise ValueError("name the time column or give the sampling rate")
            out.assume(f"The file has no time column; the samples are {1 / p['rate']:g} s apart, from the sampling rate given.")
        if not ycol:
            rest = [n for n in table.numeric if n != (table.find(tcol) if tcol else None)]
            if not rest:
                raise ValueError("the file has no signal column")
            ycol = rest[0]
        name, unit, y = table.column(ycol)
        if tcol:
            _, tu, t = table.column(tcol, "time column")
            scale = {"": 1.0, "s": 1.0, "ms": 1e-3, "us": 1e-6, "µs": 1e-6, "ns": 1e-9, "min": 60.0, "h": 3600.0}.get(tu)
            if scale is None:
                raise ValueError(f"the time column has the unit {tu!r}; use s, ms, us, ns, min or h")
            t = t * scale
        else:
            t = np.arange(len(y)) / p["rate"]
        keep = np.isfinite(t) & np.isfinite(y)
        if not keep.all():
            out.warn(f"{int((~keep).sum())} row(s) without a number were filled in by interpolation")
            t, y = t[keep], y[keep]
        if len(t) < 8:
            raise ValueError("the signal needs at least 8 samples")
        d = np.diff(t)
        if (d <= 0).any():
            raise ValueError("the time column must increase from row to row")
        dt = (t[-1] - t[0]) / (len(t) - 1) if keep.all() else np.median(d)
        jitter = np.abs(d - dt).max() / dt
        if jitter > 0.01 or not keep.all():
            grid = np.arange(int((t[-1] - t[0]) / np.median(d)) + 1) * np.median(d) + t[0]
            y, t, dt = np.interp(grid, t, y), grid, np.median(d)
            if jitter > 0.01:
                out.warn(f"the samples are not evenly spaced (up to {100 * jitter:.0f} % off); the signal was interpolated onto an even grid, which distorts high frequencies")
        return name, unit, 1 / dt, t, y
    rate = p.get("rate")
    if not rate:
        raise ValueError("give the sampling rate")
    n = int(round(p["duration"] * rate))
    if not 8 <= n <= 5_000_000:
        raise ValueError("the signal needs between 8 and 5 million samples (duration times sampling rate)")
    t = np.arange(n) / rate
    consts = p["constants"]
    y = np.broadcast_to(np.asarray(ex.Function(p["signal"], set(consts) | {"t"})({**consts, "t": t}), dtype=float), t.shape).copy()
    if not np.isfinite(y).all():
        raise ValueError("the signal is not finite everywhere")
    return "signal", "", rate, t, y
