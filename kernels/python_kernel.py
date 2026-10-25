"""Persistent Python subprocess used by the Crimson Script IDE."""

import contextlib
import io
import json
import os
import sys
import traceback

namespace = {"__name__": "__crimson_workspace__"}

for line in sys.stdin:
    try:
        request = json.loads(line)
        code = str(request.get("code", ""))
        output = io.StringIO()
        error = None
        with contextlib.redirect_stdout(output), contextlib.redirect_stderr(output):
            try:
                try:
                    expression = compile(code, "<crimson-cell>", "eval")
                except SyntaxError:
                    exec(compile(code, "<crimson-cell>", "exec"), namespace)
                else:
                    value = eval(expression, namespace)
                    if value is not None:
                        print(repr(value))
            except BaseException:
                error = traceback.format_exc()
        response = {"stdout": output.getvalue(), "error": error, "cwd": os.getcwd()}
    except BaseException:
        response = {"stdout": "", "error": traceback.format_exc(), "cwd": os.getcwd()}
    sys.stdout.write(json.dumps(response) + "\n")
    sys.stdout.flush()
