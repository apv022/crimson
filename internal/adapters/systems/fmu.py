"""Runs FMUs for Crimson with FMPy, inside the sandbox: FMUs are native code.

Usage: fmu.py REQUEST.json RESULT.json, where the request is
{"mode": "simulate" | "couple", "params": {...}}. The result is Crimson's
op.Result as JSON.
"""
import csv
import json
import math
import os
import re
import sys

import fmpy
from fmpy.fmi2 import FMU2Slave
from fmpy.fmi3 import FMU3Slave

MAX_STEPS = 1_000_000
MAX_SAMPLES = 100_000


class InputError(ValueError):
    pass


def slug(name):
    return re.sub(r"[^a-z0-9]+", "_", name.lower()).strip("_")


def display_unit(unit):
    """Modelica's "N.m" and "kg.m2/s" in the form Crimson's units use."""
    if unit in (None, "", "1"):
        return ""
    parts = []
    for part in unit.split("/", 1):
        factors = [re.sub(r"^([A-Za-z]+)(-?\d+)$", r"\1^\2", f).replace("Ohm", "ohm") for f in part.strip("()").split(".")]
        parts.append("*".join(factors))
    if len(parts) == 2 and "*" in parts[1]:
        parts[1] = "(" + parts[1] + ")"
    return "/".join(parts)


def unit_of(variable):
    return variable.unit or (variable.declaredType.unit if variable.declaredType is not None else None) or ""


def describe(path):
    model = fmpy.read_model_description(path, validate=False)
    if fmpy.platform not in fmpy.supported_platforms(path) and fmpy.platform_tuple not in fmpy.supported_platforms(path):
        raise InputError(f"{path} has no binary for this platform ({fmpy.platform})")
    return model, {v.name: v for v in model.modelVariables}


def summarize(times, columns, units):
    """Metrics, plots grouped by unit, and result.csv."""
    metrics, groups = {}, {}
    for name, values in columns.items():
        if not all(math.isfinite(v) for v in values):
            raise RuntimeError(f"{name} is not finite")
        unit, key = display_unit(units[name]), slug(name)
        for prefix, value, text in (("final_", values[-1], "at the end"), ("min_", min(values), "lowest"), ("max_", max(values), "highest")):
            metrics[prefix + key] = {"value": value, "unit": unit, "description": f"{name}, {text}"}
        groups.setdefault(unit, []).append({"name": name, "x": times, "y": values})
    views = [{"type": "plot", "title": ", ".join(s["name"] for s in series),
              "plot": {"x": {"label": "time", "unit": "s"}, "y": {"unit": unit}, "series": series}} for unit, series in groups.items()]
    with open("result.csv", "w", newline="") as handle:
        out = csv.writer(handle)
        out.writerow(["time", *columns])
        out.writerows(zip(times, *columns.values()))
    return {"metrics": metrics, "views": views, "warnings": []}


def check_names(names, known, where):
    for name in names:
        if name not in known:
            raise InputError(f"{where} has no variable called {name!r}")


def short_steps(longest):
    """FMPy lets CVode step over a fiftieth of the time span, and so right over
    a short pulse in a model-exchange FMU. It has no option for that."""
    from fmpy import sundials
    original = sundials.CVodeSolver

    class Limited(original):
        def __init__(self, *args, **kwargs):
            kwargs["maxStep"] = min(kwargs.get("maxStep", longest), longest)
            kwargs["maxNumSteps"] = 100_000
            super().__init__(*args, **kwargs)
    sundials.CVodeSolver = Limited


def simulate(p):
    model, known = describe(p["file"])
    start = {s["name"]: s["value"] for s in p["set"]}
    check_names(start, known, p["file"])
    names = p["variables"] or [v.name for v in model.modelVariables if v.causality == "output"]
    check_names(names, known, p["file"])
    if not names:
        raise InputError("the FMU has no outputs; name the variables to report")
    if p["stop"] / p["dt"] > MAX_SAMPLES:
        raise InputError(f"stop time / output step is over the limit of {MAX_SAMPLES}")
    short_steps(p["stop"] / 1000)
    kind = {"auto": None, "cs": "CoSimulation", "me": "ModelExchange"}[p["kind"]]
    result = fmpy.simulate_fmu(p["file"], validate=False, start_time=0.0, stop_time=p["stop"], output_interval=p["dt"], relative_tolerance=p["tolerance"],
                               fmi_type=kind, start_values=start, output=names, model_description=model)
    times = [float(t) for t in result["time"]]
    if times[-1] < p["stop"] * (1 - 1e-9):
        raise RuntimeError(f"the FMU stopped at t = {times[-1]:g} s")
    return summarize(times, {n: [float(v) for v in result[n]] for n in names}, {n: unit_of(known[n]) for n in names})


