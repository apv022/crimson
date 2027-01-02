#!/usr/bin/env python3
"""Crimson on two real Sol nodes of one owner, on this computer.

Node A stands in for the Anchor and has Crimson installed as a Sol app. Node B
stands in for the phone: it has nothing installed and opens A's Crimson through
the paired page that Sol serves. The nodes talk over Sol's own direct transport
(TLS between the two processes on 127.0.0.1); Tor is not used or tested.

  python3 scripts/sol_check.py --sol PATH --crimson PATH [--browser CHROMIUM] [--shots DIR]

It starts a job from B, kills B while the job runs, looks at the job on A,
starts B again and reads the live telemetry it missed and the result. Then it
kills Crimson itself in the middle of a run. An agent with a Sol key does the
same work from A's command line, and asks for what it may not do. With
--browser (and Python Playwright) it also opens the page at phone width.
Everything is in a temporary folder, which is removed at the end.
"""
import argparse, json, os, shutil, signal, subprocess, sys, tempfile, time, urllib.error, urllib.request

ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
ap.add_argument("--sol", required=True)
ap.add_argument("--crimson", required=True)
ap.add_argument("--app", help="a built distribution to install as it is, with its solver packs")
ap.add_argument("--browser")
ap.add_argument("--shots")
ap.add_argument("--keep", action="store_true", help="keep the folder and print where it is")
opt = ap.parse_args()

top = tempfile.mkdtemp(prefix="crimson-sol-")
failures = []


def ok(what, good, detail=""):
    print(("ok    " if good else "FAIL  ") + what + (f"  ({detail})" if detail else ""), flush=True)
    if not good:
        failures.append(what)
    return good


def until(f, seconds=30, step=0.2):
    end = time.time() + seconds
    while True:
        try:
            v = f()
        except (OSError, ValueError, KeyError, subprocess.CalledProcessError):
            v = None
        if v or time.time() > end:
            return v
        time.sleep(step)


class Node:
    def __init__(self, name):
        self.name, self.dir, self.home = name, f"{top}/{name}", f"{top}/home-{name}"
        os.makedirs(self.home)
        self.env = {k: v for k, v in os.environ.items() if not k.startswith(("SOL_", "CRIMSON_"))}
        self.env |= {"HOME": self.home, "SOL_DIR": self.dir, "SOL_NOTIFY": "off"}
        self.proc = None

    def sol(self, *args, **env):
        r = subprocess.run([opt.sol, *args], env=self.env | env, capture_output=True, text=True, cwd=self.home, timeout=120)
        if r.returncode:
            raise subprocess.CalledProcessError(r.returncode, args, r.stdout, r.stderr)
        return r.stdout.strip()

    def start(self):
        log = open(f"{self.dir}.log", "a")
        self.proc = subprocess.Popen([opt.sol, "run"], env=self.env, stdout=log, stderr=log, cwd=self.home, start_new_session=True)
        if not until(lambda: self.sol("status", "--json")):
            sys.exit(f"{self.name} did not start: " + open(f"{self.dir}.log").read()[-2000:])

    def stop(self, sig=signal.SIGTERM):
        if self.proc and self.proc.poll() is None:
            self.proc.send_signal(sig)
            try:
                self.proc.wait(20)
            except subprocess.TimeoutExpired:
                self.proc.kill()
        self.proc = None


class Page:
    """Crimson's own HTTP interface, as the page on the phone uses it."""

    def __init__(self, node, device):
        self.node, self.device = node, device

    def find(self):
        for app in json.loads(self.node.sol("do", "sol.apps.hosted", "--device", self.device, "--json")):
            if app["id"] == "crimson":
                self.url = app["url"]
                return app
        return None

    def get(self, path, body=None, timeout=70):
        host = self.url.split("//")[1].strip("/")
        req = urllib.request.Request("http://127.0.0.1:" + host.rsplit(":", 1)[1] + path, method="POST" if body is not None else "GET",
                                     data=None if body is None else json.dumps(body).encode(),
                                     headers={"Host": host, "Origin": self.url.rstrip("/"), "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"})
        try:
            with urllib.request.urlopen(req, timeout=timeout) as r:
                return json.load(r)
        except urllib.error.HTTPError as e:
            text = e.read().decode(errors="replace")
            try:
                return json.loads(text)
            except ValueError:
                raise OSError(f"{e.code} {text[:200]}") from None

    def do(self, action, **args):
        r = self.get("/api/v1/actions/" + action, args)
        if r.get("error"):
            raise ValueError(f"{action}: {r['error']}")
        return r["result"]


