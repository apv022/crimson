#!/usr/bin/env python3
"""Checks the simulation lab's pages in a real browser against real runs.

    /opt/crimson-modules/robotics/bin/python3 scripts/ui_check.py OUT [--docs]

It builds Crimson, starts a server of its own with its own state, runs studies
of the example projects and one experiment of its own in MuJoCo, drives the
pages with Playwright, compares what they show with the runs' files and with
MuJoCo itself, and saves screenshots in OUT. Any console error is a failure.
Needs Python with playwright, mujoco, numpy and Pillow, and a Chromium.
"""
import argparse, csv, glob, http.client, http.server, io, json, math, os, platform, re, shutil, socket, subprocess, sys, tempfile, threading, time
from contextlib import contextmanager
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ARGS = ["--no-sandbox", "--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"]

ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
ap.add_argument("out", help="folder for the screenshots")
ap.add_argument("--browser", default="/tmp/chromium", help="Chromium to drive ('' for Playwright's own)")
ap.add_argument("--crimson", default="", help="a built crimson (default: build one)")
ap.add_argument("--docs", action="store_true", help="also update docs/screenshots/lab-*.png")
ap.add_argument("--only", default="", help="run the parts whose name contains this")
ap.add_argument("--keep", action="store_true", help="keep the projects and runs")
opt = ap.parse_args()

OUT = Path(opt.out).resolve(); OUT.mkdir(parents=True, exist_ok=True)
TMP = Path(tempfile.mkdtemp(prefix="crimson-ui-"))
ENV = {**os.environ, "CRIMSON_HOME": str(TMP / "home"), "CRIMSON_PROJECTS": str(TMP / "projects")}
results, console, numbers = [], [], {}


def check(name, ok, detail=""):
    results.append((name, bool(ok)))
    print(f"  {'ok  ' if ok else 'FAIL'} {name}{f'  ({detail})' if detail != '' else ''}", flush=True)
    return ok


def near(name, got, want, tol, unit=""):
    return check(name, got is not None and abs(got - want) <= tol, f"page {got!r}, run {want:.9g}{unit}, allowed {tol:g}")


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


# ---------- the server and its projects ----------
RIG = """<mujoco model="rig">
  <compiler angle="radian"/>
  <worldbody>
    <body name="carriage" pos="0 0 0.5">
      <inertial pos="0 0 0" mass="2" diaginertia="0.01 0.01 0.01"/>
      <joint name="lift" type="slide" axis="0 0 1" range="-0.2 0.3" damping="40"/>
      <geom name="block" type="box" size="0.06 0.06 0.04" rgba="0.6 0.65 0.7 1"/>
      <body name="head" pos="0.2 0 0" quat="0.9238795325112867 0 0 0.3826834323650898">
        <inertial pos="0.05 0 0" mass="0.5" diaginertia="0.002 0.002 0.002"/>
        <joint name="pan" type="hinge" axis="0 0 1" pos="-0.05 0.01 0" range="-2 2" damping="0.5"/>
        <joint name="tilt" type="hinge" axis="0 1 0" pos="0.02 0 0.03" range="-1.2 1.2" damping="0.5"/>
        <geom name="bar" type="capsule" size="0.02" fromto="-0.05 0 0 0.15 0 0" rgba="0.2 0.5 0.8 1"/>
        <body name="probe" pos="0.15 0 0.05" quat="0.9659258262890683 0.25881904510252074 0 0">
          <inertial pos="0 0 0" mass="0.1" diaginertia="0.0001 0.0001 0.0001"/>
          <joint name="reach" type="slide" axis="1 1 0" range="-0.05 0.1" damping="5"/>
          <geom name="tip" type="ellipsoid" size="0.03 0.02 0.015" rgba="0.9 0.5 0.1 1"/>
        </body>
      </body>
    </body>
  </worldbody>
</mujoco>
"""
DROP = {
    "format": "crimson-experiment/1", "title": "Drop beside a rig",
    "description": "A box and a ball fall to the ground next to a rig with sliding and turning joints, watched by a lidar and a depth camera.",
    "model": {"file": "models/rig.xml"},
    "world": {"gravity": [0, 0, -9.80665], "ground": {"friction": 0.8}, "objects": [
        {"name": "crate", "type": "box", "size": ["20 cm", "20 cm", "10 cm"], "pos": ["0.8 m", "0 m", "0.3 m"], "mass": "1.5 kg", "friction": 0.8, "color": "#d9534f"},
        {"name": "ball", "type": "sphere", "radius": "5 cm", "pos": [0.5, 0.4, 0.4], "mass": "0.2 kg", "friction": 0.5, "color": "#f0ad4e"},
        {"name": "wall", "type": "box", "size": [0.05, 1.6, 0.8], "pos": [1.3, 0, 0.4], "fixed": True, "friction": 0.5, "color": "#8d99ae"}]},
    "sensors": [
        {"name": "lidar", "type": "lidar", "body": "carriage", "pos": [0, 0, 0], "rays": 61, "fov": "120 deg", "min_range": "0.1 m", "max_range": "4 m", "noise": "5 mm", "rate": "10 Hz"},
        {"name": "depth", "type": "depth", "body": "carriage", "pos": [0.1, 0, 0.05], "rpy": [0, 0.35, 0], "width": 64, "height": 48, "fovy": "60 deg", "max_range": "2 m", "rate": "10 Hz"}],
    "control": {"type": "none"}, "initial": {"joints": {"tilt": "10 deg"}},
    "simulation": {"duration": "2 s", "timestep": "1 ms", "record_rate": "100 Hz", "seed": 3}}


def cli(*a):
    p = subprocess.run([BIN, *a], env=ENV, capture_output=True, text=True, cwd=TMP)
    if p.returncode:
        raise SystemExit(f"crimson {' '.join(a)}:\n{p.stdout}\n{p.stderr}")
    return p.stdout


def do(action, **args):
    conn = http.client.HTTPConnection("127.0.0.1", PORT, timeout=120)
    conn.request("POST", f"/api/v1/actions/{action}", json.dumps(args), {"Content-Type": "application/json", "Crimson-Session": SESSION})
    r = conn.getresponse(); body = json.loads(r.read())
    if r.status != 200:
        raise RuntimeError(f"{action}: {body}")
    return body["result"]


def wait_run(project, run, limit=300):
    end = time.time() + limit
    while time.time() < end:
        r = do("get_run", project=project, run=run)
        if r["status"] not in ("queued", "running", "paused"):
            return r
        time.sleep(0.2)
    raise SystemExit(f"run {run} did not finish")


def simulate(project, experiment, **params):
    title = json.loads((FOLDER[project] / experiment).read_text())["title"]
    r = wait_run(project, do("run", project=project, operation="robot.simulate", params={"experiment": experiment, **params}, title=title)["id"])
    if r["status"] != "succeeded":
        raise SystemExit(f"{experiment}: {r.get('error')}")
    return r


def run_study(project, study):
    r = wait_run(project, do("run", project=project, study=study)["id"])
    if r["status"] != "succeeded":
        raise SystemExit(f"{study}: {r.get('error')}")
    return r


def scene_of(project, run):
    return json.load(open(FOLDER[project] / "runs" / run / "views" / "0.json"))["scene"]


def setting(project, run):
    """The experiment file that a run used, as the run kept it."""
    path = do("get_run", project=project, run=run)["params"]["experiment"]
    return json.loads(do("artifact", project=project, run=run, path=path)["text"])


