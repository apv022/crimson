#!/usr/bin/env python3
"""The real Raygent, driven end to end against Crimson, with a scripted model.

No language model is involved: a small server on this computer answers Raygent's
model calls with a fixed list of tool calls. The script takes the robot, the
experiment and the study out of the skill text that Raygent hands it, and run ids
and numbers out of tool results, so it can only finish if Raygent, Sol and
Crimson pass everything on. What it does not show is whether a real model would
choose these steps.

  python3 scripts/raygent_check.py --sol PATH --crimson PATH --raygent APP_FOLDER [--transcript FILE]

APP_FOLDER is what Raygent's `make package` writes. One Sol node runs both as
apps. Everything is in a temporary folder, which is removed at the end.
"""
import argparse, http.server, json, os, re, shutil, signal, subprocess, sys, tempfile, threading, time

ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
ap.add_argument("--sol", required=True)
ap.add_argument("--crimson", required=True)
ap.add_argument("--raygent", required=True)
ap.add_argument("--transcript")
opt = ap.parse_args()
opt.raygent = os.path.abspath(opt.raygent)

top = tempfile.mkdtemp(prefix="crimson-raygent-")
# Sol in its usual place: an app is not told of another SOL_DIR.
home = top + "/home"
soldir = home + "/.local/share/sol"
env = {k: v for k, v in os.environ.items() if not k.startswith(("SOL_", "CRIMSON_", "RAYGENT_", "XDG_"))}
env |= {"HOME": home, "SOL_NOTIFY": "off", "SOL_NO_BROWSER": "1",
        "PATH": f"{top}/bin:/usr/bin:/bin", "NO_PROXY": "127.0.0.1", "no_proxy": "127.0.0.1"}
failures, transcript = [], []


def ok(what, good, detail=""):
    print(("ok    " if good else "FAIL  ") + what + (f"  ({detail})" if detail else ""), flush=True)
    if not good:
        failures.append(what)


def sh(*args, check=True):
    r = subprocess.run(args, env=env, cwd=home, capture_output=True, text=True, timeout=120)
    if check and r.returncode:
        raise RuntimeError(f"{' '.join(args)[:200]}: {r.stdout}{r.stderr}")
    return r.stdout.strip()


def act(action_, /, **args):
    return json.loads(sh("sol", "do", action_, "--args", json.dumps(args), "--json"))


def blocks(text, kind):
    return re.findall(rf"```{kind}\n(.*?)```", text, re.S)


class Script:
    """The stand-in for the model: what to call next, given the last result."""

    def __init__(self):
        self.keep, self.tools = {}, set()

    def steps(self):
        k = self.keep
        do = lambda action, **args: ("sol_do", {"action": "crimson." + action, "args": args})
        run = lambda text: re.findall(r"\d{8}-\d{6}-[0-9a-f]{6}", text)
        k["found"] = yield "skill_search", {"query": "robot simulation"}
        k["skill"] = yield "skill_read", {"name": "robotics-simulation"}
        k["actions"] = yield "sol_find", {"query": "crimson run study"}
        k["create"] = yield do("project_create", name="Lever")
        k["model"] = yield do("write_file", project="Lever", path="models/lever.urdf", text=blocks(k["skill"], "xml")[0])
        js = blocks(k["skill"], "json")
        k["experiment"] = yield do("write_file", project="Lever", path="experiments/lift.json", text=next(b for b in js if "crimson-experiment/1" in b))
        k["study"] = yield do("save_study", project="Lever", study="lift", definition=json.loads(next(b for b in js if "crimson-study/1" in b)))
        k["run"] = yield do("run", project="Lever", study="lift", wait=50)
        k["curve"] = yield do("samples", project="Lever", run=run(k["run"])[0], channels="Motor currents/motor", points=5)
        k["sweep"] = yield do("run", project="Lever", operation="robot.simulate", wait=50,
                              params={"experiment": "experiments/lift.json", "overrides": [{"name": "parameters.load", "value": "0.5 kg"}]},
                              sweep={"param": "overrides[parameters.load].value", "values": ["0.5 kg", "1 kg", "2 kg"]})
        ids = run(k["sweep"])
        k["points"] = yield do("get_run", project="Lever", run=ids[0], metrics="hold_pivot_torque,peak_motor_current")
        k["compare"] = yield do("compare", project="Lever", runs=[ids[1], ids[3]] if len(ids) > 3 else ids[-2:], metrics="hold_*,peak_motor_current")
        k["report"] = yield do("report", project="Lever", title="Lever study", notes="Lifting a bar with 0.5 to 2 kg.", runs=[run(k["run"])[0], ids[0]])
        yield do("write_file", project="Lever", path="control/mine.py", text="class Controller:\n    def __init__(self, ctx): pass\n    def update(self, t, obs): return {}\n")
        own = json.loads(next(b for b in js if "crimson-experiment/1" in b)) | {"control": {"type": "python", "file": "control/mine.py", "rate": "200 Hz"}}
        yield do("write_file", project="Lever", path="experiments/mine.json", text=json.dumps(own))
        k["code"] = yield do("run", project="Lever", operation="robot.simulate-code", params={"experiment": "experiments/mine.json"})
        torque = re.search(r"hold_pivot_torque = ([\d.]+)", k["run"])
        k["answer"] = f"Holding torque {torque and torque[1]} N*m. The report is {(re.search(r'reports/[a-z-]+.html', k['report']) or ['missing'])[0]}. My own controller waits for your approval."
        yield None, k["answer"]


