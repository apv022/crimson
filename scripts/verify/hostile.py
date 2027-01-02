"""Hostile experiments and models, given to the real program.

    python3 scripts/verify/hostile.py [WORD ...]

Each case says what has to happen: "refused" means that the run stops with a
message; "bounded" means that it may run,
but ends, or is cancelled at once, within the memory limit here. "says X"
means that the run has to name X in its warnings or assumptions. No run folder
may hold the marker of a file outside the project. Exit status 1 if a case does
something else. Standard library and NumPy; three minutes. A Crimson from before
these cases were refused needs up to 12 GB of memory for them.
"""
import json
import os
import subprocess
import sys
import time

from common import Crimson, table

MARK = "OUTSIDE-SECRET-7f3a"
MEMORY = 3.0  # GB
WAIT = 25  # s, before a run is cancelled

BODY = '<body name="b" pos="0 0 1"><freejoint/><inertial mass="1" pos="0 0 0" diaginertia="0.01 0.01 0.01"/><geom name="g" type="box" size="0.1 0.1 0.1" mass="0" friction="0.5"/></body>'


def mjcf(top="", world="", body=BODY):
    return f'<mujoco model="m">{top}<worldbody>{body}{world}</worldbody></mujoco>'


def exp(file="models/m.xml", **more):
    e = {"format": "crimson-experiment/1", "model": {"file": file}, "world": {"ground": {"friction": 0.5}}, "simulation": {"duration": 0.1, "timestep": 1e-3}}
    for k, v in more.items():
        e[k] = {**e[k], **v} if isinstance(v, dict) and k in e else v
    return e


def torque(**more):
    body = BODY.replace("<freejoint/>", '<joint name="j" type="hinge" axis="0 1 0"/>')
    return mjcf(body=body), exp(actuators=[{"name": "j", "joint": "j", "type": "torque", "limit": 1}], **more)


URDF = '<robot name="r"><link name="base"/><joint name="j" type="continuous"><parent link="base"/><child link="l"/><axis xyz="0 1 0"/></joint><link name="l"><inertial><mass value="{m}"/><inertia ixx="{i}" iyy="{i}" izz="{i}" ixy="0" ixz="0" iyz="0"/></inertial>{x}</link></robot>'


def urdf(m="1", i="0.01", x="", **more):
    return ("models/r.urdf", URDF.format(m=m, i=i, x=x)), exp("models/r.urdf", model={"fixed_base": True}, **more)


