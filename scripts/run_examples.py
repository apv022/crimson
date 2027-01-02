#!/usr/bin/env python3
"""Create every example project in a fresh folder, run every study and report
the ones that fail a check. Standard library only.

    make build && python3 scripts/run_examples.py [path-to-crimson [example ...]]

Studies whose solver is not installed are listed as skipped. Exit status 1 if
any study that ran did not succeed with its checks passing.
"""
import json, os, subprocess, sys, tempfile, time

crimson = os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else "dist/crimson")
work = tempfile.mkdtemp(prefix="crimson-examples-")
env = dict(os.environ, CRIMSON_HOME=os.path.join(work, "state"), CRIMSON_PROJECTS=os.path.join(work, "projects"))


def do(action, **args):
    out = subprocess.run([crimson, "do", action, "--json", "@-"], input=json.dumps(args), capture_output=True, text=True, env=env)
    try:
        return json.loads(out.stdout)
    except ValueError:
        raise RuntimeError(out.stderr.strip() or out.stdout.strip() or f"{action} exited {out.returncode}")


listing = do("projects")
examples = sorted(e["id"] for e in listing["examples"])
if unknown := set(sys.argv[2:]) - set(examples):
    sys.exit(f"no example named {', '.join(sorted(unknown))}; there are {', '.join(examples)}")
examples = sys.argv[2:] or examples
ran, failed, skipped, started = 0, [], [], time.time()
for name in examples:
    project = do("project_create", name=name, example=name)["id"]
    for study in do("studies", project=project):
        label = f"{name}/{study['id']}"
        try:
            run = do("run", project=project, study=study["id"], full=True, wait=55)
            while run["status"] in ("queued", "running"):
                run = do("get_run", project=project, run=run["id"], full=True, wait=55)
        except RuntimeError as e:
            (skipped if "install" in str(e).lower() or "not found" in str(e).lower() else failed).append(f"{label}: {e}")
            continue
        ran += 1
        verdict = run.get("check") or "no checks"
        print(f"{run['status']:10} {verdict:8} {label}", flush=True)
        if run["status"] != "succeeded" or verdict not in ("pass", "no checks"):
            failed.append(f"{label}: {run['status']}, checks {verdict}, {run.get('error') or ''}")

print(f"\n{ran} studies ran in {time.time() - started:.0f} s; {len(failed)} failed, {len(skipped)} skipped. Runs are in {work}.")
for line in skipped:
    print("skipped:", line)
for line in failed:
    print("FAILED:", line)
sys.exit(1 if failed or not ran else 0)