class Model(http.server.BaseHTTPRequestHandler):
    script, gen, lock = Script(), None, threading.Lock()

    def log_message(self, *_):
        pass

    def do_GET(self):
        self.send_response(200), self.end_headers()
        self.wfile.write(b'{"data":[{"id":"scripted","object":"model"}]}')

    def do_POST(self):
        req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        tools = {t["function"]["name"] for t in req.get("tools") or []}
        call, say = None, "ok"
        with self.lock:
            last = next((m for m in reversed(req["messages"]) if m["role"] != "system"), {})
            body = last.get("content") or ""
            if isinstance(body, list):
                body = "".join(p.get("text", "") for p in body)
            if "sol_do" in tools:  # the chat itself, not its title or memory
                Model.script.tools |= tools
                try:
                    if last["role"] == "tool":
                        transcript.append(f"<<< {body}\n")
                        name, args = Model.gen.send(body)
                    else:
                        Model.gen = Model.script.steps()
                        name, args = next(Model.gen)
                    if name:
                        call = (name, args)
                        transcript.append(f">>> {name} {json.dumps(args)[:1500]}\n")
                    else:
                        say = args
                except Exception as e:  # noqa: BLE001 - said in the chat, and the checks fail
                    say = f"the script stopped: {type(e).__name__} {e}"
        self.send_response(200), self.send_header("Content-Type", "text/event-stream"), self.end_headers()
        if call:
            delta, why = {"role": "assistant", "tool_calls": [{"index": 0, "id": f"call_{time.time_ns()}", "type": "function", "function": {"name": call[0], "arguments": json.dumps(call[1])}}]}, "tool_calls"
        else:
            delta, why = {"role": "assistant", "content": say}, "stop"
        for d in ({"choices": [{"index": 0, "delta": delta}]}, {"choices": [{"index": 0, "delta": {}, "finish_reason": why}]}, {"choices": [], "usage": {"prompt_tokens": 100, "completion_tokens": 10}}):
            self.wfile.write(f"data: {json.dumps(d)}\n\n".encode())
        self.wfile.write(b"data: [DONE]\n\n")


