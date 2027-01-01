#!/usr/bin/env python3
"""Measure how fast a desktop app shows content, and what it costs when idle.

Xvfb maps its framebuffer to a file: "first content" is the first moment the
screen holds text (many colours), "settled" the last change before it stays
still for 1.5 s. Needs Linux, Xvfb, and root for cold starts (drop_caches).

    python3 scripts/bench_window.py --app new="$PWD/dist/crimson-desktop app" \
        --app old="/path/to/electron --no-sandbox /path/to/old/app" --cold 5 --warm 7

Each app gets its own empty HOME and CRIMSON_HOME under --work.
"""
import argparse, ctypes, json, os, pathlib, random, shlex, signal, statistics, struct, subprocess, tempfile, time

DISPLAY = ":98"
TICK = os.sysconf("SC_CLK_TCK")


def stat(pid):
    fields = pathlib.Path(f"/proc/{pid}/stat").read_text().rpartition(")")[2].split()
    return int(fields[1]), int(fields[11]) + int(fields[12])


def tree(skip):
    """Every living descendant of this script except the X server."""
    parents = {}
    for entry in os.listdir("/proc"):
        if entry.isdigit():
            try:
                parents[int(entry)] = stat(entry)[0]
            except (OSError, IndexError):
                pass
    found, todo = [], [os.getpid()]
    while todo:
        parent = todo.pop()
        kids = [p for p, pp in parents.items() if pp == parent and p != skip]
        found += kids
        todo += kids
    return found


def memory(pids):
    total = dict.fromkeys(("Pss", "Private_Clean", "Private_Dirty"), 0)
    count = 0
    for pid in pids:
        try:
            lines = pathlib.Path(f"/proc/{pid}/smaps_rollup").read_text().splitlines()
        except OSError:
            continue
        count += 1
        for line in lines:
            key, _, rest = line.partition(":")
            if key in total:
                total[key] += int(rest.split()[0])
    return {"pss_mb": total["Pss"] / 1024, "private_mb": (total["Private_Clean"] + total["Private_Dirty"]) / 1024, "processes": count}


def cpu_ticks(pids):
    total = 0
    for pid in pids:
        try:
            total += stat(pid)[1]
        except (OSError, IndexError):
            pass
    return total


def stop(proc, skip):
    for sig in (signal.SIGTERM, signal.SIGKILL):
        for pid in tree(skip):
            try:
                os.kill(pid, sig)
            except OSError:
                pass
        end = time.monotonic() + 3
        while time.monotonic() < end and tree(skip):
            proc.poll()
            try:
                while os.waitpid(-1, os.WNOHANG)[0] not in (0, skip):
                    pass
            except ChildProcessError:
                pass
            time.sleep(0.05)
        if not tree(skip):
            return
    raise RuntimeError("processes left over")


def sample(fb):
    b = fb.read_bytes()
    header, = struct.unpack(">I", b[:4])
    colours, = struct.unpack(">I", b[76:80])
    px = b[header + colours * 12:]
    return [px[i:i + 4] for i in range(0, len(px) - 4, 4 * 211)]


def run_once(command, home, cold, fb, xvfb):
    env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "HOME": str(home), "DISPLAY": DISPLAY, "LANG": "C.UTF-8",
           "CRIMSON_HOME": str(home / "crimson"), "CRIMSON_PROJECTS": str(home / "projects"),
           "CRIMSON_GPU": "0", "WEBKIT_DISABLE_COMPOSITING_MODE": "1"}
    time.sleep(1)
    previous = sample(fb)
    if cold:
        os.sync()
        pathlib.Path("/proc/sys/vm/drop_caches").write_text("3")
        time.sleep(1)
    start = time.monotonic()
    proc = subprocess.Popen(command, env=env, cwd=home, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    first = last = None
    while True:
        time.sleep(0.01)
        now = time.monotonic() - start
        current = sample(fb)
        if sum(a != b for a, b in zip(current, previous)) > len(current) // 500:
            last, previous = now, current
        if first is None and len(set(current)) > 12:
            first = now
        if first is not None and last is not None and now - last > 1.5:
            break
        if now > 30:
            raise RuntimeError(f"{command[0]}: the screen never settled")
    time.sleep(3)
    pids = tree(xvfb.pid)
    result = memory(pids)
    before = cpu_ticks(pids)
    time.sleep(10)
    result["idle_cpu_percent"] = (cpu_ticks(pids) - before) / TICK / 10 * 100
    stop(proc, xvfb.pid)
    return {"first_ms": first * 1000, "settled_ms": last * 1000, **result}


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--app", action="append", required=True, help="name=command line")
    ap.add_argument("--cold", type=int, default=5)
    ap.add_argument("--warm", type=int, default=7)
    ap.add_argument("--work", help="folder for profiles and raw.jsonl (default: a new temporary one)")
    a = ap.parse_args()
    work = pathlib.Path(a.work or tempfile.mkdtemp(prefix="crimson-bench-"))
    apps = dict(x.split("=", 1) for x in a.app)
    apps = {name: shlex.split(cmd) for name, cmd in apps.items()}
    ctypes.CDLL(None).prctl(36, 1)  # adopt orphans, so background servers are counted and stopped
    (work / "fb").mkdir(parents=True, exist_ok=True)
    xvfb = subprocess.Popen(["Xvfb", DISPLAY, "-screen", "0", "1360x880x24", "-fbdir", str(work / "fb")],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    rows = []
    try:
        time.sleep(1)
        fb = work / "fb" / "Xvfb_screen0"
        for name, command in apps.items():
            (work / name).mkdir(exist_ok=True)
            run_once(command, work / name, False, fb, xvfb)  # creates the profile; not recorded
        plan = [(n, True) for n in apps for _ in range(a.cold)] + [(n, False) for n in apps for _ in range(a.warm)]
        random.shuffle(plan)
        with (work / "raw.jsonl").open("w") as raw:
            for name, cold in plan:
                row = {"app": name, "cold": cold, **run_once(apps[name], work / name, cold, fb, xvfb)}
                rows.append(row)
                raw.write(json.dumps(row) + "\n")
                raw.flush()
    finally:
        xvfb.terminate()
    for name in apps:
        for key, cold in [("first_ms", True), ("settled_ms", True), ("first_ms", False), ("settled_ms", False),
                          ("pss_mb", None), ("private_mb", None), ("idle_cpu_percent", None), ("processes", None)]:
            values = [r[key] for r in rows if r["app"] == name and (cold is None or r["cold"] == cold)]
            if values:
                when = "" if cold is None else "cold" if cold else "warm"
                print(f"{name:10} {key:17} {when:5} median {statistics.median(values):8.1f}  ({min(values):.1f} to {max(values):.1f})")
    print("raw figures:", work / "raw.jsonl")


if __name__ == "__main__":
    main()
