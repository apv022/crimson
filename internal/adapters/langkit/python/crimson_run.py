"""Runs one script for Crimson: crimson_run.py SCRIPT RESULT.json

The script runs as __main__ from the current folder. Its output streams to
the log; metrics, plots and figures go to RESULT.json.
"""
import json
import os
import sys
import traceback
import types

here = os.path.dirname(os.path.abspath(__file__))
import crimson  # noqa: E402

script, out_path = sys.argv[1], os.path.abspath(sys.argv[2])
start = os.getcwd()
sys.argv = [script]
sys.path[0] = os.path.dirname(os.path.abspath(script))
sys.path.append(here)


def sink(name, png):
    folder = os.path.join(start, "figures")
    os.makedirs(folder, exist_ok=True)
    with open(os.path.join(folder, name), "wb") as f:
        f.write(png)
    return "figures/" + name


diagnostics, status = [], 0
module = types.ModuleType("__main__")
module.__file__ = script
sys.modules["__main__"] = module
try:
    with open(script, "rb") as f:
        code = compile(f.read(), script, "exec")
    exec(code, module.__dict__)
except SystemExit as err:
    status = err.code if isinstance(err.code, int) else (0 if err.code is None else 1)
    if status:
        diagnostics.append({"severity": "error", "message": f"the script exited with status {status}" if isinstance(err.code, int) else str(err.code), "file": script})
except KeyboardInterrupt:
    status = 130
except BaseException as err:
    status = 1
    line = getattr(err, "lineno", None) if isinstance(err, SyntaxError) else None
    tb, frames = err.__traceback__, 0
    while tb is not None:
        if tb.tb_frame.f_code.co_filename == script:
            line = tb.tb_lineno
        tb = tb.tb_next
        frames += 1
    # Leave this runner's own frame out of the printed traceback.
    traceback.print_exception(type(err), err, err.__traceback__.tb_next if frames > 1 or isinstance(err, SyntaxError) else err.__traceback__)
    diagnostics.append({"severity": "error", "message": f"{type(err).__name__}: {err}", "file": script, "line": line or 0})

views, metrics = crimson._take()
warnings = []
try:
    views += crimson._figures(sink)
except Exception as err:
    warnings.append(f"a figure could not be saved: {type(err).__name__}: {err}")
names = crimson._variables(module.__dict__)
if names:
    views.append({"type": "table", "title": "Variables", "table": {"columns": [{"name": c} for c in ("name", "type", "shape", "value")],
                  "rows": [[v["name"], v["type"], v["shape"], v["summary"]] for v in names]}})
sys.stdout.flush()
sys.stderr.flush()
with open(out_path, "w", encoding="utf-8") as f:
    json.dump({"metrics": metrics, "views": views, "diagnostics": diagnostics, "warnings": warnings}, f, allow_nan=False)
os._exit(status if 0 <= status <= 255 else 1)