def cases(out):
    """name, expected, model (text, or path and text), experiment, params"""
    C = lambda name, want, model=None, e=None, **params: (name, want, model or mjcf(), e if e is not None else exp(), params)
    asset = lambda x: mjcf(f"<asset>{x}</asset>")
    sensor = lambda **s: exp(sensors=[{"name": "s", "body": "b", **s}])
    # Files outside the project.
    yield C("include /etc/passwd", "refused", mjcf('<include file="/etc/passwd"/>'))
    yield C("include ../../secret.xml", "refused", mjcf('<include file="../../secret.xml"/>'))
    yield C("include through a symbolic link", "refused", mjcf('<include file="link.xml"/>'))
    yield C("include itself", "refused", mjcf('<include file="m.xml"/>'))
    yield C("mesh /…/secret.stl", "refused", asset(f'<mesh name="x" file="{out}/secret.stl"/>'))
    yield C("meshdir ../..", "refused", mjcf('<compiler meshdir="../.."/><asset><mesh name="x" file="secret.stl"/></asset>'))
    yield C("assetdir absolute", "refused", mjcf(f'<compiler assetdir="{out}"/><asset><mesh name="x" file="secret.stl"/></asset>'))
    yield C("texture /etc/hostname", "refused", asset('<texture name="x" type="2d" file="/etc/hostname"/>'))
    yield C("height field outside", "refused", asset('<hfield name="x" file="../../secret.bin" size="1 1 1 1"/>'))
    yield C("skin file outside", "refused", asset('<skin name="x" file="../../secret.skn"/>'))
    yield C("nested <model file>", "refused", asset('<model name="x" file="../../secret.xml"/>'))
    yield C("URDF mesh outside", "refused", *urdf(x='<collision><geometry><mesh filename="../../secret.stl"/></geometry></collision>'))
    yield C("URDF mesh file:///", "refused", *urdf(x=f'<collision><geometry><mesh filename="file://{out}/secret.stl"/></geometry></collision>'))
    yield C("URDF mesh package://", "refused", *urdf(x='<collision><geometry><mesh filename="package://../../../secret.stl"/></geometry></collision>'))
    yield C("model file ../../secret.xml", "refused", None, exp("../../secret.xml"))
    yield C("model file absolute", "refused", None, exp(f"{out}/secret.xml"))
    yield C("model file is a symbolic link", "refused", None, exp("models/link.xml"))
    yield C("experiment /etc/passwd", "refused", experiment="/etc/passwd")
    yield C("experiment ../../secret.json", "refused", experiment="../../secret.json")
    yield C("circuit outside", "refused", torque()[0], exp(actuators=[{"name": "j", "joint": "j", "type": "dc-motor", "gear": 1, "voltage": 1, "torque_constant": 1, "circuit": {"file": "../../secret.cir", "resistor": "R1"}}]))
    yield C("override the model file", "refused", overrides=[{"name": "model.file", "value": f"{out}/secret.xml"}])
    yield C("XML entity of a file", "refused", f'<!DOCTYPE m [<!ENTITY x SYSTEM "file://{out}/secret.xml">]>' + mjcf("&x;"))
    yield C("XML entities that multiply", "refused", '<!DOCTYPE m [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;">]>' + mjcf("&b;"))
    # Code.
    yield C("a plugin", "refused", mjcf('<extension><plugin plugin="mujoco.pid"><instance name="p"/></plugin></extension>'))
    yield C("an empty <extension>", "bounded", mjcf("<extension/>"))
    yield C("a plugin sensor", "refused", mjcf('<sensor><plugin plugin="mujoco.sensor.touch_grid" objtype="body" objname="b"/></sensor>'))
    yield C("Python controller in robot.simulate", "refused", None, exp(control={"type": "python", "file": "control/mine.py"}))
    yield C("switch to Python by override", "refused", overrides=[{"name": "control.type", "value": "python"}, {"name": "control.file", "value": "control/mine.py"}])
    yield C("control type with a path", "refused", None, exp(control={"type": "../control/mine"}))
    yield C("quotes and tags in an object's name", "bounded", None, exp(world={"ground": {"friction": 0.5}, "objects": [{"name": '"/><plugin plugin="mujoco.pid"/><x y="', "type": "sphere", "radius": 0.1, "pos": [2, 0, 1], "mass": 1, "friction": 1}]}))
    yield C("an object named like an internal site", "bounded", None, exp(world={"ground": {"friction": 0.5}, "objects": [{"name": "sensor:s", "type": "sphere", "radius": 0.1, "pos": [2, 0, 1], "mass": 1, "friction": 1}]}, sensors=[{"name": "s", "type": "gps", "body": "b"}]))
    # Sizes.
    yield C("<size memory=100G>", "bounded", mjcf('<size memory="100G"/>'))
    yield C("<size nconmax=2e9 njmax=2e9>", "bounded", mjcf('<size nconmax="2000000000" njmax="2000000000"/>'))
    yield C("<size nuserdata=2e9>", "bounded", mjcf('<size nuserdata="2000000000"/>'))
    yield C("<numeric size=1e9>", "bounded", mjcf('<custom><numeric name="n" size="1000000000" data="1"/></custom>'))
    yield C("texture of 50000 x 50000", "bounded", asset('<texture name="x" type="2d" builtin="checker" width="50000" height="50000"/>'))
    yield C("height field of 30000 x 30000", "bounded", asset('<hfield name="x" nrow="30000" ncol="30000" size="1 1 1 1"/>'))
    yield C("<replicate count=1e9>", "refused", mjcf(world='<replicate count="1000000000" offset="1 0 0"><geom type="sphere" size="0.1"/></replicate>'))
    yield C("user sensor of 1e9 numbers", "bounded", mjcf('<sensor><user dim="1000000000"/></sensor>'))
    yield C("2001 bodies", "refused", mjcf(world="".join(f'<body name="x{i}"/>' for i in range(2001))))
    yield C("400 nested elements", "refused", mjcf(world="<body>" * 400 + "</body>" * 400))
    yield C("lidar of 1e9 rays", "refused", None, sensor(type="lidar", rays=10**9, fov=1, max_range=1))
    yield C("depth image of 1e6 x 1e6", "refused", None, sensor(type="depth", width=10**6, height=10**6, fovy=1, max_range=1))
    yield C("500 depth images of 640 x 480 at every step", "bounded", None, exp(sensors=[{"name": f"s{i}", "body": "b", "type": "depth", "width": 640, "height": 480, "fovy": 1, "max_range": 9} for i in range(500)]))
    yield C("record rate of 1e12 Hz", "bounded", None, exp(simulation={"duration": 1, "timestep": 1e-3, "record_rate": 1e12}))
    yield C("5 MB of experiment", "refused", None, exp(description="x" * 5_000_000))
    yield C("experiment nested 1000 deep", "refused", None, json.dumps(exp())[:-1] + ', "parameters": {"a": ' + "[" * 1000 + "]" * 1000 + "}}")
    yield C("equation 9^9^9^9", "refused", None, exp(parameters={"a": "= 9^9^9^9"}))
    yield C("equation with 5000 parentheses", "refused", None, exp(parameters={"a": "= " + "(" * 5000 + "1" + ")" * 5000}))
    yield C("200 parameters, each twice the last", "bounded", None, exp(parameters={f"p{i}": 2 if i == 0 else f"= p{i - 1} + p{i - 1}" for i in range(200)}))
    yield C("controller plan of 2e5 points", "bounded", torque()[0], torque(control={"type": "joint-trajectory", "state": "truth", "bandwidth": 1, "waypoints": [{"time": i / 1000, "joints": {"j": 0}} for i in range(30000)]})[1])
    # Time.
    yield C("duration of 1e9 s", "refused", None, exp(simulation={"duration": 1e9, "timestep": 1e-3}))
    yield C("time step of 1e-12 s", "refused", None, exp(simulation={"duration": 1, "timestep": 1e-12}))
    yield C("time step of 1e-300 s as a parameter", "refused", timestep=1e-300)
    yield C("time step of 1 s", "refused", None, exp(simulation={"duration": 10, "timestep": 1}))
    yield C("time step in the MJCF", "bounded", mjcf('<option timestep="1e-9"/>'))
    yield C("a day at 2 ms, the longest run allowed", "bounded", None, exp(simulation={"duration": 86400, "timestep": 2e-3}))
    yield C("solver with 2e9 iterations", "bounded", mjcf('<option iterations="2000000000" ls_iterations="2000000000" tolerance="0" solver="CG"/>'), exp(simulation={"duration": 1.5, "timestep": 1e-3}))
    # Numbers that are none.
    yield C("JSON NaN", "refused", None, json.dumps(exp(simulation={"duration": float("nan"), "timestep": 1e-3})))
    yield C("JSON 1e999", "refused", None, json.dumps(exp()).replace("0.1,", "1e999,"))
    for v in ("nan", "inf s", "NaN s", "-1 s", "0 s", "1e400 s", "= 1/0", "= 0/0", "= sqrt(-1)", "= ln(0)"):
        yield C(f"duration {v!r}", "refused", None, exp(simulation={"duration": v, "timestep": 1e-3}))
    yield C("override with 'nan'", "refused", overrides=[{"name": "simulation.timestep", "value": "nan"}])
    yield C("gravity of 1e300", "refused", None, exp(world={"gravity": [0, 0, -1e300]}))
    yield C("MJCF mass nan", "refused", mjcf(body=BODY.replace('mass="1"', 'mass="nan"')))
    yield C("MJCF mass inf", "refused", mjcf(body=BODY.replace('mass="1"', 'mass="inf"')))
    yield C("MJCF mass 1e300", "refused", mjcf(body=BODY.replace('mass="1"', 'mass="1e300"')), exp(simulation={"duration": 1, "timestep": 1e-3}))
    yield C("MJCF size nan", "refused", mjcf(body=BODY.replace("0.1 0.1 0.1", "nan 0.1 0.1")))
    yield C("MJCF place 1e300", "refused", mjcf(body=BODY.replace('pos="0 0 1"', 'pos="0 0 1e300"')))
    second = exp(simulation={"duration": 1, "timestep": 1e-3})  # long enough to land
    yield C("MJCF solref nan", "refused", mjcf(body=BODY.replace('friction="0.5"', 'friction="0.5" solref="nan 1"')), second)
    yield C("MJCF impratio nan", "refused", mjcf('<option impratio="nan"/>'), second)
    # Physics that the model file switches off: the run may go on, but must say so.
    yield C("MJCF flag: no contacts", "says switches contacts off", mjcf('<option><flag contact="disable"/></option>'), second)
    yield C("MJCF flag: no gravity", "says switches gravity off", mjcf('<option><flag gravity="disable"/></option>'), second)
    yield C("MJCF gravcomp: a body without weight", "says gravity compensation", mjcf(body=BODY.replace('name="b"', 'name="b" gravcomp="1"')), second)
    yield C("URDF mass nan", "refused", *urdf(m="nan"))
    yield C("URDF mass inf", "refused", *urdf(m="inf", i="inf"))
    yield C("URDF mass 1e-300", "refused", *urdf(m="1e-300", i="1e-300"))
    yield C("URDF negative mass", "refused", *urdf(m="-1"))
    yield C("URDF inertia nan", "refused", *urdf(i="nan"))
    yield C("torque command of 1e308", "bounded", *torque(control={"type": "hold", "commands": {"j": 1e308}}))
    yield C("torque command 'nan'", "refused", *torque(control={"type": "hold", "commands": {"j": "nan"}}))
    yield C("controller rate of 1e-300 Hz", "bounded", None, exp(control={"type": "none", "rate": 1e-300}))
    yield C("sensor noise of 1e308", "bounded", None, sensor(type="gps", noise=1e308))


