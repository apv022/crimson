"""Runs one user script for Crimson and reports its plots and variables.

Usage: python -u crimson_runner.py SCRIPT OUT_DIR

The script runs as __main__ with the project root as the working directory.
stdout/stderr stream straight to the workbench console. When it finishes
(or fails) the names it left behind are summarized in OUT_DIR/variables.json
and anything passed to crimson.plot() is written to OUT_DIR/signals.json.
"""
import json
import math
import os
import runpy
import sys
import traceback

script, out_dir = sys.argv[1], sys.argv[2]
helper_dir = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, helper_dir)
sys.path.insert(0, os.path.dirname(os.path.abspath(script)))

import crimson  # noqa: E402  (the helper module shipped next to this file)

MAX_POINTS = 200_000
SKIP_TYPES = ("module", "function", "builtin_function_or_method", "type", "method")


def numeric_series(value):
    """Return a list of floats for 1-D numeric data, else None."""
    try:
        import numpy as np  # optional
        if isinstance(value, np.ndarray):
            if value.ndim == 1 and value.size <= MAX_POINTS and np.issubdtype(value.dtype, np.number) and not np.iscomplexobj(value):
                return [float(v) for v in value]
            return None
    except ImportError:
        pass
    if isinstance(value, (list, tuple, range)) and 1 < len(value) <= MAX_POINTS:
        out = []
        for v in value:
            if isinstance(v, bool) or not isinstance(v, (int, float)):
                return None
            out.append(float(v))
        return out
    return None


def shape_of(value):
    shape = getattr(value, "shape", None)
    if isinstance(shape, tuple):
        return "×".join(str(s) for s in shape) or "scalar"
    try:
        return f"len {len(value)}"
    except TypeError:
        return ""


def summarize(name, value):
    kind = type(value).__name__
    try:
        text = repr(value)
    except Exception:
        text = f"<{kind}>"
    if len(text) > 160:
        text = text[:157] + "..."
    entry = {"name": name, "type": kind, "summary": text, "shape": shape_of(value)}
    data = numeric_series(value)
    if data is not None and all(math.isfinite(v) for v in data):
        entry["data"] = data
    elif isinstance(value, (int, float)) and not isinstance(value, bool) and math.isfinite(float(value)):
        entry["shape"] = "scalar"
    return entry


namespace = {}
status = 0
try:
    namespace = runpy.run_path(script, run_name="__main__")
except SystemExit as exit_:
    status = exit_.code if isinstance(exit_.code, int) else (0 if exit_.code is None else 1)
except KeyboardInterrupt:
    status = 130
except BaseException:
    traceback.print_exc()
    status = 1
    # Keep whatever the script defined before it failed.
    frame = None
    tb = sys.exc_info()[2]
    target = os.path.abspath(script)
    while tb is not None:
        if os.path.abspath(tb.tb_frame.f_code.co_filename) == target and tb.tb_frame.f_code.co_name == "<module>":
            frame = tb.tb_frame
        tb = tb.tb_next
    if frame is not None:
        namespace = dict(frame.f_globals)

variables = []
for name, value in list(namespace.items()):
    if name.startswith("_") or type(value).__name__ in SKIP_TYPES or value is crimson:
        continue
    try:
        variables.append(summarize(name, value))
    except Exception:
        pass
    if len(variables) >= 300:
        break

sys.stdout.flush()
sys.stderr.flush()
with open(os.path.join(out_dir, "variables.json"), "w") as handle:
    json.dump(variables, handle, allow_nan=False)
with open(os.path.join(out_dir, "signals.json"), "w") as handle:
    json.dump(crimson._signals, handle, allow_nan=False)
sys.exit(status)