class Telemetry:
    """A run's telemetry.csv: the record that the pages are compared with."""
    def __init__(self, folder, run):
        rows = list(csv.reader(open(folder / "runs" / run / "work" / "telemetry.csv")))
        self.names = rows[0]; self.rows = [[float(x) if x else math.nan for x in r] for r in rows[1:]]
        self.t = [r[0] for r in self.rows]

    def at(self, name, t):
        """The last value recorded at or before t."""
        i = max(k for k, x in enumerate(self.t) if x <= t + 1e-9)
        return self.rows[i][self.names.index(name)]


# ---------- the browser ----------
@contextmanager
def page(width=1440, height=900, theme="dark", touch=False, scale=1, url=None, quiet=False):
    ctx = BROWSER.new_context(viewport={"width": width, "height": height}, color_scheme=theme, has_touch=touch, is_mobile=touch, device_scale_factor=scale)
    pg = ctx.new_page()
    if not quiet:
        pg.on("console", lambda m: console.append(m.text) if m.type == "error" else None)
        pg.on("pageerror", lambda e: console.append(str(e)))
    pg.goto(url or URL); pg.wait_for_selector("#main")
    try:
        yield pg
    except Exception:
        pg.screenshot(path=str(OUT / "failed.png"))  # what the page looked like when a part stopped
        raise
    finally:
        ctx.close()


def go(pg, where, wait=".scene-port canvas"):
    pg.evaluate("h => { location.hash = h; }", "#/p/" + where)
    if wait:
        pg.wait_for_selector(wait, timeout=60000)
    pg.wait_for_timeout(700)


def touch_only(pg):
    return pg.evaluate("() => matchMedia('(pointer: coarse)').matches")


def shot(pg, name, docs=""):
    if not touch_only(pg): pg.mouse.move(1, 1)  # no tips, no focus rings
    pg.evaluate("() => { document.querySelectorAll('.ui-toasts > *').forEach(t => t.remove()); document.activeElement?.blur(); }")
    pg.wait_for_timeout(300)
    pg.screenshot(path=str(OUT / f"{name}.png"))
    if docs and opt.docs:
        from PIL import Image
        im = Image.open(OUT / f"{name}.png").convert("RGB")
        to = ROOT / "docs" / "screenshots" / f"lab-{docs}.png"
        im.save(to, optimize=True)
        if to.stat().st_size > 400_000:
            im.quantize(256).save(to, optimize=True)


def picture(pg):
    """The 3-D picture as numbers."""
    import numpy as np
    from PIL import Image
    b = pg.locator(".scene-port").first.bounding_box()
    return np.asarray(Image.open(io.BytesIO(pg.screenshot(clip=b))).convert("RGB")).astype(int)


def differs(a, b):
    return float((abs(a - b).sum(2) > 30).mean()) if a.shape == b.shape else 1.0


NUM = r"[−-]?[\d.]+(?:×10[⁻⁰¹²³⁴⁵⁶⁷⁸⁹]+)?"


def value(text):
    """A number as the pages write it."""
    m = re.search(NUM, text or "")
    if not m:
        return None
    s, _, e = m.group(0).replace("−", "-").partition("×10")
    return float(s) * 10 ** int(e.translate(str.maketrans("⁻⁰¹²³⁴⁵⁶⁷⁸⁹", "-0123456789")) or 0)


def rows(pg, card=".scene-card"):
    """The inspector as {label: text}; the later of two equal labels wins."""
    return dict(pg.evaluate("c => [...document.querySelectorAll(c + ' .kv > div:not([hidden])')].map(d => [d.querySelector('dt').textContent, d.querySelector('dd').textContent])", card))


def legend(pg, plot=0):
    return dict(pg.evaluate("i => [...document.querySelectorAll('.scene-plot')[i].querySelectorAll('.legend button')].map(b => [b.querySelector('span').textContent, b.querySelector('b')?.textContent || ''])", plot))


def slide(pg, i):
    pg.evaluate("i => { const s = document.querySelector('.scene-play input[type=range]'); s.value = i; s.dispatchEvent(new Event('input')); }", i); pg.wait_for_timeout(250)


def clock(pg):
    return value(pg.locator(".scene-play output").inner_text())


def press(pg, name, **k):
    pg.get_by_role("button", name=name, **k).first.click()


def part(pg, name):
    if pg.locator(".scene-parts[hidden]").count():
        press(pg, "Parts", exact=True)
    pg.locator(".scene-tree").get_by_role("treeitem").filter(has=pg.locator(f"span:text-is('{name}')")).first.click(); pg.wait_for_timeout(200)


def show(pg, *names):
    press(pg, "What to show")
    for n in names:
        pg.get_by_label(n, exact=True).click()
    pg.keyboard.press("Escape"); pg.wait_for_timeout(300)


def follows(pg, name, frames):
    """Whether the camera keeps a part in the middle while it moves."""
    pg.get_by_label("Camera", exact=True).select_option(label=f"Follow {name}"); where = []
    for i in frames:  # the chosen part is tinted, so choosing it shows where it is
        slide(pg, i); part(pg, name); a = picture(pg); part(pg, name); b = picture(pg); ys, xs = (abs(a - b).sum(2) > 60).nonzero(); where.append((xs.mean() / a.shape[1], ys.mean() / a.shape[0]) if len(xs) else (9, 9))
    return check(f"the camera follows the {name}", all(abs(x - 0.5) < 0.12 and abs(y - 0.5) < 0.12 for x, y in where), [f"{x:.2f}, {y:.2f}" for x, y in where])


# ---------- the checks ----------
def kinematics():
    """Poses from the page's own forward kinematics against MuJoCo's."""
    import mujoco, numpy as np
    rng = np.random.default_rng(7)
    for label, project, run in (("robot arm", ARM, CARRY["id"]), ("rig with two joints on one body", BENCH, FALL["id"])):
        folder = FOLDER[project] / "runs" / run
        m = mujoco.MjModel.from_xml_path(str(folder / "work" / "model.compiled.xml")); d = mujoco.MjData(m)
        scene = json.load(open(folder / "views" / "0.json"))["scene"]
        joints = [j["name"] for j in scene["joints"] if j["type"] in ("hinge", "slide")]
        free = [j["body"] for j in scene["joints"] if j["type"] == "free"]
        cases = []
        for _ in range(25):
            q = {n: float(rng.uniform(*m.joint(n).range)) for n in joints}
            cases.append({"joints": q, "bodies": {}})
        for b in free:
            u = rng.normal(size=4); u /= np.linalg.norm(u)
            cases[-1]["bodies"][b] = {"p": rng.uniform(-1, 1, 3).tolist(), "q": u.tolist()}
        with page() as pg:
            out = pg.evaluate("""async ([scene, cases]) => { const { Motion } = await import('./js/views/scene-data.js'), m = new Motion(scene);
                return cases.map(c => Object.fromEntries(m.moved(0, c.joints, c.bodies).map((w, i) => [m.bodies[i].name, [...w.p, ...w.q]]))); }""", [scene, cases])
        worst_p = worst_a = 0.0
        for c, got in zip(cases, out):
            # Bodies that were not placed stand where the recording starts.
            for j in scene["joints"]:
                if j["type"] == "free":
                    b = next(x for x in scene["bodies"] if x["name"] == j["body"]); a = m.joint(j["name"]).qposadr[0]
                    w = c["bodies"].get(j["body"]); d.qpos[a:a + 7] = (w["p"] + w["q"]) if w else b["pos"][:3] + b["quat"][:4]
            for n, v in c["joints"].items():
                d.qpos[m.joint(n).qposadr[0]] = v
            mujoco.mj_kinematics(m, d)
            for name, pose in got.items():
                b = d.body(name); p, q = np.array(pose[:3]), np.array(pose[3:])
                worst_p = max(worst_p, float(np.abs(p - b.xpos).max()))
                worst_a = max(worst_a, 2 * math.acos(min(1.0, abs(float(np.dot(q / np.linalg.norm(q), b.xquat))))))
        # The recording keeps six decimals, which a chain of bodies adds up.
        numbers[f"kinematics, {label}"] = f"{len(cases)} poses, position within {worst_p:.1e} m, angle within {worst_a:.1e} rad of MuJoCo"
        check(f"forward kinematics of the {label} agrees with MuJoCo", worst_p < 1e-5 and worst_a < 3e-5, numbers[f"kinematics, {label}"])


