"""Do the checks bite? Breaks the physics in a scratch copy of the source, one
thing at a time, builds it, runs the example studies and the Go tests, and lists
which of them notice.

    python3 scripts/verify/bites.py [-j 3] [--tests] [NAME ...]

Standard library and a Go toolchain. Nothing in this repository is changed.
With --tests, what no study notices is tried on the Go tests of the robotics
adapter and the model reader. All of it takes about half an hour on 4 cores;
name some mutations to run only those.
"""
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
PY = "internal/adapters/robotics/"
EXAMPLES = ("model-import", "quadcopter", "mobile-robot", "robot-arm")
SKIP = ("end-to-end",)  # the slowest; its parts are in other studies
START = "        self.start()\n        self.joints = joints_of"


def model(code):
    """Changes the compiled MuJoCo model just before the start."""
    return [(PY + "simulate.py", START, f"        {code}\n{START}")]


def line(file, old, new):
    return [(PY + file, old, new)]


MUTATIONS = {
    "none": [],
    "physics off: nothing moves": line("simulate.py", "                mujoco.mj_step2(m, d)\n", "                keep = d.qpos.copy(); mujoco.mj_step2(m, d); d.qpos[:] = keep; d.qvel[:] = 0\n")
    + line("simulate.py", "                mujoco.mj_step(m, d)\n", "                keep = d.qpos.copy(); mujoco.mj_step(m, d); d.qpos[:] = keep; d.qvel[:] = 0\n"),
    "gravity upside down": model("m.opt.gravity[:] *= -1"),
    "gravity 0.1 % too strong": model("m.opt.gravity[:] *= 1.001"),
    "every mass 1 % too high": model("m.body_mass[:] *= 1.01; m.body_inertia[:] *= 1.01; mujoco.mj_setConst(m, self.d)"),
    "inertias 10 % too high": model("m.body_inertia[:] *= 1.1; mujoco.mj_setConst(m, self.d)"),
    "no gyroscopic terms": line("simulate.py", "            v0 = d.qvel.copy()\n", "            v0 = d.qvel.copy()\n            keep = d.qvel.copy(), d.cvel.copy(); d.qvel[:] = 0; d.cvel[:] = 0; mujoco.mj_rne(m, d, 0, d.qfrc_bias); d.qvel[:], d.cvel[:] = keep\n"),
    "friction 10 % too low": model("m.geom_friction[:, 0] *= 0.9"),
    "no contacts": model("m.opt.disableflags |= int(mujoco.mjtDisableBit.mjDSBL_CONTACT)"),
    "pyramid friction cone": model("m.opt.cone = mujoco.mjtCone.mjCONE_PYRAMIDAL"),
    "no dry friction in joints": model("m.dof_frictionloss[:] = 0"),
    "no viscous friction in joints": model("m.dof_damping[:] = 0"),
    "no rotor inertia behind the gear": model("m.dof_armature[:] = 0; mujoco.mj_setConst(m, self.d)"),
    "time step x 20": line("simulate.py", 'float(sim["timestep"]), float(sim["duration"])', 'min(0.02, 20 * float(sim["timestep"])), float(sim["duration"])'),
    "gear ratio 2 % too high": line("sim_actuators.py", '        self.gear = cfg["gear"]\n', '        self.gear = cfg["gear"] * 1.02\n'),
    "torque constant 1 % too low": line("sim_actuators.py", 'cfg["torqueConstant"]\n', 'cfg["torqueConstant"] * 0.99\n'),
    "lossless gears": line("sim_actuators.py", 'self.eff = g("efficiency") or 1.0', "self.eff = 1.0"),
    "gear loss helps, not hurts, when driven back": line("sim_actuators.py", "            return 1 / self.eff, 0.0", "            return self.eff, 0.0"),
    "no current limit": line("sim_actuators.py", 'self.imax = g("currentLimit") or 0.0', "self.imax = 0.0"),
    "no inductance": line("sim_actuators.py", 'g("inductance", 0.0)', "0.0"),
    "winding resistance ignores heat": line("sim_actuators.py", '(1 + self.th["copperTempco"] * (self.temp - self.th["referenceTemp"]))', "1"),
    "heat flows out 10 % too easily": line("sim_actuators.py", 'goal = self.th["ambient"] + self.th["resistance"] * loss', 'goal = self.th["ambient"] + 0.9 * self.th["resistance"] * loss'),
    "rotor reaction torque the wrong way": line("sim_actuators.py", "self.kt * arm - self.spin * self.kq", "self.kt * arm + self.spin * self.kq"),
    "rotors without lag": line("sim_actuators.py", 'decay(dt, cfg.get("timeConstant", 0.0))', "decay(dt, 0.0)"),
    "half the air drag": line("sim_actuators.py", 'd["area"] / 2', 'd["area"] / 4'),
    "no sensor noise": line("sim_sensors.py", "if sigma else v", "if False else v") + line("sim_sensors.py", "p + self.sigma * self.rng.standard_normal(3)", "p"),
    "no sensor bias": line("sim_sensors.py", 'self.get("gyroBias")', "0") + line("sim_sensors.py", 'self.get("accelBias")', "0") + line("sim_sensors.py", 'self.get("bias")', "0"),
    "encoders without counts": line("sim_sensors.py", "round(q / self.res) * self.res if self.res else q", "q"),
    "lidar reads 5 cm too far": line("sim_sensors.py", "        r = true.copy()\n", "        r = true + 0.05\n"),
    "force sensor with the wrong sign": line("sim_sensors.py", "self.d.sensordata[self.f].copy(), self.d.sensordata[self.t].copy()", "-self.d.sensordata[self.f], -self.d.sensordata[self.t]"),
    "controller cheats with the truth": line("sim_sensors.py", 'return {"gyro": g, "accel": a}, {"gyro": self.noisy(g, self.get("gyroNoise")) + self.get("gyroBias"),', 'return {"gyro": g, "accel": a}, {"gyro": g, "accel": a} if True else {"gyro": 0,')
    + line("sim_sensors.py", "return p, p + self.sigma * self.rng.standard_normal(3)", "return p, p.copy()") + line("sim_sensors.py", 'float(self.noisy(z, self.get("noise"))) + self.get("bias")', "z"),
    "URDF: inertials are never turned": [("internal/model/urdf.go", '\to := r.origin(n, where)\n', '\to := r.origin(n, where)\n\to.Quat = identity\n')],
    "URDF and SDF: joint axes lose their sign": [("internal/model/urdf.go", "\tj.Axis = u\n", "\tj.Axis = Vec{math.Abs(u[0]), math.Abs(u[1]), math.Abs(u[2])}\n")],
}


