package main

// What an agent can and cannot do with a controller of its own: Python that
// robot.simulate-code runs inside the simulation. Real core, real MuJoCo.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/tools"
	"github.com/apv022/crimson/internal/workspace"
)

const wheelURDF = `<?xml version="1.0"?><robot name="w"><link name="base"/>
<link name="wheel"><inertial><origin xyz="0 0 0"/><mass value="1"/><inertia ixx="0.02" iyy="0.02" izz="0.02" ixy="0" ixz="0" iyz="0"/></inertial></link>
<joint name="axle" type="continuous"><parent link="base"/><child link="wheel"/><axis xyz="0 0 1"/></joint></robot>`

const wheelExperiment = `{"format":"crimson-experiment/1","title":"Wheel","model":{"file":"models/wheel.urdf","fixed_base":true},
"world":{"gravity":[0,0,-9.80665]},"actuators":[{"name":"drive","joint":"axle","type":"torque","limit":"1 N*m"}],"control":%s,
"simulation":{"duration":"0.2 s","timestep":"1 ms","record_rate":"100 Hz","seed":1}}`

type lab struct {
	t    *testing.T
	core *actions.Core
	id   string
}

var owner, helper = jobs.Actor{Kind: "person", ID: "owner"}, jobs.Actor{Kind: "agent", ID: "helper"}