LONG = {"experiment": "experiments/hold-level.json", "duration": "900 s", "overrides": [{"name": "simulation.record_rate", "value": "2 Hz"}]}


def running_crimson(node):
    """Process ids of the Crimson that this node started."""
    found = []
    for pid in filter(str.isdigit, os.listdir("/proc")):
        try:
            env = open(f"/proc/{pid}/environ", "rb").read()
            if os.path.basename(os.readlink(f"/proc/{pid}/exe")) == "crimson" and node.dir.encode() in env:
                found.append(int(pid))
        except OSError:
            pass
    return found


def main():
    a, b = Node("anchor"), Node("phone")
    nodes = [a, b]
    try:
        a.sol("init", "--name", "Owner", "--device", "anchor", "--listen", "127.0.0.1:0", "--ui", "127.0.0.1:0", "--files", a.home + "/SolDrive", "--transport", "direct")
        b.sol("init", "--join", "--device", "phone", "--listen", "127.0.0.1:0", "--ui", "127.0.0.1:0", "--files", b.home + "/SolDrive", "--transport", "direct")
        a.start(), b.start()
        b.sol("pair", a.sol("invite", "--join"))
        device = json.loads(a.sol("status", "--json"))["me"]["device"]["id"]
        up = until(lambda: "session  self" in b.sol("status"))
        ok("phone and anchor are paired", up, next((l for l in b.sol("status").splitlines() if l.startswith("transport direct")), ""))
        if not opt.app:
            subprocess.run([opt.crimson, "sol-install", f"{top}/app"], check=True, capture_output=True)
        a.sol("app", "install", opt.app or f"{top}/app")
        page = Page(b, device)
        ok("the phone finds Crimson on the anchor, with nothing installed itself", until(page.find) and "crimson" not in b.sol("apps"))
        who = page.get("/api/v1/session")
        ok("it is the owner there", who.get("actor", {}).get("kind") == "person" and who.get("mode") == "sol", json.dumps(who.get("actor")))

        if opt.app:
            first = until(lambda: [p["state"] for p in page.do("packs")["packs"]])
            ok("the app says that it unpacks its solvers", "installing" in first, ", ".join(first))
            t = time.time()
            ready = until(lambda: all(p["state"] == "installed" for p in page.do("packs")["packs"]), 600, 1)
            ok("every solver pack is ready without a restart", ready, f"{time.time() - t:.0f} s")
            ok("the sandbox is the bundled one", page.do("tools")["sandbox"] == "bubblewrap")

        # A job started from the phone.
        project = page.do("project_create", name="Arm", example="robot-arm")["id"]
        run = page.do("run", project=project, operation="robot.simulate", params=LONG, title="Long hold")["id"]
        seen = until(lambda: page.do("telemetry", project=project, run=run)["next"])
        ok("the phone starts a job and sees live samples", seen, f"{seen} samples")

        # The phone dies. The job does not notice.
        b.stop(signal.SIGKILL)
        mine = lambda action, **args: json.loads(a.sol("do", "crimson." + action, "--args", json.dumps(args), "--json"))
        time.sleep(3)
        r = mine("get_run", project=project, run=run, full=True)
        later = mine("telemetry", project=project, run=run)["next"]
        ok("the job goes on without the phone", r["status"] == "running" and later > seen, f"{r['status']}, {later} samples")
        b.start()
        ok("the phone finds it again", until(page.find))
        caught = until(lambda: page.do("telemetry", project=project, run=run, after=seen)["samples"])
        ok("it reads the samples it missed", caught and len(caught) >= later - seen, f"{len(caught or [])} from index {seen}")
        for _ in range(8):
            r = page.do("get_run", project=project, run=run, wait=50)
            if r["status"] not in ("queued", "running"):
                break
        ok("and the finished result", r["status"] == "succeeded" and r["metrics"]["hold_shoulder_torque"]["value"] > 10, f"{r['status']}, shoulder {r.get('metrics', {}).get('hold_shoulder_torque', {}).get('value')} N*m")
        scene = next(v["index"] for v in r["views"] if v["type"] == "scene")
        t = time.time()
        v = page.do("view", project=project, run=run, index=scene)
        ok("the 3-D result reaches the phone", len(v["scene"]["time"]) > 10 and len(v["scene"]["bodies"]) > 4, f"{len(json.dumps(v)) >> 10} KB in {time.time() - t:.2f} s")
        if opt.browser:
            browser(page, project, run)

        # Crimson itself is killed in the middle of a run.
        run = page.do("run", project=project, operation="robot.simulate", params=LONG, title="Cut short")["id"]
        until(lambda: page.do("telemetry", project=project, run=run)["next"])
        pids = running_crimson(a)
        for pid in pids:
            os.kill(pid, signal.SIGKILL)
        r = until(lambda: (x := page.do("get_run", project=project, run=run))["status"] != "running" and x, 60)
        ok("a killed Crimson is started again, and the run is called interrupted", r and r["status"] == "interrupted" and not r.get("metrics"), f"killed {len(pids)}, {r and r['status']}: {r and r['error']['message']}")

        agent(a, page, project)
    finally:
        for n in nodes:
            n.stop()
        if opt.keep:
            print("kept", top)
        else:
            shutil.rmtree(top, ignore_errors=True)
    print(f"{len(failures)} failed" if failures else "all passed")
    return 1 if failures else 0


