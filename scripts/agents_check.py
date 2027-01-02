#!/usr/bin/env python3
"""Drives the Agents and Approvals pages in a real browser against a real server.

    python3 scripts/agents_check.py OUT [--crimson FILE] [--browser FILE]

It starts a server of its own with its own state, acts as an agent over HTTP
with a token that the page made, and saves screenshots in OUT. Any console
error is a failure. Needs Python with playwright and a Chromium.
"""
import argparse, json, os, re, signal, socket, subprocess, sys, tempfile, time, urllib.error, urllib.request
from pathlib import Path
from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parent.parent
ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
ap.add_argument("out")
ap.add_argument("--crimson", default="")
ap.add_argument("--browser", default="/work/chromium")
opt = ap.parse_args()
OUT = Path(opt.out).resolve(); OUT.mkdir(parents=True, exist_ok=True)
TMP = Path(tempfile.mkdtemp(prefix="crimson-agents-"))
failed, console = [], []


def check(name, ok, detail=""):
    print(f"  {'ok  ' if ok else 'FAIL'} {name}{f'  ({detail})' if not ok and detail != '' else ''}", flush=True)
    if not ok:
        failed.append(name)


exe = opt.crimson or str(TMP / "crimson")
if not opt.crimson:
    subprocess.run(["go", "build", "-o", exe, "./cmd/crimson"], cwd=ROOT, check=True)
with socket.socket() as s:
    s.bind(("127.0.0.1", 0)); port = s.getsockname()[1]
env = {k: v for k, v in os.environ.items() if k not in ("CRIMSON_TOKEN", "CRIMSON_AGENT")} | {"CRIMSON_HOME": str(TMP / "home"), "CRIMSON_PROJECTS": str(TMP / "projects")}
server = subprocess.Popen([exe, "serve", "--listen", f"127.0.0.1:{port}"], env=env, stderr=subprocess.PIPE, text=True)
link = next(l.strip() for l in server.stderr if "token=" in l)
owner = link.split("token=")[1]


def call(secret, action, **args):
    r = urllib.request.Request(f"http://127.0.0.1:{port}/api/v1/actions/{action}", json.dumps(args).encode(), {"Content-Type": "application/json", "Authorization": "Bearer " + secret})
    try:
        return json.load(urllib.request.urlopen(r))["result"]
    except urllib.error.HTTPError as e:
        return json.load(e)["error"]