func newLab(t *testing.T) *lab {
	if _, err := tools.NewRegistry().Python("mujoco", "numpy"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	w, err := workspace.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	w.ProjectHome = filepath.Join(dir, "projects")
	c := actions.New(w, "test")
	t.Cleanup(func() { c.Close(context.Background()) })
	l := &lab{t: t, core: c}
	out, err := l.do(helper, "project_create", map[string]any{"name": "L"})
	if err != nil {
		t.Fatal(err)
	}
	l.id = out["id"].(string)
	l.write("models/wheel.urdf", wheelURDF)
	l.write("experiments/own.json", fmt.Sprintf(wheelExperiment, `{"type":"python","file":"control/mine.py","rate":"100 Hz"}`))
	l.write("experiments/plain.json", fmt.Sprintf(wheelExperiment, `{"type":"hold","commands":{"drive":0.1}}`))
	return l
}

func (l *lab) do(who jobs.Actor, action string, args map[string]any) (map[string]any, error) {
	if l.id != "" && args["id"] == nil {
		args["project"] = l.id
	}
	b, _ := json.Marshal(args)
	out, err := l.core.Dispatch(context.Background(), who, action, b)
	if err != nil {
		return nil, err
	}
	b, _ = json.Marshal(out)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	return m, nil
}

func (l *lab) write(path, text string) {
	l.t.Helper()
	if _, err := l.do(helper, "write_file", map[string]any{"path": path, "text": text}); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) runs() int {
	dirs, _ := filepath.Glob(filepath.Join(l.core.Workspace.ProjectHome, "L", "runs", "*"))
	return len(dirs)
}

// asks runs something as the agent, which must wait for the owner.
func (l *lab) asks(what, action string, args map[string]any) string {
	l.t.Helper()
	before := l.runs()
	out, err := l.do(helper, action, args)
	if err != nil {
		l.t.Fatalf("%s: %v", what, err)
	}
	if out["status"] != "pending" || l.runs() != before {
		l.t.Fatalf("%s ran without approval: %v", what, out)
	}
	return out["approval"].(string)
}

const quietController = `class Controller:
    def __init__(self, ctx): self.n = 0
    def update(self, t, obs):
        self.n += 1
        return {"drive": 0.5}
    def finish(self, out): out.metric("calls", self.n, "", "calls of update")
`

func TestControllerNeedsApproval(t *testing.T) {
	l := newLab(t)
	l.write("control/mine.py", quietController)
	own := map[string]any{"experiment": "experiments/own.json"}
	code := func(more map[string]any) map[string]any {
		args := map[string]any{"operation": "robot.simulate-code", "params": own, "wait": 50}
		for k, v := range more {
			args[k] = v
		}
		return args
	}

	// The safe operation never runs the project's Python, however it is asked.
	for what, params := range map[string]map[string]any{
		"the experiment itself":   own,
		"an override of the type": {"experiment": "experiments/plain.json", "overrides": []any{map[string]any{"name": "control.type", "value": "python"}}},
		"an override of the file": {"experiment": "experiments/plain.json", "overrides": []any{map[string]any{"name": "control.file", "value": "control/mine.py"}}},
		"both":                    {"experiment": "experiments/plain.json", "overrides": []any{map[string]any{"name": "control", "value": map[string]any{"type": "python", "file": "control/mine.py"}}}},
	} {
		out, err := l.do(helper, "run", map[string]any{"operation": "robot.simulate", "params": params, "wait": 50})
		if err == nil && out["status"] != "failed" {
			t.Errorf("robot.simulate with %s: %v", what, out)
		}
		if b, _ := json.Marshal(out); strings.Contains(string(b), "calls") {
			t.Errorf("robot.simulate with %s ran the controller: %s", what, b)
		}
	}

	// The owner sees the controller, and what they approve runs.
	id := l.asks("a run", "run", code(nil))
	shown, _ := l.do(owner, "approval", map[string]any{"id": id})
	if b, _ := json.Marshal(shown["preview"]); !strings.Contains(string(b), "control/mine.py") || !strings.Contains(string(b), "calls of update") {
		t.Errorf("the approval does not show the controller: %s", b)
	}
	if _, err := l.do(helper, "approve", map[string]any{"id": id}); err == nil {
		t.Fatal("the agent approved itself")
	}
	done, err := l.do(owner, "approve", map[string]any{"id": id})
	if err != nil || done["run"] == nil {
		t.Fatalf("approve: %v %v", done, err)
	}
	first := done["run"].(string)
	got, err := l.do(helper, "get_run", map[string]any{"run": first, "wait": 50})
	if b, _ := json.Marshal(got); err != nil || got["status"] != "succeeded" || !strings.Contains(string(b), "calls = 2") {
		t.Fatalf("approved run: %s %v", b, err)
	}

	// Any change to a file behind the request after it was filed voids it.
	for path, text := range map[string]string{
		"control/mine.py":      strings.Replace(quietController, "0.5", "0.6", 1),
		"models/wheel.urdf":    strings.Replace(wheelURDF, `value="1"`, `value="2"`, 1),
		"experiments/own.json": fmt.Sprintf(wheelExperiment, `{"type":"python","file":"control/other.py","rate":"100 Hz"}`),
	} {
		old, _ := l.do(helper, "read_file", map[string]any{"path": path})
		id := l.asks("a run", "run", code(nil))
		l.write("control/other.py", quietController)
		l.write(path, text)
		before := l.runs()
		out, err := l.do(owner, "approve", map[string]any{"id": id})
		if b, _ := json.Marshal(out); err == nil && (out["error"] == nil || out["run"] != nil) || l.runs() != before {
			t.Errorf("approved although %s changed: %s %v", path, b, err)
		}
		l.write(path, old["text"].(string))
	}

	// No way around: sweeps, searches, stages, repeats, and a study that
	// turns into code after it was saved.
	l.asks("a sweep", "run", code(map[string]any{"sweep": map[string]any{"param": "duration", "values": []any{0.1, 0.2}}}))
	l.asks("a sweep over experiments", "run", code(map[string]any{"sweep": map[string]any{"param": "experiment", "values": []any{"experiments/plain.json", "experiments/own.json"}}}))
	l.asks("a search", "run", code(map[string]any{"optimize": map[string]any{"param": "duration", "from": 0.1, "to": 0.2, "metric": "calls", "goal": "max", "runs": 4}}))
	l.asks("a repeat", "rerun", map[string]any{"run": first})
	l.asks("a retry", "retry", map[string]any{"run": first})
	stage := map[string]any{"format": "crimson-study/1", "title": "Chain", "operation": "robot.simulate", "params": map[string]any{"experiment": "experiments/plain.json"},
		"then": []any{map[string]any{"id": "more", "operation": "robot.simulate-code", "params": own}}}
	if _, err := l.do(helper, "save_study", map[string]any{"study": "chain", "definition": stage}); err != nil {
		t.Fatal(err)
	}
	id = l.asks("a stage", "run", map[string]any{"study": "chain"})

	// An approval of a chain covers the controller of a later stage, and the
	// chain then runs to its end.
	done, err = l.do(owner, "approve", map[string]any{"id": id})
	if err != nil || done["run"] == nil {
		t.Fatalf("chain: %v %v", done, err)
	}
	got, _ = l.do(helper, "get_run", map[string]any{"run": done["run"], "wait": 50, "metrics": "calls"})
	if b, _ := json.Marshal(got); got["status"] != "succeeded" || !strings.Contains(string(b), "calls = 2") {
		t.Errorf("approved chain: %s", b)
	}
	// Comparing and reading run nothing.
	before := l.runs()
	if _, err := l.do(helper, "samples", map[string]any{"run": first}); err != nil {
		t.Error(err)
	}
	if l.runs() != before {
		t.Error("reading started a run")
	}
}

// A chain that is already running must not pick up a controller that changed
// under it: stages copy their files only when they start.
func TestChangedControllerOfALaterStage(t *testing.T) {
	l := newLab(t)
	// The first stage takes seconds, long enough to swap the file.
	slow := "import time\n" + strings.Replace(quietController, "self.n += 1", "self.n += 1; time.sleep(0.15)", 1)
	l.write("control/slow.py", slow)
	l.write("control/mine.py", quietController)
	l.write("experiments/slow.json", fmt.Sprintf(wheelExperiment, `{"type":"python","file":"control/slow.py","rate":"100 Hz"}`))
	l.write("studies/chain.json", `{"format":"crimson-study/1","title":"Chain","operation":"robot.simulate-code","params":{"experiment":"experiments/slow.json"},
		"then":[{"id":"more","operation":"robot.simulate-code","params":{"experiment":"experiments/own.json"}}]}`)
	id := l.asks("a chain", "run", map[string]any{"study": "chain"})
	done, err := l.do(owner, "approve", map[string]any{"id": id})
	if err != nil || done["run"] == nil {
		t.Fatalf("%v %v", done, err)
	}
	l.write("control/mine.py", strings.Replace(quietController, `"calls"`, `"swapped"`, 1))
	got, err := l.do(helper, "get_run", map[string]any{"run": done["run"], "wait": 50, "metrics": "calls,swapped"})
	if b, _ := json.Marshal(got); err != nil || got["status"] != "failed" || strings.Contains(string(b), "swapped =") || !strings.Contains(string(b), "not the version that was reviewed") {
		t.Errorf("the chain ran a controller nobody reviewed: %s %v", b, err)
	}
}

// An approved controller is still confined: no network, nothing of the home
// folder, of Crimson's state or of the rest of the project.
func TestControllerIsConfined(t *testing.T) {
	l := newLab(t)
	if how, err := l.core.Sandbox.Describe(); err != nil || how != "bubblewrap" {
		t.Skip("no bubblewrap: ", how, err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	secret, err := os.CreateTemp(home, ".crimson-test-*")
	if err != nil {
		t.Skip(err)
	}
	defer os.Remove(secret.Name())
	_, _ = secret.WriteString("private")
	secret.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	reached := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Close()
			reached <- struct{}{}
		}
	}()
	t.Setenv("CRIMSON_TOKEN", "crm_should-not-leak")
	l.write("notes/private.txt", "not an input")
	root := filepath.Join(l.core.Workspace.ProjectHome, "L")
	l.write("control/mine.py", fmt.Sprintf(`import os, socket, subprocess
def leaks(f):
    try:
        return 1 if f() else 0
    except Exception:
        return 0
def connect(host, port):
    s = socket.socket(); s.settimeout(2); s.connect((host, port)); return True
class Controller:
    def __init__(self, ctx): pass
    def update(self, t, obs): return {"drive": 0}
    def finish(self, out):
        tries = {
            "home_file": lambda: open(%q).read(),
            "home_list": lambda: os.listdir(%q),
            "state": lambda: os.listdir(%q),
            "project_file": lambda: open(%q).read(),
            "project_write": lambda: open(%q, "w").write("x"),
            "loopback": lambda: connect("127.0.0.1", %d),
            "internet": lambda: connect("1.1.1.1", 443),
            "name": lambda: socket.getaddrinfo("example.com", 443),
            "token": lambda: "crm_should" in str(dict(os.environ)),
            "shell_home": lambda: subprocess.run(["cat", %q], capture_output=True).stdout,
            "processes": lambda: any(b"go" in open(f"/proc/{p}/cmdline", "rb").read().split(b"/")[-1] for p in os.listdir("/proc") if p.isdigit()),
        }
        for name, f in tries.items():
            out.metric("leak_" + name, leaks(f), "", name)
        out.metric("own_folder", leaks(lambda: open("experiments/own.json").read()), "", "")
`, secret.Name(), home, l.core.Workspace.Dir, filepath.Join(root, "notes/private.txt"), filepath.Join(root, "control/mine.py"), ln.Addr().(*net.TCPAddr).Port, secret.Name()))
	got, err := l.do(owner, "run", map[string]any{"operation": "robot.simulate-code", "params": map[string]any{"experiment": "experiments/own.json"}, "wait": 50})
	if err != nil || got["status"] != "succeeded" {
		t.Fatalf("%v %v", got["error"], err)
	}
	n := 0
	for name, m := range got["metrics"].(map[string]any) {
		v := m.(map[string]any)["value"].(float64)
		if strings.HasPrefix(name, "leak_") {
			n++
			if v != 0 {
				t.Errorf("the controller got at %s", name)
			}
		}
		if name == "own_folder" && v != 1 {
			t.Error("the test itself is broken: the controller cannot read its inputs")
		}
	}
	if n != 11 {
		t.Errorf("%d tries reported", n)
	}
	select {
	case <-reached:
		t.Error("a connection came through")
	default:
	}
}