def try_one(name, edits, tests):
    work = tempfile.mkdtemp(prefix="crimson-bites-")
    try:
        src = f"{work}/src"
        shutil.copytree(REPO, src, ignore=shutil.ignore_patterns(".git", "dist", "__pycache__", "screenshots"))
        for file, old, new in edits:
            with open(f"{src}/{file}", encoding="utf-8") as f:
                text = f.read()
            if text.count(old) != 1:
                return name, [f"THE SOURCE HAS CHANGED: {old.strip()[:60]!r} is {text.count(old)} times in {file}"], []
            with open(f"{src}/{file}", "w", encoding="utf-8") as f:
                f.write(text.replace(old, new))
        built = subprocess.run(["go", "build", "-o", f"{work}/crimson", "./cmd/crimson"], cwd=src, capture_output=True, text=True)
        if built.returncode:
            return name, ["DOES NOT BUILD: " + built.stderr[-300:]], []
        env = dict(os.environ, CRIMSON_HOME=f"{work}/home", CRIMSON_PROJECTS=f"{work}/projects")

        def do(action, **args):
            out = subprocess.run([f"{work}/crimson", "do", action, "--json", "@-"], input=json.dumps(args), capture_output=True, text=True, env=env)
            try:
                return json.loads(out.stdout)
            except ValueError:
                raise RuntimeError(out.stderr or out.stdout) from None
        seen = []
        for example in EXAMPLES:
            do("project_create", name=example, example=example)
            for s in do("studies", project=example):
                if s["id"] in SKIP:
                    continue
                r = do("run", project=example, study=s["id"], full=True, wait=55)
                while r["status"] in ("queued", "running"):
                    r = do("get_run", project=example, run=r["id"], full=True, wait=55)
                if r["status"] != "succeeded":
                    seen.append(f"{example}/{s['id']} (stops)")
                elif r.get("check") not in ("pass", None, ""):
                    records = [r] + [do("get_run", project=example, run=c, full=True) for c in r.get("children") or []]
                    failed = {c["metric"] for x in records for c in x.get("checks") or [] if c["status"] != "pass"}
                    seen.append(f"{example}/{s['id']} ({', '.join(sorted(failed))})")
        caught = []
        if tests and name != "none" and not seen:
            out = subprocess.run(["go", "test", "./internal/adapters/robotics", "./internal/model"], cwd=src, capture_output=True, text=True).stdout
            caught = sorted(set(re.findall(r"^--- FAIL: (\w+)", out, re.M)))
        return name, seen, caught
    finally:
        subprocess.run([f"{work}/crimson", "stop"], env=dict(os.environ, CRIMSON_HOME=f"{work}/home"), capture_output=True)
        shutil.rmtree(work, ignore_errors=True)


def main():
    args = sys.argv[1:]
    jobs = int(args.pop(args.index("-j") + 1)) if "-j" in args else 3
    names = [a for a in args if not a.startswith("-")]
    chosen = {k: v for k, v in MUTATIONS.items() if not names or k in names}
    escaped = []
    with ThreadPoolExecutor(jobs) as pool:
        for name, seen, caught in pool.map(lambda kv: try_one(*kv, "--tests" in args), chosen.items()):
            print(f"\n{name}\n  studies: {'; '.join(seen) or 'NONE FAILS'}", flush=True)
            if "--tests" in args and name != "none" and not seen:
                print(f"  tests: {', '.join(caught) or 'NONE FAILS'}", flush=True)
            if name != "none" and not seen:
                escaped.append(name + (" (a test does)" if caught else ""))
    print("\nNo study notices: " + ("; ".join(escaped) or "every change was noticed"))


if __name__ == "__main__":
    main()