def agent(a, page, project):
    """What an agent, such as Raygent, can do with a Sol key for Crimson."""
    key = a.home + "/helper.key"
    a.sol("agent", "new", "helper", "--scope", "crimson.*", "--out", key)

    def do(action, **args):
        r = subprocess.run([opt.sol, "do", "crimson." + action, "--args", json.dumps(args), "--json"], env=a.env | {"SOL_AGENT_KEY": key}, capture_output=True, text=True, cwd=a.home, timeout=120)
        try:
            return json.loads(r.stdout)
        except ValueError:
            return {"failed": (r.stdout + r.stderr).strip()}

    ok("an agent reads the skills", "robotics-simulation" in [s["name"] for s in do("skills").get("skills", [])] and "robot.simulate" in do("skill", name="robotics-simulation").get("text", ""))
    found = do("capabilities", query="robot arm motor").get("operations", [{}])
    shape = do("capability", operation=found[0].get("id", "")).get("input", {}).get("properties", {})
    part = do("file_format", format="experiment", part="actuators.dc-motor").get("schema", {})
    ok("it finds the operation, its typed input and the schema of a motor", "overrides" in shape and "torque_constant" in part.get("required", []), found[0].get("id"))
    wrong = do("run", project=project, study="pick-and-place", checks=[{"metric": "a", "op": "=<", "value": 1}]).get("failed", "")
    ok("a wrong call says where and what is allowed", "checks[0].op" in wrong and "within" in wrong, wrong)
    r = do("run", project=project, study="pick-and-place", wait=50)
    size = len(json.dumps(r))
    ok("it runs a study and gets a short answer", r.get("status") == "succeeded" and size < 12000, f"{r.get('status')}, check {r.get('check')}, {size} bytes")
    s = do("samples", project=project, run=r.get("run"), channels="Motor currents/shoulder", points=5)
    ok("it reads one curve", len(s.get("rows", [])) == 5, str(s.get("channels")))
    for path, text in {"control/mine.py": "class Controller:\n    def __init__(self, ctx): pass\n    def update(self, t, obs): return {}\n"}.items():
        do("write_file", project=project, path=path, text=text)
    e = json.loads(do("read_file", project=project, path="experiments/hold-level.json")["text"])
    e["control"] = {"type": "python", "file": "control/mine.py", "rate": "500 Hz"}
    do("write_file", project=project, path="experiments/mine.json", text=json.dumps(e))
    r = do("run", project=project, operation="robot.simulate-code", params={"experiment": "experiments/mine.json"}, wait=50)
    ok("its own controller waits for the owner", r.get("status") == "pending", json.dumps(r)[:160])
    refused = do("approve", id=r.get("approval", ""))
    ok("it cannot approve itself", "failed" in refused or "error" in refused, json.dumps(refused)[:120])
    shown = page.do("approval", id=r["approval"])
    ok("the owner sees the code on the phone and approves there", shown["preview"] and any(p["path"] == "control/mine.py" for p in shown["preview"]) and page.do("approve", id=r["approval"]).get("run"))
    r = do("approval", id=r["approval"])
    got = do("get_run", project=project, run=r.get("run", ""), wait=50)
    ok("then it runs", got.get("status") == "succeeded", got.get("status") or json.dumps(got)[:160])

    # What the owner decides, asked for by the agent and from the owner's shell.
    me = do("agents")["agents"]
    ok("it sees itself and nobody else", len(me) == 1 and me[0]["level"] == "run" and me[0]["allProjects"], json.dumps(me)[:200])
    other = page.do("project_create", name="Not for agents")["id"]
    asked = do("agent_set", agent=me[0]["agent"], level="code", projects=[project])
    ok("it can ask for more, and does not have it", asked.get("status") == "pending" and do("agents")["agents"][0]["level"] == "run", json.dumps(asked)[:160])
    shown = page.do("approval", id=asked["approval"])
    ok("the owner reads what would change and agrees", any("level: run" in x for x in shown["change"]) and not page.do("approve", id=asked["approval"]).get("error"), "; ".join(shown["change"]))
    r = do("run", project=project, operation="robot.simulate-code", params={"experiment": "experiments/mine.json"}, wait=50)
    ok("its code runs without asking in that project", r.get("status") == "succeeded", r.get("status") or json.dumps(r)[:160])
    ok("the other project is gone for it", other not in json.dumps(do("projects")) and "not_found" in do("files", project=other).get("failed", ""), do("files", project=other).get("failed"))
    shell = json.loads(a.sol("do", "crimson.project_trust", "--args", json.dumps({"project": other, "agent_code": True}), "--json"))
    ok("the owner's shell asks too, since an agent may be typing", shell.get("status") == "pending", json.dumps(shell)[:160])
    page.do("deny", id=shell["approval"])
    gone = do("delete_file", project=project, path="control/mine.py")
    ok("deleting is asked for in Sol's inbox", "approval" in gone and not gone["approval"].startswith("ap-"), json.dumps(gone)[:160])


