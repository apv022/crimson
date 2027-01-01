"""Persistent Python session: crimson_kernel.py PROJECT SCRATCH

Cell numbers arrive one per line on file descriptor 3; the code of cell N is
SCRATCH/cells/N.py and the reply goes to SCRATCH/cells/N.json. Anything
printed goes straight to stdout, followed by a marker line.
"""
import ast
import json
import linecache
import os
import signal
import sys
import traceback
import types

project, scratch = sys.argv[1], sys.argv[2]
import crimson  # noqa: E402

requests = os.fdopen(3, "r")
sys.argv = [""]
sys.path[0] = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, project)
os.chdir(project)
main = types.ModuleType("__main__")
main.__builtins__ = __builtins__
sys.modules["__main__"] = main
marker = "\x1ecrimson-done "
signal.signal(signal.SIGINT, signal.default_int_handler)


def run(code, name):
    """Execute a cell; the value of a final expression is shown."""
    tree = ast.parse(code, name)
    linecache.cache[name] = (len(code), None, code.splitlines(True), name)
    last = tree.body.pop() if tree.body and isinstance(tree.body[-1], ast.Expr) else None
    if tree.body:
        exec(compile(tree, name, "exec"), main.__dict__)
    if last is not None:
        value = eval(compile(ast.Expression(last.value), name, "eval"), main.__dict__)
        if value is not None:
            main.__dict__["_"] = value
            print(repr(value))


def cell(number):
    reply = {}
    name = f"cell {number}"
    try:
        with open(os.path.join(scratch, "cells", number + ".py"), encoding="utf-8") as f:
            code = f.read()
        run(code, name)
    except KeyboardInterrupt:
        reply["error"] = "interrupted"
    except SystemExit:
        reply["error"] = "exit() does nothing here; reset the kernel to start again"
    except SyntaxError as err:
        reply["error"] = "".join(traceback.format_exception_only(type(err), err)).strip()
    except BaseException as err:
        tb = err.__traceback__
        while tb is not None and tb.tb_frame.f_code.co_filename == __file__:
            tb = tb.tb_next
        reply["error"] = "".join(traceback.format_exception(type(err), err, tb)).strip()[-20000:]
    try:
        views, metrics = crimson._take()
        if metrics:
            views.append({"type": "table", "title": "Metrics", "table": {"columns": [{"name": "name"}, {"name": "value"}, {"name": "unit"}],
                          "rows": [[k, m.get("text", m["value"]), m.get("unit", "")] for k, m in metrics.items()]}})
        reply["views"] = views + crimson._figures(crimson._data_uri)
    except BaseException as err:
        print(f"a figure could not be shown: {type(err).__name__}: {err}")
    reply["variables"] = crimson._variables(main.__dict__)
    return reply


while True:
    number = ""
    try:
        line = requests.readline()
        if not line:
            break
        number = line.strip()
        if not number.isdigit():
            continue
        reply = cell(number)
    except KeyboardInterrupt:  # arrived just as the cell ended
        if not number:
            continue
        reply = {"error": "interrupted"}
    path = os.path.join(scratch, "cells", number + ".json")
    old = signal.signal(signal.SIGINT, signal.SIG_IGN)
    try:
        for s in (sys.stdout, sys.stderr):
            try:
                s.flush()
            except Exception:
                pass
        try:
            text = json.dumps(reply, allow_nan=False)
        except (TypeError, ValueError) as err:
            text = json.dumps({"error": reply.get("error") or f"the reply could not be sent: {err}"})
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        os.write(1, (marker + number + "\n").encode())
    finally:
        signal.signal(signal.SIGINT, old if callable(old) else signal.default_int_handler)