class Part:
    """One co-simulation FMU, FMI 2 or 3, behind the same few calls."""

    def __init__(self, spec, number):
        self.name = spec["name"]
        self.model, self.known = describe(spec["file"])
        if self.model.coSimulation is None:
            raise InputError(f"{self.name}: the FMU has no co-simulation interface")
        self.three = self.model.fmiVersion.startswith("3")
        if not self.three and self.model.fmiVersion != "2.0":
            raise InputError(f"{self.name}: co-simulation supports FMI 2.0 and 3.0, not {self.model.fmiVersion}")
        self.set_values = {s["name"]: s["value"] for s in spec["set"]}
        check_names(self.set_values, self.known, self.name)
        for name in self.set_values:
            self.real(name)
        args = dict(guid=self.model.guid, unzipDirectory=str(fmpy.extract(spec["file"], os.path.abspath(f".crimson/unpacked-{number}"))),
                    modelIdentifier=self.model.coSimulation.modelIdentifier, instanceName=self.name)
        self.fmu = (FMU3Slave if self.three else FMU2Slave)(**args)

    def real(self, name):
        if name not in self.known:
            raise InputError(f"{self.name} has no variable called {name!r}")
        variable = self.known[name]
        if variable.type not in ("Real", "Float64"):
            raise InputError(f"{self.name}.{name} is {variable.type}; only real values can be set or connected")
        return variable

    def start(self, stop, tolerance):
        self.fmu.instantiate()
        if not self.three:
            self.fmu.setupExperiment(tolerance=tolerance, startTime=0.0, stopTime=stop)
        for name, value in self.set_values.items():
            self.write(name, value)
        if self.three:
            self.fmu.enterInitializationMode(tolerance=tolerance, startTime=0.0, stopTime=stop)
        else:
            self.fmu.enterInitializationMode()

    def write(self, name, value):
        ref = [self.known[name].valueReference]
        (self.fmu.setFloat64 if self.three else self.fmu.setReal)(ref, [value])

    def read(self, name):
        ref = [self.known[name].valueReference]
        return float((self.fmu.getFloat64 if self.three else self.fmu.getReal)(ref)[0])

    def step(self, time, size):
        answer = self.fmu.doStep(currentCommunicationPoint=time, communicationStepSize=size)
        if self.three and answer[1]:
            raise RuntimeError(f"{self.name} asked to stop at t = {time:g} s")


def couple(p):
    parts = {}
    for number, spec in enumerate(p["components"]):
        if not re.fullmatch(r"[A-Za-z_]\w*", spec["name"]) or spec["name"] in parts:
            raise InputError(f"component name {spec['name']!r} must be a unique word")
        parts[spec["name"]] = Part(spec, number)
    warnings = []

    def port(text, causality=None):
        name, _, variable = text.partition(".")
        if name not in parts:
            raise InputError(f"{text!r}: there is no component called {name!r}")
        found = parts[name].real(variable)
        if causality and found.causality != causality:
            raise InputError(f"{text} is {found.causality or 'local'}, not an {causality}")
        return name, variable
    links, driven = [], set()
    for c in p["connections"]:
        source, sink = port(c["from"], "output"), port(c["to"], "input")
        if sink in driven:
            raise InputError(f"{c['to']} is connected twice")
        driven.add(sink)
        a, b = (unit_of(parts[n].known[v]) for n, v in (source, sink))
        if a and b and a != b:
            warnings.append(f"{c['from']} is in {a} but {c['to']} expects {b}; values are passed on unchanged")
        links.append((source, sink))
    names = p["variables"] or [f"{n}.{v.name}" for n, part in parts.items() for v in part.model.modelVariables
                               if v.causality == "output" and v.type in ("Real", "Float64")]
    watched = [port(n) for n in names]
    if not watched:
        raise InputError("no component has an output; name the variables to report")
    steps = max(1, math.ceil(p["stop"] / p["step"] - 1e-9))
    if steps > MAX_STEPS:
        raise InputError(f"stop time / communication step is over the limit of {MAX_STEPS}")

    def pass_on(only=None):
        """Copies outputs to the inputs they feed; returns the largest change."""
        change = 0.0
        for link in links:
            (a, x), (b, y) = link
            if only is None or only == b:
                value = parts[a].read(x)
                change = max(change, abs(value - current.get(link, math.inf)) / max(1.0, abs(value)))
                current[link] = value
                parts[b].write(y, value)
        return change
    current = {}
    for part in parts.values():
        part.start(p["stop"], p["tolerance"])
    for _ in range(50):
        if pass_on() < 1e-12:
            break
    else:
        warnings.append("the start values of the coupled inputs did not settle")
    for part in parts.values():
        part.fmu.exitInitializationMode()
    every = max(1, math.ceil(steps / MAX_SAMPLES))
    times, columns = [0.0], [[parts[n].read(v)] for n, v in watched]
    serial = p["method"] == "gauss-seidel"
    for i in range(steps):
        time = i * p["step"]
        size = min(p["step"], p["stop"] - time)
        if not serial:
            pass_on()
        for name, part in parts.items():
            if serial:
                pass_on(name)
            part.step(time, size)
        if (i + 1) % every == 0 or i + 1 == steps:
            times.append(time + size)
            for column, (n, v) in zip(columns, watched):
                column.append(parts[n].read(v))
        if i % max(1, steps // 50) == 0:
            print(f"@@progress {0.3 + 0.65 * i / steps:.3f} t = {time:.4g} s", flush=True)
    for part in parts.values():
        part.fmu.terminate()
        part.fmu.freeInstance()
    result = summarize(times, dict(zip(names, columns)), {f"{n}.{v}": unit_of(parts[n].known[v]) for n, v in watched})
    result["warnings"] = warnings
    result["metrics"]["steps"] = {"value": steps, "description": "communication steps taken"}
    return result


def main():
    with open(sys.argv[1]) as handle:
        request = json.load(handle)
    print(f"FMPy {fmpy.__version__}")
    try:
        data, code = {"simulate": simulate, "couple": couple}[request["mode"]](request["params"]), 0
    except (InputError, RuntimeError, fmpy.fmi1.FMICallException) as error:
        data, code = {"diagnostics": [{"severity": "error", "message": str(error)}]}, 1
    with open(sys.argv[2], "w") as handle:
        json.dump(data, handle, allow_nan=False)
    return code


if __name__ == "__main__":
    sys.exit(main())
