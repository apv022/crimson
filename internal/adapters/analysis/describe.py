import re

import numpy as np

from crimson_data import finite_pairs, load
from crimson_out import axis, line, main


def key(name):
    """A metric name from a column name."""
    s = re.sub(r"\W+", "_", name.strip().lower(), flags=re.ASCII).strip("_")
    return s or "column"


def pick(table, wanted):
    if wanted:
        return [table.column(c)[0] for c in wanted]
    return list(table.numeric)


def run(p, out):
    table = load(p["file"])
    out.metric("rows", table.rows, "", "data rows")
    out.metric("columns", len(table.names), "", "columns")
    out.metric("numeric_columns", len(table.numeric), "", "columns that hold numbers")
    if table.skipped:
        out.warn(f"{table.skipped} row(s) with the wrong number of columns were skipped")
    names = pick(table, p["columns"])
    if not names:
        raise ValueError("the file has no numeric column")
    rows = []
    used = {}
    for n in names:
        unit = table.units[table.names.index(n)]
        v = table.numeric[n]
        ok = v[np.isfinite(v)]
        gone = len(v) - len(ok)
        if not len(ok):
            rows.append([n, unit, 0, gone] + [None] * 7)
            continue
        q = np.percentile(ok, [25, 50, 75])
        sd = ok.std(ddof=1) if len(ok) > 1 else np.nan
        rows.append([n, unit, len(ok), gone, ok.mean(), sd, ok.min(), *q, ok.max()])
        k = key(n)
        while k in used:
            k += "_2"
        used[k] = n
        if len(used) <= 30:
            out.metric(f"{k}_mean", ok.mean(), unit, f"mean of {n}")
            out.metric(f"{k}_std", sd, unit, f"sample standard deviation of {n}")
            out.metric(f"{k}_min", ok.min(), unit, f"smallest {n}")
            out.metric(f"{k}_max", ok.max(), unit, f"largest {n}")
            out.metric(f"{k}_median", q[1], unit, f"median of {n}")
        if gone:
            out.warn(f"{n}: {gone} value(s) are missing or not numbers and were left out")
    out.table("Summary", ["column", "unit", "values", "missing", "mean", "standard deviation", "minimum", "lower quartile", "median", "upper quartile", "maximum"], rows)
    out.table("First rows", [(n, u) for n, u in zip(table.names, table.units)], [[c[i] if c[i] != "" else None for c in table.raw] for i in range(min(20, table.rows))])
    if p.get("x"):
        xn, xu, x = table.column(p["x"])
    else:
        xn, xu, x = "row", "", np.arange(1, table.rows + 1, dtype=float)
    groups = {}
    for n in names:
        if n != xn:
            groups.setdefault(table.units[table.names.index(n)], []).append(n)
    for unit, items in list(groups.items())[:8]:
        series = []
        for n in items[:12]:
            (a, b), _ = finite_pairs(x, table.numeric[n])
            series.append(line(n, a, b))
        label = items[0] if len(items) == 1 else "value"
        out.plot(f"{', '.join(items[:3])}{' and more' if len(items) > 3 else ''} against {xn}", axis(xn, xu), axis(label, unit), series)
    if 2 <= len(names) <= 60:
        a = np.column_stack([table.numeric[n] for n in names])
        a = a[np.isfinite(a).all(axis=1)]
        if len(a) > 2:
            with np.errstate(all="ignore"):
                c = np.corrcoef(a, rowvar=False)
            out.table("Correlation", ["column", *names], [[n, *c[i]] for i, n in enumerate(names)])
            if len(names) == 2:
                out.metric("correlation", c[0, 1], "", f"Pearson correlation of {names[0]} and {names[1]}")


if __name__ == "__main__":
    main(run)
