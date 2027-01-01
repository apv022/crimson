import numpy as np
from scipy import stats

from crimson_data import load
from crimson_out import axis, line, main


def run(p, out):
    table = load(p["file"])
    name = p.get("column") or next(iter(table.numeric), None)
    if name is None:
        raise ValueError("the file has no numeric column")
    name, unit, v = table.column(name)
    x = v[np.isfinite(v)]
    if len(x) < 2:
        raise ValueError(f"{name} has fewer than two numbers")
    if len(x) < len(v):
        out.warn(f"{len(v) - len(x)} value(s) are missing or not numbers and were left out")
    lo, hi = p.get("from"), p.get("to")
    lo, hi = x.min() if lo is None else lo, x.max() if hi is None else hi
    if lo == hi:
        lo, hi = lo - 0.5, hi + 0.5
    if not hi > lo:
        raise ValueError("the range is empty")
    if p["bins"]:
        edges = np.linspace(lo, hi, p["bins"] + 1)
    else:
        edges = np.histogram_bin_edges(x, bins="auto", range=(lo, hi))
        if len(edges) > 501:
            edges = np.linspace(lo, hi, 501)
    count, edges = np.histogram(x, edges)
    outside = len(x) - count.sum()
    if outside:
        out.warn(f"{outside} value(s) lie outside the range")
    mean, sd = x.mean(), x.std(ddof=1)
    out.metric("count", len(x), "", "values")
    out.metric("mean", mean, unit, "mean")
    out.metric("std", sd, unit, "sample standard deviation")
    out.metric("standard_error", sd / np.sqrt(len(x)), unit, "standard deviation of the mean")
    out.metric("median", np.median(x), unit, "median")
    if sd > 0:
        out.metric("skewness", stats.skew(x, bias=False) if len(x) > 2 else np.nan, "", "sample skewness, 0 for a symmetric distribution")
        out.metric("excess_kurtosis", stats.kurtosis(x, bias=False) if len(x) > 3 else np.nan, "", "sample excess kurtosis, 0 for a normal distribution")
        if 3 <= len(x) <= 5000:
            out.metric("normality_p", stats.shapiro(x).pvalue, "", "Shapiro-Wilk p-value; small means the values are unlikely to be normal")
        else:
            out.metric("normality_p", stats.normaltest(x).pvalue, "", "D'Agostino-Pearson p-value; small means the values are unlikely to be normal")
    out.metric("bins", len(count), "", "bins")
    # Outline of the bars.
    ox = np.repeat(edges, 2)
    oy = np.concatenate([[0], np.repeat(count, 2), [0]])
    series = [line("count", ox, oy)]
    if sd > 0:
        g = np.linspace(edges[0], edges[-1], 400)
        w = edges[1] - edges[0]
        series.append(line("normal with the same mean and deviation", g, len(x) * w * stats.norm.pdf(g, mean, sd), "dashed"))
    out.plot(f"Histogram of {name}", axis(name, unit), axis("count"), series)
    out.table("Bins", [("from", unit), ("to", unit), "count"], [[a, b, c] for a, b, c in zip(edges[:-1], edges[1:], count)])
    if sd > 0:
        s = np.sort(x)
        q = stats.norm.ppf((np.arange(1, len(s) + 1) - 0.375) / (len(s) + 0.25))
        out.plot("Normal probability plot", axis("normal quantile"), axis(name, unit), [line(name, q, s, "points"), line("normal", q[[0, -1]], mean + sd * q[[0, -1]], "dashed")])


if __name__ == "__main__":
    main(run)