try:
    a, b = (call(owner, "project_create", name=n)["id"] for n in ("Bracket", "Motor"))
    call(owner, "write_file", project=a, path="notes/plan.md", text="The owner's plan\n")
    with sync_playwright() as p:
        browser = p.chromium.launch(executable_path=opt.browser or None, args=["--no-sandbox"])

        def window(**kw):
            page = browser.new_context(**kw).new_page()
            page.on("console", lambda m: m.type == "error" and console.append(m.text))
            page.on("pageerror", lambda e: console.append(str(e)))
            page.goto(link); page.wait_for_selector(".topbar")
            return page

        page = window(viewport={"width": 1280, "height": 900}, color_scheme="light")
        go = lambda pg, h: (pg.evaluate("h => { location.hash = h }", h), pg.wait_for_selector("main h1"))
        print("agents")
        go(page, "#/agents")
        page.get_by_text("No agent has been here yet").wait_for()
        page.get_by_role("button", name="Add an agent").click()
        page.get_by_label("Name").fill("Bad Name"); page.keyboard.press("Enter")
        page.locator("dialog .field-error", has_text="lower-case letters").wait_for()
        page.get_by_label("Name").fill("helper"); page.keyboard.press("Enter")
        token = page.locator("code.token").inner_text()
        page.screenshot(path=OUT / "token.png")
        check("the token works", call(token, "agents")["agents"][0]["agent"] == "helper")
        page.keyboard.press("Escape")

        # By keyboard alone: open, choose code, choose a project, save.
        card = page.locator("details.agent").first
        card.locator("summary").focus(); page.keyboard.press("Enter")
        card.locator("input[value=run]").focus(); page.keyboard.press("ArrowDown")
        save = card.get_by_role("button", name="Save")
        check("code needs a project", save.is_disabled() and card.get_by_text("Choose the projects in which").is_visible())
        check("code excludes all projects", card.get_by_label("All projects").is_disabled())
        card.get_by_label("Bracket").focus(); page.keyboard.press("Space")
        card.get_by_label("Minutes for one run").fill("2")
        page.screenshot(path=OUT / "agents-light.png", full_page=True)
        save.focus(); page.keyboard.press("Enter")
        page.get_by_text("Saved", exact=True).wait_for()
        me = call(token, "agents")["agents"][0]
        check("saved", me["level"] == "code" and [x["id"] for x in me["projects"]] == [a] and me["maxTimeSeconds"] == 120, me)
        check("the list says so", "Run code unasked · Bracket · runs up to 2 min" in page.locator("details.agent summary").inner_text(), page.locator("details.agent summary").inner_text())
        check("the other project is hidden", [x["id"] for x in call(token, "projects")["projects"]] == [a])

        print("approvals")
        for args in (dict(action="agent_set", agent="helper", projects=["*"], level="run"), dict(action="agent_token", agent="second"), dict(action="project_trust", project=a, agent_code=True), dict(action="save_settings", sandbox="off")):
            check(f"{args['action']} waits", call(token, **args)["status"] == "pending")
        call(token, "write_file", project=a, path="notes/plan.md", text="An agent's plan\n")
        call(token, "delete_file", project=a, path="notes/plan.md")
        phone = window(viewport={"width": 390, "height": 844}, has_touch=True, is_mobile=True, color_scheme="dark")
        go(phone, "#/approvals")
        cards = phone.locator("article.approval")
        cards.nth(4).wait_for()
        check("five requests", cards.count() == 5)
        text = phone.locator("main").inner_text()
        for want in ("projects: Bracket", "→ all", "Make a token for agent second", "no → yes", "off (solvers and project code could read your files", "Crimson keeps a copy"):
            check(f"shows “{want}”", want in text, text)
        phone.screenshot(path=OUT / "approvals-phone-dark.png", full_page=True)
        check("the phone page does not scroll sideways", phone.evaluate("document.documentElement.scrollWidth <= innerWidth"))
        phone.locator("article.approval", has_text="Make a token for agent second").get_by_role("button", name="Approve").click()
        second = phone.locator("code.token").inner_text()
        check("the owner gets the new token", call(second, "agents")["agents"][0]["agent"] == "second")
        phone.screenshot(path=OUT / "token-phone-dark.png")
        phone.keyboard.press("Escape")
        phone.locator("article.approval", has_text="For agent helper").get_by_role("button", name="Deny").click()
        phone.locator("article.approval", has_text="Delete notes/plan.md").get_by_role("button", name="Approve").click()
        phone.locator("article.approval").nth(2).wait_for(state="detached")
        check("two requests are left", cards.count() == 2)
        check("still limited", not call(token, "agents")["agents"][0]["allProjects"])
        go(phone, "#/agents"); phone.locator("details.agent summary").first.click()
        phone.screenshot(path=OUT / "agents-phone-dark.png", full_page=True)
        check("the phone page does not scroll sideways", phone.evaluate("document.documentElement.scrollWidth <= innerWidth"))
        small = phone.evaluate("[...document.querySelectorAll('.choice, details.agent summary')].filter(x => x.offsetParent && x.offsetHeight < 44).length")
        check("everything is large enough to touch", small == 0, small)

        print("earlier versions")
        go(page, f"#/p/{a}")
        page.get_by_role("button", name="More").last.click()
        page.get_by_role("menuitem", name="Earlier versions of files").click()
        rows = page.locator("li.version"); rows.nth(1).wait_for()
        rows.nth(1).get_by_role("button", name="Show").click()
        page.get_by_text("The owner's plan").wait_for()
        page.screenshot(path=OUT / "versions.png")
        rows.nth(1).get_by_role("button", name="Put back").click()
        page.get_by_text("Put back notes/plan.md").wait_for()
        check("the owner's text is back", call(owner, "read_file", project=a, path="notes/plan.md")["text"] == "The owner's plan\n")

        print("code that an agent wrote")
        call(token, "write_file", project=a, path="scripts/a.py", text="print(1)\n")
        call(token, "save_study", project=a, study="a", definition={"format": "crimson-study/1", "title": "A", "operation": "script.python", "params": {"file": "scripts/a.py"}})
        page.evaluate("h => { location.hash = h }", f"#/p/{a}/study/a")
        page.get_by_text("An agent was the last to write").wait_for()
        check("the study page names the files", page.get_by_role("link", name="scripts/a.py", exact=True).count() > 0 and page.get_by_role("link", name="studies/a.json", exact=True).count() > 0)
        page.screenshot(path=OUT / "study.png")

        print("revoke")
        go(page, "#/agents")
        page.locator("details.agent", has_text="second").locator("summary").click()
        page.locator("details.agent[open]").get_by_role("button", name="Revoke").click()
        page.locator("dialog").get_by_role("button", name="Revoke").click()
        page.get_by_text("Token revoked").wait_for()
        check("the token is dead", call(second, "agents").get("code") == "unauthorized")
        check("no console errors but the refused name", [x for x in console if "400" not in x] == [] and len(console) == 1, console)
        browser.close()
finally:
    server.send_signal(signal.SIGTERM); server.wait(20)
print(f"{len(failed)} failed" if failed else "all passed")
sys.exit(bool(failed))