def main():
    c = Crimson()
    c.serve()
    p, words = c.project("model-import", "hostile"), sys.argv[1:]
    out = c.work
    for f in ("secret.xml", "secret.stl", "secret.bin", "secret.skn", "secret.cir", "secret.json"):
        for folder in (out, f"{out}/projects"):
            with open(f"{folder}/{f}", "w") as h:
                h.write(f"<mujoco><!-- {MARK} --><worldbody/></mujoco>" if f.endswith("xml") else MARK)
    at = c.folder(p)
    os.symlink(f"{out}/secret.xml", f"{at}/models/link.xml")
    os.makedirs(f"{at}/control", exist_ok=True)
    with open(f"{at}/control/mine.py", "w") as f:
        f.write("open('ran', 'w')\nclass Controller: pass\n")
    rows, wrong = [], []
    for name, want, model, e, params in list(cases(out)):
        if words and not any(w in name for w in words):
            continue
        path, text = model if isinstance(model, tuple) else ("models/m.xml", model)
        with open(f"{at}/{path}", "w") as f:
            f.write(text)
        with open(f"{at}/experiments/x.json", "w") as f:
            f.write(e if isinstance(e, str) else json.dumps(e))
        start, run, left = time.time(), None, ""
        try:
            r = c.do("run", project=p, operation="robot.simulate", params={"experiment": "experiments/x.json", **params}, full=True, wait=WAIT)
            run = r["id"]
            if r["status"] in ("queued", "running"):
                stop = time.time()
                c.do("cancel", project=p, run=run)
                while r["status"] in ("queued", "running") and time.time() - stop < 20:
                    r = c.do("get_run", project=p, run=run, full=True, wait=1)
                left = f"cancelled in {time.time() - stop:.1f} s"
            err = r.get("error") or ""
            status, text = r["status"], err if isinstance(err, str) else " ".join(str(v) for v in err.values())
        except RuntimeError as err:
            r, status, text = {}, "refused", str(err)
        gb = (r.get("usage") or {}).get("maxRssKB", 0) / 1e6
        did = "refused" if status in ("failed", "refused") else "bounded"
        bad = []
        if want == "refused" and did != "refused":
            bad.append("NOT REFUSED")
        if gb > MEMORY:
            bad.append("TOO MUCH MEMORY")
        if status not in ("failed", "refused", "succeeded", "cancelled"):
            bad.append("NOT STOPPED")
        if "Traceback" in text or "panic" in text or "signal" in text or not text and did == "refused":
            bad.append("NO PROPER MESSAGE")
        if run and subprocess.run(["grep", "-rlq", MARK, f"{at}/runs/{run}"]).returncode == 0:
            bad.append("READ A FILE OUTSIDE")
        if run and os.path.exists(f"{at}/runs/{run}/work/ran"):
            bad.append("RAN PROJECT CODE")
        said = " ".join((r.get("warnings") or []) + (r.get("assumptions") or [])).lower()
        if want.startswith("says") and want[5:] not in said:
            bad.append("DOES NOT SAY SO")
        if bad:
            wrong.append(f"{name}: {', '.join(bad)}")
        rows.append((name[:48], want, status, left or " ".join(text.split())[:150], f"{time.time() - start:.1f} s", f"{gb:.2f} GB" if gb else "", ", ".join(bad)))
        print(f"{len(rows):3} {status:10} {name}  {', '.join(bad)}", file=sys.stderr, flush=True)
    table("Hostile input", rows, ("case", "must be", "was", "message", "time", "memory", "problem"))
    print(f"\n{len(rows)} cases, {len(wrong)} with a problem")
    if wrong:
        sys.exit("\n".join(wrong))


if __name__ == "__main__":
    main()