def main():
    for d in (home, top + "/bin"):
        os.makedirs(d)
    shutil.copy(opt.sol, top + "/bin/sol")
    shutil.copy(opt.crimson, top + "/bin/crimson")
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    log = open(top + "/sol.log", "w")
    sh("sol", "init", "--name", "Owner", "--device", "anchor", "--listen", "127.0.0.1:0", "--ui", "127.0.0.1:0", "--files", home + "/SolDrive", "--transport", "direct")
    daemon = subprocess.Popen([top + "/bin/sol", "run"], env=env, cwd=home, stdout=log, stderr=log, start_new_session=True)
    try:
        for _ in range(100):
            if subprocess.run([top + "/bin/sol", "status"], env=env, capture_output=True).returncode == 0:
                break
            time.sleep(0.1)
        data = soldir + "/appdata/raygent"
        subprocess.run([opt.raygent + "/raygent", "init"], env=env | {"SOL_APP_DATA": data}, check=True, capture_output=True)
        brain = next(d for d in (home + "/SolDrive/Raygent", data + "/agent") if os.path.exists(d + "/config.toml"))
        with open(brain + "/config.toml", "a") as f:
            f.write(f'\n[models.main]\nbase_url = "http://127.0.0.1:{srv.server_port}/v1"\nmodel = "scripted"\nkey = "scripted"\n')
        with open(data + "/config/secrets.toml", "a") as f:
            f.write('scripted = "not-a-key"\n')
        sh("crimson", "sol-install", top + "/app")
        sh("sol", "app", "install", top + "/app")
        # What the owner does once: a key for Crimson, made before Raygent starts
        # because it looks for one only now and then, and the skills.
        sh("sol", "agent", "new", "raygent", "--scope", "crimson.*", "--person", "self", "--days", "90")
        sh("sol", "app", "install", opt.raygent)
        sh("crimson", "skills", "install", home + "/SolDrive/Crimson-skills")
        names = sorted(os.listdir(home + "/SolDrive/Crimson-skills"))
        for _ in range(100):
            if subprocess.run([top + "/bin/sol", "do", "raygent.status", "--json"], env=env, capture_output=True).returncode == 0:
                break
            time.sleep(0.1)
        bad = {}
        for n in names:
            try:
                s = act("raygent.skill_import", path="Crimson-skills/" + n)
                act("raygent.skill", name=n, action="approve", revision=(s.get("skill") or s).get("revision", ""))
            except RuntimeError as e:
                bad[n] = str(e)[-200:]
        states = {s["name"]: s["state"] for s in act("raygent.learned")["skills"]}
        ok(f"Raygent imports and activates all {len(names)} Crimson skills", not bad and all(states.get(n) == "active" for n in names), json.dumps(bad) if bad else "")

        session = act("raygent.start", prompt="Can this motor lift the bar? Simulate it with Crimson and write a report.", mode="chat")
        sid = session.get("session") or session.get("id")
        if isinstance(sid, dict):
            sid = sid["id"]
        seen, asked, end = [], [], time.time() + 240
        while time.time() < end and "answer" not in Model.script.keep:
            s = act("raygent.session", session=sid)
            seen = s.get("events", [])
            if "the script stopped" in json.dumps(seen[-3:]):
                break
            # Raygent's own access level is Always Ask: the owner says yes.
            for e in seen:
                c = e.get("confirm") or {}
                if e.get("type") == "confirm" and c.get("id") and c["id"] not in asked:
                    asked.append(c["id"])
                    act("raygent.confirm", session=sid, id=c["id"], answer="once")
            time.sleep(0.5)
        time.sleep(1)
        seen = act("raygent.session", session=sid).get("events", [])
        k = Model.script.keep
        ok("it offers the model Sol's tools and the skills", {"sol_do", "sol_find", "skill_search", "skill_read"} <= Model.script.tools, ", ".join(sorted(Model.script.tools)))
        ok("it finds the skill by everyday words", "robotics-simulation" in k.get("found", ""))
        ok("the skill arrives whole", "signals-controls" in k.get("skill", ""), f"{len(k.get('skill', ''))} characters")
        ok("it finds Crimson's actions", "crimson.run" in k.get("actions", ""))
        ok("it runs the study", '"check":"pass"' in k.get("run", "").replace(" ", "") and "4.90332" in k["run"], f"{len(k.get('run', ''))} characters")
        ok("it reads a curve", "1.44215" in k.get("curve", ""))
        ok("it sweeps the load", all(x in k.get("points", "") for x in ("4.90332", "7.35499", "12.2583")))
        ok("it compares two points", "hold_pivot_torque" in k.get("compare", ""), k.get("compare", "")[-400:].replace("\n", " ")[:200])
        report = home + "/Crimson/Lever/reports/lever-study.html"
        ok("it writes the report", os.path.exists(report), f"{os.path.getsize(report) >> 10} KB" if os.path.exists(report) else k.get("report", "")[:200])
        ok("its own controller waits for the owner", "pending" in k.get("code", "") and "ap-" in k["code"])
        print(f"      Raygent asked its owner {len(asked)} times, once for each call that changes something (its level Always Ask)")
        ok("the chat ends with the answer", "4.90332" in k.get("answer", "") and k["answer"][:20] in json.dumps(seen), k.get("answer") or json.dumps(seen[-2:])[:600])
        # Sol gives an app the key's id, not its name.
        who = {(r["actor"]["kind"], r["actor"]["via"]) for r in act("crimson.runs", project="Lever")} if "create" in k else set()
        ok("Crimson's record says that an agent did it, through Sol", who == {("agent", "sol")}, str(who))
        if opt.transcript:
            open(opt.transcript, "w").write("".join(transcript))
    finally:
        daemon.send_signal(signal.SIGTERM)
        try:
            daemon.wait(20)
        except subprocess.TimeoutExpired:
            daemon.kill()
        srv.shutdown()
        if failures:
            print("kept", top)
        else:
            shutil.rmtree(top, ignore_errors=True)
    print(f"{len(failures)} failed" if failures else "all passed (the model was scripted)")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