def playback():
    """The 3-D view and its plots against the run's telemetry."""
    import xml.etree.ElementTree as ET
    tel, scene, exp = Telemetry(FOLDER[ARM], CARRY["id"]), scene_of(ARM, CARRY["id"]), setting(ARM, CARRY["id"])
    T, model, block = scene["time"], exp["model"]["file"], next(o["name"] for o in exp["world"]["objects"] if not o.get("fixed"))
    links = {l.get("name"): l for l in ET.parse(FOLDER[ARM] / model).getroot().iter("link")}
    with page() as pg:
        go(pg, f"{ARM}/run/{CARRY['id']}"); part(pg, "forearm")
        body = next(b for b in scene["bodies"] if b["name"] == "forearm"); r = rows(pg)
        near("mass of the forearm", value(r["Mass"]), body["mass"], 1e-5, " kg"); near(f"and it is the one in {model}", value(r["Mass"]), float(links["forearm"].find("inertial/mass").get("value")), 1e-5, " kg")
        check("the source of the mass is named", f"declared in {model}" in r["Mass"], r["Mass"])
        near("first principal inertia", value(r["Inertia"]), body["inertia"][0], 1e-8, " kg m2")
        for i in (0, 137, 640, len(T) - 1):
            slide(pg, i); r = rows(pg); t = T[i]
            rad = value(r["Joint elbow"].split("(")[1]); near(f"elbow angle at {t:g} s", rad, tel.at("elbow [rad]", t), 1e-4, " rad")
            near(f"elbow angle in degrees at {t:g} s", value(r["Joint elbow"]), math.degrees(tel.at("elbow [rad]", t)), 1e-2, " deg")
            near(f"elbow torque at {t:g} s", value(r["Actuator torque"]), tel.at("elbow torque [N*m]", t), 1e-4, " N m")
            near(f"plot legend: shoulder at {t:g} s", value(legend(pg)["shoulder"]), tel.at("shoulder [rad]", t), 1e-4, " rad")
        check("the joint's limit is shown", "limit 11.52" in r["Actuator torque"], r["Actuator torque"])
        check("the joint's range is shown", "143.24" in r["Its limits"] or "143.2" in r["Its limits"], r["Its limits"])
        # Steps, a click on the plot, playing
        slide(pg, 200); press(pg, "One step forward"); pg.wait_for_timeout(150)
        near("one step forward", clock(pg), T[201], 1e-6, " s"); press(pg, "One step back"); press(pg, "One step back"); pg.wait_for_timeout(150)
        near("two steps back", clock(pg), T[199], 1e-6, " s")
        a = picture(pg)
        want = pg.evaluate("() => { const c = document.querySelector('.scene-plot .chart canvas').getBoundingClientRect(); return [c.left + c.width * .7, c.top + 50]; }")
        pg.mouse.click(*want); pg.wait_for_timeout(400)
        t = clock(pg); line = pg.locator(".time-line").first.bounding_box()
        check("a click on the plot moves the playback there", abs(line["x"] - want[0]) < 2, f"clicked x {want[0]:.1f}, time line at {line['x']:.1f}, t = {t} s")
        near("and the values follow", value(legend(pg)["elbow"]), tel.at("elbow [rad]", t), 1e-4, " rad")
        check("the picture changed with the time", differs(a, picture(pg)) > 0.003)
        slide(pg, 0); press(pg, "Play"); pg.wait_for_timeout(1500); press(pg, "Pause"); t = clock(pg)
        check("playing runs in real time", 1.0 < t < 2.2, f"{t} s after 1.5 s"); x = clock(pg); pg.wait_for_timeout(400); check("pause stops it", clock(pg) == x)
        press(pg, "Back to the start"); pg.wait_for_timeout(150); check("back to the start", clock(pg) == 0)
        # Mouse and keyboard
        c = pg.locator(".scene-port canvas").nth(1).bounding_box(); X, Y = c["x"] + c["width"] / 2, c["y"] + c["height"] / 2
        a = picture(pg); pg.mouse.move(X, Y); pg.mouse.down(); pg.mouse.move(X + 90, Y + 20, steps=4); pg.mouse.up(); pg.wait_for_timeout(300); b = picture(pg)
        check("dragging turns the view", differs(a, b) > 0.02); pg.mouse.wheel(0, -300); pg.wait_for_timeout(300); a = picture(pg); check("the wheel zooms", differs(a, b) > 0.02)
        pg.keyboard.down("Shift"); pg.mouse.down(); pg.mouse.move(X - 60, Y, steps=4); pg.mouse.up(); pg.keyboard.up("Shift"); pg.wait_for_timeout(300); b = picture(pg); check("Shift and drag moves it", differs(a, b) > 0.02)
        pg.locator(".scene-port canvas").nth(1).focus(); pg.keyboard.press("ArrowLeft"); pg.keyboard.press("+"); pg.wait_for_timeout(300); a = picture(pg); check("keys turn and zoom", differs(a, b) > 0.01)
        pg.keyboard.press("."); pg.wait_for_timeout(200); near("the full stop steps", clock(pg), T[1], 1e-6, " s"); pg.keyboard.press("0"); pg.wait_for_timeout(300)
        press(pg, "Close", exact=True); names = {b["name"] for b in scene["bodies"]}; hit = None
        for k in range(120):  # somewhere in the picture there is an arm
            pg.mouse.click(c["x"] + c["width"] * (0.3 + 0.4 * (k % 12) / 11), c["y"] + c["height"] * (0.25 + 0.5 * (k // 12) / 9))
            if pg.locator(".scene-card h2").count():
                hit = pg.locator(".scene-card h2").first.inner_text(); break
        check("a click on a part chooses it", hit in names and hit != "world", hit)
        # Everything that can be shown
        a = picture(pg); show(pg, "Joint axes and limits"); b = picture(pg); check("joint axes", differs(a, b) > 0.0005); show(pg, "Frames of the parts"); a = picture(pg); check("frames", differs(a, b) > 0.0005)
        show(pg, "Centres of mass"); b = picture(pg); check("centres of mass", differs(a, b) > 0.0005); show(pg, "What collides"); a = picture(pg); check("collision shapes", differs(a, b) > 0.001)
        follows(pg, block, (150, 480)); part(pg, block); slide(pg, 500)
        # Any recorded channel
        press(pg, "Choose channels"); pg.get_by_label("Find a channel").fill("shoulder"); pg.get_by_label("shoulder current", exact=True).check(); pg.get_by_label("shoulder temperature", exact=True).check(); press(pg, "Plot", exact=True); pg.wait_for_timeout(700)
        t = T[500]; near("channel: shoulder current", value(legend(pg, 1)["shoulder current"]), tel.at("shoulder current [A]", t), 1e-3, " A"); near("channel: winding temperature", value(legend(pg, 2)["shoulder temperature"]), tel.at("shoulder temperature [degC]", t), 2e-3, " degC")
    with page() as pg:
        go(pg, f"{ARM}/run/{CARRY['id']}"); slide(pg, 330); shot(pg, "motion-dark", "arm-dark")


def sensors():
    """Contacts, rays and camera pictures of the falling box."""
    tel, scene = Telemetry(FOLDER[BENCH], FALL["id"]), scene_of(BENCH, FALL["id"])
    last = len(scene["time"]) - 1
    with page(theme="light") as pg:
        go(pg, f"{BENCH}/run/{FALL['id']}"); part(pg, "crate"); slide(pg, last); r = rows(pg)
        # At rest the ground carries the weight: 1.5 kg x 9.80665 m/s2.
        near("contact force on the resting crate", value(r["Contacts on its surface"].split("together")[1]), 1.5 * 9.80665, 0.01 * 1.5 * 9.80665, " N")
        near("height of the resting crate", float(r["Position"].replace("−", "-").split(",")[2].split("m")[0].replace("\u00a0", "").strip()), tel.at("crate z [m]", scene["time"][last]), 1e-5, " m")
        a = picture(pg); show(pg, "Contact forces"); b = picture(pg); check("contact force arrows", differs(a, b) > 0.0003); show(pg, "Contact forces"); show(pg, "Sensor rays"); a = picture(pg); check("lidar rays", differs(a, b) > 0.0003); show(pg, "Sensor rays")
        im = scene["images"][0]; shown = pg.evaluate("() => { const c = document.querySelector('.scene-cams canvas'); return [c.width, c.height, [...c.getContext('2d').getImageData(0, 0, c.width, c.height).data].filter((_, i) => i % 4 === 0)]; }")
        k = max(i for i, t in enumerate(im["times"]) if t <= scene["time"][last] + 1e-9)
        check("the depth picture is the recorded one", shown[:2] == [im["width"], im["height"]] and shown[2] == im["data"][k], f"{im['width']} by {im['height']}, taken at {im['times'][k]} s")
        slide(pg, 30); shot(pg, "sensors-light"); slide(pg, last); shot(pg, "contacts-light")


def vehicles():
    """The rover and the quadcopter on their way."""
    for project, run, name, doc, at in ((ROVER, COURSE, "chassis", "rover-dark", 0.5), (QUAD, MISSION, "quad", "quadcopter-dark", 0.42)):
        tel, scene = Telemetry(FOLDER[project], run["id"]), scene_of(project, run["id"]); T = scene["time"]
        with page() as pg:
            go(pg, f"{project}/run/{run['id']}"); check(f"{name}: what is plotted first is where it goes", pg.get_by_label("What to plot").first.input_value() == f"sb{name}", pg.get_by_label("What to plot").first.input_value())
            for f in (0.3, at):
                i = int(f * len(T)); slide(pg, i); l = legend(pg); [near(f"{name}: {a} at {T[i]:g} s", value(l[a]), tel.at(f"{name} {a} [m]", T[i]), 1e-4, " m") for a in "xyz"]
            if scene.get("rays"):
                a = picture(pg); show(pg, "Sensor rays"); check(f"{name}: its lidar rays are drawn", differs(a, picture(pg)) > 0.002, f"{scene['rays'][0]['index'][i + 1] - scene['rays'][0]['index'][i]} recorded at this time"); show(pg, "Sensor rays")
            a = picture(pg); show(pg, "Paths"); check(f"{name}: planned and true path are drawn", differs(a, picture(pg)) > 0.001, [p["name"] for p in scene["paths"]]); show(pg, "Paths")
            a = picture(pg); show(pg, "Markers"); check(f"{name}: waypoints are drawn", differs(a, picture(pg)) > 0.0002, f"{len(scene['markers'])} markers"); show(pg, "Markers"); shot(pg, f"{name}-overview", doc if name == "chassis" else "")
            follows(pg, name, (int(0.3 * len(T)), int(at * len(T)))); slide(pg, int(at * len(T))); press(pg, "Parts", exact=True); [press(pg, "Zoom in") for _ in range(2)]; shot(pg, f"{name}-followed", doc if name == "quad" else "")


def findings():
    """Check and Inspect from the lab page, on a model that is not complete."""
    with page() as pg:
        go(pg, f"{IMPORT}/lab", ".lab-rows li"); pg.wait_for_timeout(500)
        def result(op):
            r = next(x for x in do("runs", project=IMPORT) if x["operation"] == op); pg.wait_for_selector(".run .tabs [role=tab]", timeout=30000); pg.wait_for_timeout(700)
            return wait_run(IMPORT, r["id"])
        press(pg, "Check: Incomplete"); pg.wait_for_selector(".diagnostics li", timeout=30000); r = result("experiment.check")
        check("Check says that it cannot be simulated", "cannot be simulated" in pg.locator(".run-body").inner_text() and r["metrics"]["ready"]["value"] == 0, f"{r['metrics']['errors']['value']} errors")
        pg.locator(".diagnostics button").click(); texts = pg.locator(".diagnostics li > span").all_inner_texts(); want = [d["message"] for d in r["diagnostics"]]
        check("every finding can be read", texts == want and len(want) > 4, f"{len(texts)} of {len(want)}"); check("a finding names its place in the file", pg.locator(".diagnostics a", has_text="models/incomplete.urdf:").count() > 0); shot(pg, "check-dark")
        press(pg, "Inspect in 3-D: incomplete.urdf"); pg.wait_for_selector(".scene-port canvas", timeout=30000); r = result("model.inspect"); scene = scene_of(IMPORT, r["id"])
        check("Inspect shows the model", differs(picture(pg), picture(pg) * 0 + picture(pg)[5, 5]) > 0.01); none = next(b for b in scene["bodies"] if not b.get("mass") and b["name"] == "gripper"); part(pg, none["name"])
        check("a part without a mass says so", rows(pg)["Mass"].startswith("none recorded"), rows(pg)["Mass"]); shot(pg, "inspect-dark")
        go(pg, f"{IMPORT}/lab/experiments/incomplete.json"); press(pg, "Simulate", exact=True); pg.wait_for_selector(".exp-result .alert", timeout=30000); pg.wait_for_timeout(800)
        check("simulating it is refused with the reasons", "torque_constant" in pg.locator(".exp-result .alert").inner_text()); check("and the page says that it failed", "The newest simulation failed" in pg.locator(".exp-state").inner_text(), pg.locator(".exp-state").inner_text().split("\n")[0])
        # An experiment that nothing has looked at yet
        go(pg, f"{IMPORT}/lab/experiments/completed.json", ".exp-setup .empty"); shot(pg, "setup-empty"); press(pg, "Check and show in 3-D"); pg.wait_for_selector(".scene-pose", timeout=30000); pg.wait_for_timeout(500)
        check("checking an experiment draws it without simulating", "not been simulated" in pg.locator(".exp-state").inner_text() and not any(x["operation"] == "robot.simulate" and x["status"] == "succeeded" for x in do("runs", project=IMPORT))); shot(pg, "setup-checked")


def setup():
    """The lab page: posing, editing, saving, conflicts, simulating."""
    path, file = "experiments/drop.json", FOLDER[BENCH] / "experiments" / "drop.json"
    with page() as pg:
        go(pg, f"{BENCH}/lab", ".lab-rows li"); pg.wait_for_timeout(500)
        check("the lab lists the experiments and models", pg.get_by_role("link", name="Drop beside a rig").count() > 0 and pg.get_by_role("link", name="rig.xml").count() > 0)
        pg.get_by_role("link", name="Set up: Drop beside a rig").click(); pg.wait_for_selector(".scene-pose"); pg.wait_for_timeout(800)
        state = lambda: pg.locator(".exp-state").inner_text()
        check("an unchanged file counts as simulated", "used exactly this file" in state(), state()[:60]); check("the set-up is not called a result", "Set-up, not a result" in pg.locator(".exp-note").inner_text())
        a = picture(pg)
        pg.get_by_label("Joint pan, value").fill("40"); pg.keyboard.press("Enter"); pg.get_by_label("Joint lift, value").fill("9"); pg.keyboard.press("Enter"); pg.wait_for_timeout(300)
        check("a joint stops at its limit", float(pg.get_by_label("Joint lift, value").input_value()) == 0.3, pg.get_by_label("Joint lift, value").input_value()); check("the picture follows the joints", differs(a, picture(pg)) > 0.002)
        # The numbers and the arrows of a free thing
        pg.locator(".scene-free > summary", has_text="crate").click(); pg.get_by_label("crate, yaw").fill("30"); pg.keyboard.press("Enter"); pg.get_by_label("crate, x", exact=True).fill("0.7"); pg.keyboard.press("Enter"); pg.wait_for_timeout(300)
        tip = pg.evaluate("""() => { const c = document.querySelectorAll('.scene-port canvas')[1], g = c.getContext('2d'), d = g.getImageData(0, 0, c.width, c.height).data, blue = []; for (let i = 0; i < d.length; i += 4) if (d[i] < 70 && d[i+1] > 120 && d[i+1] < 160 && d[i+2] > 220 && d[i+3] > 250) blue.push([(i / 4) % c.width, Math.floor(i / 4 / c.width)]); const s = devicePixelRatio || 1, r = c.getBoundingClientRect(), up = blue.filter(p => p[1] < c.height - 90), y = Math.min(...up.map(p => p[1])), at = up.filter(p => p[1] < y + 6); return [r.left + at.reduce((t, p) => t + p[0], 0) / at.length / s, r.top + (y + 14) / s]; }""")
        z = float(pg.get_by_label("crate, z", exact=True).input_value()); pg.mouse.move(*tip); pg.mouse.down(); pg.mouse.move(tip[0], tip[1] - 40, steps=5); pg.mouse.up(); pg.wait_for_timeout(300)
        xyz = [float(pg.get_by_label(f"crate, {a}", exact=True).input_value()) for a in "xyz"]; check("dragging the blue arrow lifts the crate and nothing else", xyz[2] > z + 0.02 and xyz[:2] == [0.7, 0.0], f"z {z} to {xyz[2]}")
        pg.get_by_label("crate, z", exact=True).fill("0.45"); pg.keyboard.press("Enter")
        # The form
        d = pg.get_by_label("simulation.duration"); d.fill("soon"); check("text where a number belongs is refused", pg.locator(".field-error:visible").count() == 1 and pg.get_by_role("button", name="Save", exact=True).is_disabled()); d.fill("1.5 s")
        pg.locator(".sec > summary", has_text="Sensors").click(); pg.locator(".sec > summary", has_text="lidar").click(); pg.get_by_label("sensors[lidar].noise", exact=True).fill("1 cm"); pg.wait_for_timeout(200)
        s = state(); check("unsaved changes are listed", "6 changes not saved and not simulated" in s and "simulation.duration 2 s → 1.5 s" in s, s.split("\n")[0]); box = pg.evaluate("() => { const r = document.querySelector('.exp-left').getBoundingClientRect(); return [r.top, r.bottom, innerHeight]; }"); check("and that there are some stays in sight", "6 changes not saved" in pg.locator(".exp-left").inner_text() and 0 < box[0] < box[1] <= box[2], box)
        press(pg, "6 changes not saved"); pg.wait_for_timeout(700); shot(pg, "setup-dark")
        was = file.read_text(); press(pg, "Save", exact=True); pg.wait_for_timeout(700); now = json.loads(file.read_text())
        check("saved: joints", now["initial"]["joints"] == {"tilt": "10 deg", "pan": "40 deg", "lift": "0.3 m"}, now["initial"]["joints"])
        crate = now["world"]["objects"][0]; check("saved: the crate", crate["pos"] == [0.7, 0, 0.45] and abs(crate["rpy"][2] - math.pi / 6) < 1e-7, [crate["pos"], crate["rpy"]])
        check("saved: form values", now["simulation"]["duration"] == "1.5 s" and now["sensors"][0]["noise"] == "1 cm")
        changed = [l for l in file.read_text().split("\n") if l not in was.split("\n")]; check("only the changed lines of the file differ", len(changed) < 22, f"{len(changed)} new lines")
        check("saved changes count as not simulated", "saved but not simulated yet" in state(), state().split("\n")[0])
        # Somebody else writes the file
        pg.get_by_label("simulation.seed").fill("11"); other = json.loads(file.read_text()); other["title"] = "Changed by somebody else"; file.write_text(json.dumps(other, indent=2))
        press(pg, "Save", exact=True); pg.wait_for_timeout(500); check("a file changed elsewhere is not overwritten", json.loads(file.read_text())["title"] == "Changed by somebody else" and json.loads(file.read_text())["simulation"]["seed"] == 3 and pg.get_by_text("Someone else changed this file").count() == 1)
        check("the browser notes the refused write and nothing else", len(console) == 1 and "409" in console.pop(), console)
        press(pg, "Load it and keep my changes"); pg.wait_for_timeout(700); check("both changes are kept", pg.get_by_role("heading", name="Changed by somebody else").count() == 1 and "simulation.seed 3 → 11" in state(), state().split("\n")[:2])
        press(pg, "Save and simulate"); pg.wait_for_selector(".exp-result .scene-port canvas", timeout=60000); pg.wait_for_timeout(1200)
        run = sorted(os.listdir(FOLDER[BENCH] / "runs"))[-1]; rec = do("get_run", project=BENCH, run=run); tel = Telemetry(FOLDER[BENCH], run)
        check("the simulation used the saved values", tel.t[-1] == 1.5 and abs(tel.at("pan [rad]", 0) - math.radians(40)) < 1e-9 and abs(tel.at("crate z [m]", 0) - 0.45) < 1e-9 and abs(tel.at("lift [m]", 0) - 0.3) < 1e-9, f"ends at {tel.t[-1]} s")
        check("and the page says so", "used exactly this file" in state() and run[-6:] in state(), state()[:80])
        r = pg.evaluate("() => document.querySelector('.exp-result .scene-play output').textContent"); check("its motion is shown", "1.5 s" in r.replace("\u00a0", " "), r)
        # As a study
        press(pg, "As a study"); pg.get_by_label("Title of the new study").fill("Drop test"); press(pg, "Run", exact=True); pg.wait_for_timeout(2500)
        check("it can run as a saved study", (FOLDER[BENCH] / "studies" / "drop-test.json").exists() and any(r.get("study") == "drop-test" for r in do("runs", project=BENCH)))
    file.write_text(json.dumps(DROP, indent=2) + "\n")
    with page() as pg:  # for the documentation: the example, with changes that are then dropped
        go(pg, f"{ARM}/lab/experiments/pick-and-place.json", ".scene-pose"); part(pg, "block"); press(pg, "Parts", exact=True); pg.get_by_label("Joint elbow, value").fill("-70"); pg.keyboard.press("Enter"); pg.get_by_label("parameters.block").fill("0.7 kg")
        shot(pg, "setup-arm", "setup-dark"); check("nothing was written without saving", json.loads((FOLDER[ARM] / "experiments/pick-and-place.json").read_text())["parameters"]["block"] == "0.5 kg")
    # A pose taken from a recorded run
    with page() as pg:
        go(pg, f"{BENCH}/run/{FALL['id']}"); press(pg, "Move by hand"); pg.get_by_label("Joint pan, value").fill("-25"); pg.keyboard.press("Enter"); press(pg, "Use as the start"); pg.wait_for_selector(".exp-state"); pg.wait_for_timeout(1500)
        check("a pose made in a run is carried to its experiment", "initial.joints.pan nothing → -25 deg" in pg.locator(".exp-state").inner_text(), pg.locator(".exp-state").inner_text().split("\n")[1])


def live():
    """A running job: live plots, reload, closing the page."""
    run = do("run", project=BENCH, operation="robot.simulate", params={"experiment": "experiments/drop.json", "duration": "1500 s"}, title="A long drop")["id"]
    points = "() => new Promise(r => { const c = document.querySelector('.live-plots .chart canvas'); r(document.querySelectorAll('.live-plots .scene-plot').length); })"
    samples = lambda: len(do("telemetry", project=BENCH, run=run, after=0, limit=5000)["samples"])
    with page() as pg:
        go(pg, f"{BENCH}/run/{run}", ".live-plots .chart canvas"); pg.wait_for_timeout(2500)
        check("live plots appear", pg.evaluate(points) >= 1, f"{pg.evaluate(points)} plots, {samples()} samples"); p0 = pg.locator(".progress-text").inner_text(); pg.wait_for_timeout(1500); p1 = pg.locator(".progress-text").inner_text(); check("progress moves", p0 != p1, f"{p0} then {p1}")
        shot(pg, "live-dark"); n = samples(); pg.reload(); pg.wait_for_selector(".live-plots .chart canvas", timeout=30000); pg.wait_for_timeout(800)
        check("the plots come back after a reload", pg.evaluate(points) >= 1); check("the job went on", do("get_run", project=BENCH, run=run)["status"] == "running" and samples() >= n)
    time.sleep(1.5)
    check("closing the page does not stop the job", do("get_run", project=BENCH, run=run)["status"] == "running" and samples() > n, f"{n} then {samples()} samples")
    with page() as pg:
        go(pg, f"{BENCH}/lab/experiments/drop.json", ".exp-result .live-plots .chart canvas"); check("the lab shows a running simulation at once", pg.locator(".exp-result").is_visible())
        press(pg, "Cancel", exact=True); pg.wait_for_timeout(1500)
    check("cancel stops it", wait_run(BENCH, run, 15)["status"] == "cancelled")
    # A flight as it happens, with what its plots are of
    run = do("run", project=QUAD, operation="robot.simulate", params={"experiment": "experiments/mission.json"}, title="Around the room")["id"]
    with page() as pg:
        go(pg, f"{QUAD}/run/{run}", ".live-plots .chart canvas"); pg.wait_for_timeout(2200); shot(pg, "live-flight", "live-dark"); wait_run(QUAD, run); pg.wait_for_selector(".scene-port canvas", timeout=30000)
        check("the recorded motion takes the place of the preview", pg.locator(".live-plots").count() == 0 and pg.get_by_role("tab", name="Motion").count() == 1)


def compare():
    """Two runs over one another."""
    a, b = CARRY, PID
    with page() as pg:
        go(pg, f"{ARM}/compare/{a['id']},{b['id']}"); pg.wait_for_timeout(1500); slide(pg, 420); pg.wait_for_timeout(300)
        t = json.load(open(FOLDER[ARM] / "runs" / a["id"] / "views" / "0.json"))["scene"]["time"][420]; l = legend(pg); ta, tb = Telemetry(FOLDER[ARM], a["id"]), Telemetry(FOLDER[ARM], b["id"])
        near("first run at the shared time", value(l["elbow"]), ta.at("elbow [rad]", t), 1e-4, " rad"); near("second run at the same time", value(l[f"elbow · {b['id'][-6:]}"]), tb.at("elbow [rad]", t), 1e-4, " rad")
        check("both runs are named in the picture", pg.locator(".scene-key > span").count() == 2)
        cells = pg.evaluate("() => Object.fromEntries([...document.querySelectorAll('.view[data-type=table] tbody tr')].map(r => [r.cells[0].textContent, [...r.cells].slice(1).map(c => c.title || c.textContent)]))")
        for m in ("tool_error_max", "shoulder_electrical_energy"):
            x, y, c = a["metrics"][m], b["metrics"][m], cells[m]
            near(f"difference of {m}", float(c[3]), y["value"] - x["value"], 1e-12 + 1e-9 * abs(y["value"]), " " + x["unit"]); check(f"unit of {m}", c[0] == x["unit"], c[0]); near(f"relative difference of {m}", float(c[4]), (y["value"] - x["value"]) / x["value"] * 100, 1e-6, " %")
        shot(pg, "compare-dark")
    # Far enough apart to see: the carrying run and the one that lifts fast
    with page(theme="light") as pg:
        go(pg, f"{ARM}/compare/{a['id']},{LIFT['id']}"); pg.wait_for_timeout(1500); slide(pg, 110); pg.wait_for_timeout(400); before = picture(pg); pg.locator(".scene-key .ui-button").first.click(); pg.wait_for_timeout(500)
        check("the second motion is drawn as a ghost", differs(before, picture(pg)) > 0.005); pg.get_by_label("Compare with another run").select_option(index=1); pg.wait_for_timeout(1500); check("another run can be added", pg.locator(".scene-key > span").count() == 2)
        go(pg, f"{ARM}/runs", ".runs"); go(pg, f"{ARM}/compare/{a['id']},{LIFT['id']}"); pg.wait_for_timeout(1500); slide(pg, 110); shot(pg, "compare-light", "compare-light")


TARGETS = """() => [...document.querySelectorAll('#main button, #main a.ui-button, #main input:not([type=checkbox]):not([type=radio]), #main select, #main summary, .topbar button, .tabbar > *')].filter(e => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0 && getComputedStyle(e).visibility !== 'hidden'; })
  .map(e => { const r = e.getBoundingClientRect(); return [e.getAttribute('aria-label') || e.textContent.trim().slice(0, 30) || e.className, Math.round(r.width), Math.round(r.height)]; }).filter(x => x[2] < 43.5 || x[1] < 43.5)"""
WIDE = "() => [document.documentElement.scrollWidth - innerWidth, document.querySelector('#main').scrollWidth - document.querySelector('#main').clientWidth]"


def phone(url=None, name="phone"):
    """390 by 844 with a finger."""
    with page(390, 844, "light", touch=True, scale=2, url=url) as pg:
        for where, label in ((f"{ARM}/lab", "lab"), (f"{ARM}/run/{CARRY['id']}", "run"), (f"{ARM}/lab/experiments/pick-and-place.json", "setup"), (f"{ARM}/compare/{CARRY['id']},{PID['id']}", "compare")):
            go(pg, where, ".lab-rows li" if label == "lab" else ".scene-port canvas"); pg.wait_for_timeout(600)
            check(f"{name}, {label}: no sideways scrolling", pg.evaluate(WIDE) == [0, 0], pg.evaluate(WIDE)); small = pg.evaluate(TARGETS); check(f"{name}, {label}: everything to tap is 44 px", not small, small[:6])
            shot(pg, f"{name}-{label}", {"run": "phone-run", "setup": "phone-setup"}.get(label, "") if name == "phone" else "")
        go(pg, f"{ARM}/run/{CARRY['id']}"); part(pg, next(o["name"] for o in setting(ARM, CARRY["id"])["world"]["objects"] if not o.get("fixed"))); pg.evaluate("() => document.querySelector('.scene-port').scrollIntoView({ block: 'center' })"); pg.wait_for_timeout(300)
        cdp, c = pg.context.new_cdp_session(pg), pg.locator(".scene-port canvas").nth(1).bounding_box(); X, Y = c["x"] + 190, c["y"] + 130
        touch = lambda kind, *pts: cdp.send("Input.dispatchTouchEvent", {"type": kind, "touchPoints": [{"x": x, "y": y, "id": i} for i, (x, y) in enumerate(pts)]})
        a, top = picture(pg), pg.evaluate("() => document.querySelector('#main').scrollTop"); touch("touchStart", (X, Y)); [touch("touchMove", (X + 12 * i, Y + 3 * i)) for i in range(1, 7)]; touch("touchEnd"); pg.wait_for_timeout(400); b = picture(pg)
        check(f"{name}: one finger turns the view and does not scroll the page", differs(a, b) > 0.02 and pg.evaluate("() => document.querySelector('#main').scrollTop") == top)
        touch("touchStart", (X - 30, Y), (X + 30, Y)); [touch("touchMove", (X - 30 - 8 * i, Y), (X + 30 + 8 * i, Y)) for i in range(1, 7)]; touch("touchEnd"); pg.wait_for_timeout(400); check(f"{name}: two fingers zoom", differs(b, picture(pg)) > 0.02)
        pg.get_by_role("button", name="Play", exact=True).tap(); pg.wait_for_timeout(900); pg.get_by_role("button", name="Pause", exact=True).tap(); check(f"{name}: plays", clock(pg) > 0.3, clock(pg))


class Prefix(http.server.BaseHTTPRequestHandler):
    """A stand-in for a gateway like Sol's: the app under a path, in a frame."""
    protocol_version = "HTTP/1.1"

    def log_message(self, *a): pass

    def do_GET(self): self.pass_on()

    def do_POST(self): self.pass_on()

    def pass_on(self):
        if self.path == "/":
            b = b'<!doctype html><meta name=viewport content="width=device-width"><style>body{margin:0}iframe{border:0;width:100vw;height:100vh}</style><iframe src="/apps/crimson/?token=' + TOKEN.encode() + b'"></iframe>'
            self.send_response(200); self.send_header("Content-Type", "text/html"); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b); return
        if not self.path.startswith("/apps/crimson/"):
            self.send_error(404); return
        c = http.client.HTTPConnection("127.0.0.1", PORT, timeout=600); body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        c.request(self.command, self.path[len("/apps/crimson"):], body or None, {k: v for k, v in self.headers.items() if k.lower() not in ("host", "connection", "accept-encoding")})
        r = c.getresponse(); self.send_response(r.status)
        for k, v in r.getheaders():
            if k.lower() not in ("transfer-encoding", "connection", "content-length"): self.send_header(k, v)
        self.send_header("Connection", "close"); self.end_headers(); self.close_connection = True
        try:
            while True:
                b = r.read1(65536)
                if not b: break
                self.wfile.write(b); self.wfile.flush()
        except OSError: pass


def framed():
    """Inside a frame and under a path, as the Sol app is shown."""
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Prefix); srv.daemon_threads = True; threading.Thread(target=srv.serve_forever, daemon=True).start()
    ctx = BROWSER.new_context(viewport={"width": 390, "height": 844}, color_scheme="dark", has_touch=True, is_mobile=True, device_scale_factor=2); pg = ctx.new_page()
    pg.on("console", lambda m: console.append("framed: " + m.text) if m.type == "error" else None); pg.on("pageerror", lambda e: console.append("framed: " + str(e)))
    pg.goto(f"http://127.0.0.1:{srv.server_address[1]}/"); f = pg.frame_locator("iframe"); f.locator("#main").wait_for(timeout=30000); fr = pg.frames[1]
    fr.evaluate("h => { location.hash = h; }", f"#/p/{ARM}/run/{CARRY['id']}"); f.locator(".scene-port canvas").first.wait_for(timeout=30000); pg.wait_for_timeout(1500)
    check("framed: the 3-D view and plots load under a path", f.locator(".scene-plot .legend b").first.inner_text() != ""); check("framed: no sideways scrolling", fr.evaluate(WIDE) == [0, 0])
    run = do("run", project=BENCH, operation="robot.simulate", params={"experiment": "experiments/drop.json", "duration": "600 s"}, title="Seen in a frame")["id"]
    fr.evaluate("h => { location.hash = h; }", f"#/p/{BENCH}/run/{run}"); f.locator(".live-plots .chart canvas").first.wait_for(timeout=30000); was = f.locator(".progress-text").inner_text(); pg.wait_for_timeout(2500)
    check("framed: live progress arrives", f.locator(".progress-text").count() and f.locator(".progress-text").inner_text() != was, was); do("cancel", project=BENCH, run=run); pg.wait_for_timeout(300)
    pg.screenshot(path=str(OUT / "framed.png")); ctx.close(); srv.shutdown()


def hostile():
    """Scenes that no solver of ours writes."""
    import copy
    good = json.load(open(FOLDER[BENCH] / "runs" / FALL["id"] / "views" / "0.json")); evil = '<img src=x onerror="window.pwned=1"><script>window.pwned=1</script>'
    def case(f):
        v = copy.deepcopy(good); v["scene"] = f(v["scene"]) or v["scene"]; return v
    def rename(s):
        for b in s["bodies"]: b["name"] = evil + b["name"]; b["parent"] = evil + b.get("parent", ""); b["info"] = {"mass": evil, evil: evil, "__proto__": evil}; b["geoms"] = b.get("geoms", [])
        for j in s["joints"]: j["name"] = evil + j["name"]; j["body"] = evil + j["body"]
        s["markers"] = [{"name": evil, "pos": [0, 0, 1]}]; s["paths"] = [{"name": evil, "points": [0, 0, 0, 1, 1, 1]}]; s["images"][0]["name"] = evil
    def holes(s):
        for b in s["bodies"]: b["pos"] = [None if i % 7 == 3 else x for i, x in enumerate(b["pos"])]; b["quat"] = [None if i % 5 == 0 else x for i, x in enumerate(b["quat"])]; b["mass"] = None
        for j in s["joints"]: j["q"] = [None] * len(j.get("q", [])); j["range"] = [None, 1]; j["axis"] = [0, 0, 0]
        s["contacts"]["points"] = [None if i % 3 == 0 else x for i, x in enumerate(s["contacts"]["points"])]
    def sizes(s):
        s["bodies"][1]["pos"] = s["bodies"][1]["pos"][:-2]; s["bodies"][2]["geoms"] = [{"type": "box", "size": [-1, 1e300, "x"]}, {"type": "box"}, {"type": "tesseract", "size": [1]}, {"type": "mesh", "mesh": {"positions": [0, 0, 0], "triangles": [0, 1, 99]}}, {"type": "mesh"}, None, 7]
        s["contacts"]["index"] = [0, 99999999, -3]; s["rays"][0]["index"] = [5, 1]; s["images"][0]["width"] = 1e9; s["time"][5] = -4
    def loop(s):
        n = [b["name"] for b in s["bodies"]]
        for i, b in enumerate(s["bodies"]): b["parent"] = n[(i + 1) % len(n)]
    def huge(s):
        n = 500; p = [c for i in range(n) for j in range(n) for c in (i / n, j / n, 0.1 * math.sin(i / 20) * math.cos(j / 20))]; t = [v for i in range(n - 1) for j in range(n - 1) for a in [i * n + j] for v in (a, a + 1, a + n, a + 1, a + n + 1, a + n)]
        s["bodies"][1]["geoms"] = [{"type": "mesh", "mesh": {"positions": p, "triangles": t}}]
    def many(s):
        s["bodies"] += [{"name": f"part {i}", "parent": "world", "pos": [i % 60 * 0.1, i // 60 * 0.1, 0], "quat": [1, 0, 0, 0], "geoms": [{"type": "box", "size": [0.02, 0.02, 0.02]}]} for i in range(6000)]
    cases = {"HTML in every name": rename, "holes in the numbers": holes, "sizes and indices that do not fit": sizes, "parts that are their own ancestors": loop, "a mesh of 500 000 triangles": huge, "6000 more parts": many,
             "no bodies": lambda s: {"time": [0, 1]}, "nothing at all": lambda s: {}, "wrong types": lambda s: {"time": "now", "bodies": {"a": 1}, "joints": 5, "contacts": [], "rays": "x", "images": [1], "markers": None, "paths": [{}]}}
    for name, f in cases.items():
        v, before = case(f), len(console); body = json.dumps({"result": v})
        with page() as pg:
            def answer(route):
                if (json.loads(route.request.post_data) or {}).get("index", 0) == 0: route.fulfill(status=200, content_type="application/json", body=body)
                else: route.continue_()
            pg.route("**/api/v1/actions/view", answer); t0 = time.time(); go(pg, f"{BENCH}/run/{FALL['id']}", ".view"); pg.wait_for_timeout(500); ready = time.time() - t0
            if pg.locator(".scene-tools").count():
                press(pg, "Parts", exact=True)
                tree = pg.locator(".scene-tree").get_by_role("treeitem")  # not the files at the side, which are a tree too
                if tree.count(): tree.last.click()
                press(pg, "What to show"); [pg.locator(".pop input[type=checkbox]").nth(i).click() for i in range(pg.locator(".pop input[type=checkbox]").count())]; pg.keyboard.press("Escape")
                if pg.get_by_role("button", name="Move by hand").count(): press(pg, "Move by hand"); pg.wait_for_timeout(200); press(pg, "Move by hand")
                if pg.locator(".scene-play:not([hidden])").count(): press(pg, "Play", exact=True); pg.wait_for_timeout(600)
            note = pg.locator(".scene-note").inner_text() if pg.locator(".scene-note").count() else ""
            bad = pg.evaluate("() => window.pwned || document.querySelectorAll('#main img, #main script').length"); shot(pg, "hostile-" + re.sub(r"\W+", "-", name.lower()))
            pg.unroute("**/api/v1/actions/view"); pg.get_by_role("tab", name="Joint positions").click(); pg.wait_for_selector(".view[data-type=plot] canvas"); ok = not bad and len(console) == before
            check(f"hostile: {name}", ok, f"{note or 'no note'}; ready in {ready:.1f} s" if ok else console[before:] or "script ran")


def speed():
    """Frame times and memory on the largest run here, drawn by software."""
    cpu = next((l.split(":")[1].strip() for l in open("/proc/cpuinfo") if l.startswith("model name")), platform.machine())
    numbers["machine"] = f"{os.cpu_count()} cores of {cpu}, no graphics card (SwiftShader), {os.getloadavg()[0]:.1f} processes busy in the minute before"
    for theme, size in (("dark", (1440, 900)), ("light", (390, 844))):
        with page(*size, theme) as pg:
            # Counted are the pictures that the page draws, not the browser's frames: the page
            # leaves frames out while the last picture is not finished.
            go(pg, f"{BIG[0]}/run/{BIG[1]['id']}"); pg.wait_for_timeout(1000); show(pg, "Trails")
            n, half, most, heap = pg.evaluate("""async () => {
                const P = WebGL2RenderingContext.prototype, clear = P.clear, a = []; let was = 0; P.clear = function (...x) { const now = performance.now(); if (was) a.push(now - was); was = now; return clear.apply(this, x); };
                document.querySelector('[aria-label="Play"]').click(); const t0 = performance.now();
                await new Promise(done => { const f = () => { performance.now() - t0 < 12000 && document.querySelector('[aria-label="Pause"]') ? requestAnimationFrame(f) : done(); }; requestAnimationFrame(f); });
                document.querySelector('[aria-label="Pause"]')?.click(); P.clear = clear; a.sort((x, y) => x - y); return [a.length, a[a.length >> 1], a[Math.floor(a.length * .95)], performance.memory?.usedJSHeapSize / 1e6]; }""")
            size_ = (FOLDER[BIG[0]] / "runs" / BIG[1]["id"] / "views" / "0.json").stat().st_size / 1e6; label = f"{size[0]} by {size[1]}"
            numbers[f"playback, {label}"] = f"{BIG[1]['title']}, scene of {size_:.1f} MB, {n} pictures in 12 s: median {half:.1f} ms, 95 % below {most:.1f} ms between them; {heap:.0f} MB of JavaScript memory"
            check(f"plays smoothly at {label}", half < 50 and n > 120, numbers[f"playback, {label}"])


PARTS = [kinematics, playback, sensors, vehicles, findings, setup, live, compare, phone, framed, hostile, speed]

from playwright.sync_api import sync_playwright
BIN = str(Path(opt.crimson).resolve()) if opt.crimson else str(TMP / "crimson")
server = None
try:
    if not opt.crimson:
        subprocess.run(["go", "build", "-o", BIN, "./cmd/crimson"], cwd=ROOT, check=True)
    PORT = free_port(); log = open(TMP / "server.log", "w+")
    server = subprocess.Popen([BIN, "serve", "--listen", f"127.0.0.1:{PORT}"], env=ENV, stdout=log, stderr=subprocess.STDOUT)
    for _ in range(100):
        time.sleep(0.1); m = re.search(r"http\S+token=(\S+)", open(TMP / "server.log").read())
        if m: break
    else:
        raise SystemExit("the server did not start:\n" + open(TMP / "server.log").read())
    URL, TOKEN = m.group(0), m.group(1)
    c = http.client.HTTPConnection("127.0.0.1", PORT); c.request("GET", f"/?token={TOKEN}"); SESSION = c.getresponse().getheader("Location").split("#session=")[1]
    FOLDER = {}
    def project(name, **k):
        p = do("project_create", name=name, **k); FOLDER[p["id"]] = Path(p["path"]); return p["id"]
    print("Running the simulations", flush=True)
    ARM, BENCH = project("Robot arm", example="robot-arm"), project("Bench")
    do("write_file", project=BENCH, path="models/rig.xml", text=RIG); do("write_file", project=BENCH, path="experiments/drop.json", text=json.dumps(DROP, indent=2) + "\n")
    CARRY, PID, LIFT, FALL = run_study(ARM, "pick-and-place"), run_study(ARM, "plain-pid"), simulate(ARM, "experiments/fast-lift.json"), simulate(BENCH, "experiments/drop.json")
    ROVER, QUAD, IMPORT = project("Mobile robot", example="mobile-robot"), project("Quadcopter", example="quadcopter"), project("Model import", example="model-import")
    COURSE, MISSION = run_study(ROVER, "course"), run_study(QUAD, "mission"); BIG = (ROVER, COURSE)
    with sync_playwright() as p:
        BROWSER = p.chromium.launch(executable_path=opt.browser or None, args=ARGS + ["--enable-precise-memory-info"])
        for part_ in PARTS:
            if opt.only and not any(w in part_.__name__ for w in opt.only.split(",")):
                continue
            print(part_.__doc__.strip().split("\n")[0], flush=True)
            try: part_()
            except Exception as e: check(f"{part_.__name__} ran to its end", False, f"{type(e).__name__}: {str(e)[:900]}")
        BROWSER.close()
    check("no errors in the browser's console", not console, console[:8] or "none")
finally:
    if server: server.terminate(); server.wait(20)
    if opt.keep: print("Kept in", TMP)
    else: shutil.rmtree(TMP, ignore_errors=True)
print("\nMeasured"); [print(f"  {k}: {v}") for k, v in numbers.items()]
bad = [n for n, ok in results if not ok]
print(f"\n{len(results) - len(bad)} of {len(results)} checks pass" + (": failed " + "; ".join(bad) if bad else "")); sys.exit(1 if bad else 0)
