"""Reads CSV and JSON tables. The content is data only; nothing in it runs."""
import csv
import io
import json
import math
import re

MAX_BYTES = 200 << 20
UNIT = re.compile(r"^(.*?)\s*[\[(]\s*([^\])]*)\s*[\])]\s*$")


class Table:
    """Columns by name. numeric holds the columns that are numbers."""

    def __init__(self, names, units, columns, skipped=0):
        import numpy as np
        self.names, self.units, self.raw = names, units, columns
        self.rows = len(columns[0]) if columns else 0
        self.skipped = skipped
        self.numeric = {}
        for name, col in zip(names, columns):
            vals, bad, seen = np.empty(len(col)), 0, 0
            for i, c in enumerate(col):
                if c is None or c == "":
                    vals[i] = math.nan
                    continue
                seen += 1
                try:
                    vals[i] = float(c)
                except (TypeError, ValueError):
                    vals[i] = math.nan
                    bad += str(c).strip().lower() not in ("na", "n/a", "null", "none", "-", "nan")
            if seen and bad <= 0.02 * seen:
                self.numeric[name] = vals

    def find(self, ref, what="column"):
        """A column's name from its name, its name with unit, or its number."""
        ref = str(ref).strip()
        if ref in self.names:
            return ref
        for n, u in zip(self.names, self.units):
            if u and ref in (f"{n} [{u}]", f"{n} ({u})"):
                return n
        low = [n for n in self.names if n.lower() == ref.lower()]
        if len(low) == 1:
            return low[0]
        if ref.isdigit() and 1 <= int(ref) <= len(self.names):
            return self.names[int(ref) - 1]
        raise ValueError(f"there is no {what} {ref!r} (columns: {', '.join(self.names[:40])})")

    def column(self, ref, what="column"):
        """name, unit and values of a numeric column."""
        name = self.find(ref, what)
        if name not in self.numeric:
            raise ValueError(f"column {name!r} is not numeric")
        return name, self.units[self.names.index(name)], self.numeric[name]


def split_header(text):
    m = UNIT.match(text.strip())
    return (m.group(1).strip() or text.strip(), m.group(2).strip()) if m and m.group(1).strip() else (text.strip(), "")


def is_number(s):
    try:
        float(s)
        return True
    except (TypeError, ValueError):
        return False


def finish(headers, columns, skipped=0):
    names, units = [], []
    for i, h in enumerate(headers):
        n, u = split_header(str(h))
        n = n or f"column {i + 1}"
        base, k = n, 2
        while n in names:
            n, k = f"{base} {k}", k + 1
        names.append(n)
        units.append(u)
    if not names or not columns or not columns[0]:
        raise ValueError("the file has no data rows")
    return Table(names, units, columns, skipped)


def load(path):
    """Read a table from a .json or a delimited text file."""
    with open(path, "rb") as f:
        raw = f.read(MAX_BYTES + 1)
    if len(raw) > MAX_BYTES:
        raise ValueError("the file is larger than 200 MB")
    text = raw.decode("utf-8-sig", errors="replace")
    if path.lower().endswith(".json"):
        return load_json(text)
    return load_csv(text)


def load_json(text):
    try:
        data = json.loads(text)
    except RecursionError:
        raise ValueError("the JSON is nested too deeply") from None
    if isinstance(data, dict):
        lists = {k: v for k, v in data.items() if isinstance(v, list)}
        if len(lists) == 1 and next(iter(lists.values())) and isinstance(next(iter(lists.values()))[0], dict):
            data = next(iter(lists.values()))
        elif lists and len({len(v) for v in lists.values()}) == 1:
            return finish(list(lists), [scalars(v) for v in lists.values()])
        else:
            raise ValueError("the JSON must be a list of records, or an object of equally long lists")
    if not isinstance(data, list) or not data:
        raise ValueError("the JSON has no records")
    if all(isinstance(r, dict) for r in data):
        keys = []
        for r in data:
            for k in r:
                if k not in keys:
                    keys.append(k)
            if len(keys) > 2000:
                raise ValueError("the JSON has too many fields")
        return finish(keys, [scalars([r.get(k) for r in data]) for k in keys])
    if all(isinstance(r, list) for r in data):
        n = max(len(r) for r in data)
        return finish([f"column {i + 1}" for i in range(n)], [scalars([r[i] if i < len(r) else None for r in data]) for i in range(n)])
    return finish(["value"], [scalars(data)])


def scalars(values):
    return [v if v is None or isinstance(v, (int, float, str)) else json.dumps(v) for v in values]


def load_csv(text):
    lines = [ln for ln in text.splitlines() if ln.strip() and not ln.lstrip().startswith(("#", "%"))]
    if not lines:
        raise ValueError("the file is empty")
    counts = {d: min(ln.count(d) for ln in lines[:20]) for d in ("\t", ";", ",")}
    delim = max(counts, key=counts.get)
    if counts[delim] == 0:
        delim = " " if len(lines[-1].split()) > 1 else ","
    if delim == " ":
        rows = [ln.split() for ln in lines]
    else:
        try:
            rows = list(csv.reader(io.StringIO("\n".join(lines)), delimiter=delim, skipinitialspace=True))
        except csv.Error as err:
            raise ValueError(f"the file is not valid CSV: {err}") from None
    decimal_comma = delim == ";" and "," in "".join(lines[1:20]) and "." not in "".join(lines[1:20])
    head = rows[0]
    has_header = not all(is_number(c.replace(",", ".") if decimal_comma else c) for c in head if c.strip())
    headers = head if has_header else [f"column {i + 1}" for i in range(len(head))]
    body = rows[1:] if has_header else rows
    width = len(headers)
    if width > 5000:
        raise ValueError("the file has more than 5000 columns")
    while width > 1 and has_header and not headers[-1].strip() and all(len(r) < width or not r[width - 1].strip() for r in body):
        width -= 1
        headers = headers[:width]
    good = [r for r in body if len(r) >= width or (len(r) > 1 or width == 1)]
    skipped = len(body) - len(good)
    columns = []
    for i in range(width):
        col = [r[i].strip() if i < len(r) else "" for r in good]
        if decimal_comma:
            col = [c.replace(",", ".") for c in col]
        columns.append(col)
    return finish(headers, columns, skipped)


def load_matrix(path, what="matrix"):
    """A purely numeric table as a 2D array."""
    import numpy as np
    t = load(path)
    bad = [n for n in t.names if n not in t.numeric]
    if bad:
        raise ValueError(f"{what}: column {bad[0]!r} is not numeric")
    a = np.column_stack([t.numeric[n] for n in t.names])
    if not np.isfinite(a).all():
        i, j = np.argwhere(~np.isfinite(a))[0]
        raise ValueError(f"{what}: row {i + 1}, column {j + 1} is empty or not a number")
    return a


def finite_pairs(*arrays):
    """Drop rows where any array is not finite; returns arrays and the count."""
    import numpy as np
    keep = np.logical_and.reduce([np.isfinite(a) for a in arrays])
    return [a[keep] for a in arrays], int((~keep).sum())