def browser(page, project, done):
    from playwright.sync_api import sync_playwright

    shots = opt.shots or top
    os.makedirs(shots, exist_ok=True)
    with sync_playwright() as p:
        br = p.chromium.launch(executable_path=opt.browser, args=["--no-sandbox", "--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"])
        ctx = br.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=2, is_mobile=True, has_touch=True)
        pg = ctx.new_page()
        errors = []
        pg.on("pageerror", lambda e: errors.append(str(e)))
        pg.on("console", lambda m: m.type == "error" and errors.append(m.text))
        run = page.do("run", project=project, operation="robot.simulate", params={"experiment": "experiments/pick-and-place.json", "overrides": [
            {"name": "control.waypoints", "value": swing(300)}, {"name": "simulation.record_rate", "value": "20 Hz"}], "duration": "300 s"}, title="Swing")["id"]
        pg.goto(page.url + f"#/p/{project}/run/{run}")
        paths = "() => [...document.querySelectorAll('.live-plots svg path, .live-plots canvas')].map(e => e.tagName === 'CANVAS' ? e.toDataURL() : e.getAttribute('d')).join('|')"
        first = until(lambda: pg.evaluate(paths), 30)
        pg.screenshot(path=f"{shots}/phone-live.png")
        moved = until(lambda: (x := pg.evaluate(paths)) and x != first, 20)
        ok("phone: the live plot moves", bool(first and moved), f"{len(first or '')} bytes of drawing at first")
        pg.screenshot(path=f"{shots}/phone-live-later.png")
        wide = pg.evaluate("() => document.documentElement.scrollWidth - innerWidth")
        ok("phone: nothing is wider than the screen", wide <= 0, f"{wide} px over")
        page.do("cancel", project=project, run=run)
        pg.goto("about:blank")
        pg.goto(page.url + f"#/p/{project}/run/{done}")
        drawn = until(lambda: pg.evaluate("() => { const c = [...document.querySelectorAll('canvas')].find(c => c.width > 100 && c.height > 100 && (c.getContext('webgl2') || c.getContext('webgl'))); return c ? c.width + ' x ' + c.height : null; }"), 30)
        pg.wait_for_timeout(1500)
        pg.screenshot(path=f"{shots}/phone-3d.png")
        ok("phone: the 3-D result opens", bool(drawn), str(drawn))
        ok("phone: no errors on the page", not errors, "; ".join(errors)[:300])
        br.close()


def swing(seconds):
    """Waypoints that keep the arm moving, so that a live plot has something to show."""
    way = []
    for i in range(seconds // 4 + 1):
        s = 1 if i % 2 else -1
        way.append({"time": f"{i * 4} s", "joints": {"base_yaw": f"{60 * s} deg", "shoulder": f"{50 + 20 * s} deg", "elbow": "-90 deg", "wrist": "-50 deg"}})
    return way


if __name__ == "__main__":
    sys.exit(main())
