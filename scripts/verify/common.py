"""Shared by the verification scripts: runs the real Crimson program in a
state folder of its own and reads what its runs recorded.

Nothing here computes physics, and nothing in this folder imports MuJoCo or
Crimson's own simulation code.
"""
import atexit
import csv
import json
import os
import subprocess
import sys
import tempfile
import time
import xml.etree.ElementTree as ET

import numpy as np

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
EXAMPLES = os.path.join(REPO, "examples")
BINARY = os.environ.get("CRIMSON", os.path.join(REPO, "dist", "crimson"))
G = 9.80665


class Crimson:
    """One throwaway state folder, driven through `crimson do`."""

    def __init__(self, work=None):
        if not os.path.exists(BINARY):
            sys.exit(f"{BINARY} is missing; run `make build`, or set CRIMSON")
        self.work = work or tempfile.mkdtemp(prefix="crimson-verify-")
        self.env = dict(os.environ, CRIMSON_HOME=f"{self.work}/home", CRIMSON_PROJECTS=f"{self.work}/projects")
        self.made = set()

    def serve(self):
        """A server of its own, so that jobs outlive the command that starts them
        and can be cancelled. It ends with this script."""
        self.server = subprocess.Popen([BINARY, "serve", "--quiet", "--listen", "127.0.0.1:0"], env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        atexit.register(self.server.terminate)
        while not os.path.exists(f"{self.work}/home/server.json"):
            time.sleep(0.05)

    def do(self, action, **args):
        out = subprocess.run([BINARY, "do", action, "--json", "@-"], input=json.dumps(args), capture_output=True, text=True, env=self.env)
        try:
            return json.loads(out.stdout)
        except ValueError:
            raise RuntimeError((out.stderr or out.stdout).strip()) from None

    def project(self, example, name=None):
        """A fresh copy of an example, once."""
        name = name or example
        if name not in self.made:
            self.do("project_create", name=name, example=example)
            self.made.add(name)
        return name

    def folder(self, project):
        return f"{self.work}/projects/{project}"

    def run(self, project, wait=True, **args):
        r = self.do("run", project=project, full=True, wait=55, **args)
        while wait and r["status"] in ("queued", "running"):
            r = self.do("get_run", project=project, run=r["id"], full=True, wait=55)
        return Run(self, project, r)

    def study(self, project, study):
        return self.run(project, study=study)

    def simulate(self, project, experiment, overrides=None, **params):
        """robot.simulate with a dictionary of overrides; stops on failure."""
        r = self.run(project, operation="robot.simulate", params={
            "experiment": experiment, "overrides": [{"name": k, "value": v} for k, v in (overrides or {}).items()], **params})
        if r.status != "succeeded":
            raise RuntimeError(f"{experiment} {overrides}: {r.record.get('error')}")
        return r


class Run:
    def __init__(self, crimson, project, record):
        self.record, self.status, self.id = record, record["status"], record["id"]
        self.dir = f"{crimson.folder(project)}/runs/{self.id}"
        self.metrics = {k: m["value"] for k, m in (record.get("metrics") or {}).items()}
        self.checks = record.get("checks") or []
        self._crimson, self._project = crimson, project

    def __getitem__(self, metric):
        return self.metrics[metric]

    def stages(self):
        """This run and the runs of its later stages and sweep points."""
        out = [self]
        for c in self.record.get("children") or []:
            rid = c if isinstance(c, str) else c.get("run") or c.get("id")
            out.append(Run(self._crimson, self._project, self._crimson.do("get_run", project=self._project, run=rid, full=True)))
        return out

    def telemetry(self):
        """telemetry.csv as arrays, keyed by column name without its unit."""
        with open(f"{self.dir}/work/telemetry.csv", newline="") as f:
            rows = list(csv.reader(f))
        data = np.array([[float(x) if x else np.nan for x in r] for r in rows[1:]])
        return {h.rsplit(" [", 1)[0]: data[:, i] for i, h in enumerate(rows[0])}

    def raw(self):
        with open(f"{self.dir}/work/telemetry.csv", "rb") as f:
            return f.read()


def experiment(example, name):
    with open(f"{EXAMPLES}/{example}/experiments/{name}.json") as f:
        return json.load(f)


def si(v):
    """Numbers of the example files: a number, or "value unit"."""
    if isinstance(v, (int, float)):
        return float(v)
    x, _, unit = v.partition(" ")
    scale = {"mm": 1e-3, "cm": 1e-2, "mH": 1e-3, "ms": 1e-3, "deg": np.pi / 180, "cm^2": 1e-4}.get(unit, 1.0)
    return float(x) * scale


def urdf_links(path):
    """Mass, centre and inertia of each link as written, and the fixed or
    moving joint that carries it. For unrotated inertials only."""
    links, joints = {}, {}
    root = ET.parse(path).getroot()
    vec = lambda s: np.array([float(x) for x in s.split()])
    for l in root.iter("link"):
        i = l.find("inertial")
        if i is None:
            links[l.get("name")] = (0.0, np.zeros(3), np.zeros((3, 3)))
            continue
        o, t = i.find("origin"), i.find("inertia").attrib
        t = {k: float(v) for k, v in t.items()}
        links[l.get("name")] = (float(i.find("mass").get("value")), vec(o.get("xyz")) if o is not None else np.zeros(3),
                                np.array([[t["ixx"], t["ixy"], t["ixz"]], [t["ixy"], t["iyy"], t["iyz"]], [t["ixz"], t["iyz"], t["izz"]]]))
    for j in root.iter("joint"):
        o = j.find("origin")
        joints[j.get("name")] = {"parent": j.find("parent").get("link"), "child": j.find("child").get("link"), "type": j.get("type"),
                                 "xyz": vec(o.get("xyz")) if o is not None and o.get("xyz") else np.zeros(3),
                                 "axis": vec(j.find("axis").get("xyz")) if j.find("axis") is not None else None}
    return links, joints


def table(title, rows, head):
    """Plain aligned text."""
    rows = [[str(x) for x in r] for r in rows]
    w = [max(len(r[i]) for r in [head, *rows]) for i in range(len(head))]
    print(f"\n{title}")
    for r in [head, ["-" * n for n in w], *rows]:
        print("  " + "  ".join(x.ljust(n) for x, n in zip(r, w)).rstrip())
