package main

// The robotics skill is what an agent works from, so its example is run as
// written: the files, the study, the sweep, the stage and the numbers.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/solapp"
	"github.com/apv022/crimson/internal/tools"
)

func blocks(text, kind string) []string {
	var out []string
	for _, m := range regexp.MustCompile("(?s)```"+kind+"\n(.*?)```").FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

type command struct {
	line, action string
	args         map[string]any
}

// skillCommands reads the sol do commands of a skill with a real shell, in
// which sol is a script that writes down what it was given.
func skillCommands(t *testing.T, name, text string) []command {
	t.Helper()
	dir := t.TempDir()
	put := func(file, body string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	put("sol", "#!/bin/sh\nfor a in \"$@\"; do [ \"$a\" = - ] && a=$(cat); printf '%s\\0' \"$a\"; done >>\"$OUT\"; printf '\\1\\0' >>\"$OUT\"\n", 0o755)
	if x := blocks(text, "xml"); len(x) > 0 {
		put("lever.urdf", x[0], 0o644)
	}
	for _, b := range blocks(text, "json") {
		switch {
		case strings.Contains(b, "crimson-experiment/1"):
			put("lift.json", b, 0o644)
		case strings.Contains(b, "crimson-study/1"):
			put("study.json", b, 0o644)
		}
	}
	var out []command
	for _, b := range blocks(text, "sh") {
		_ = os.Remove(filepath.Join(dir, "out"))
		cmd := exec.Command("sh", "-eu", "-c", b)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "OUT="+filepath.Join(dir, "out"))
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s in\n%s", name, err, msg, b)
		}
		raw, _ := os.ReadFile(filepath.Join(dir, "out"))
		for _, call := range strings.Split(strings.TrimSuffix(string(raw), "\x01\x00"), "\x01\x00") {
			w := strings.Split(strings.TrimSuffix(call, "\x00"), "\x00")
			c := command{line: strings.Join(w, " "), args: map[string]any{}}
			if len(w) < 2 || w[0] != "do" || !strings.HasPrefix(w[1], "crimson.") {
				t.Errorf("%s: not an action of Crimson: %s", name, c.line)
				continue
			}
			c.action = strings.TrimPrefix(w[1], "crimson.")
			a, ok := actions.Get(c.action)
			if !ok {
				t.Errorf("%s: no action %s", name, c.action)
				continue
			}
			for i := 2; i < len(w); i++ {
				switch flag := strings.TrimPrefix(w[i], "--"); {
				case flag == "json":
				case i+1 == len(w):
					t.Errorf("%s: %s needs a value in %s", name, w[i], c.line)
				case flag == "args":
					i++
					if err := json.Unmarshal([]byte(w[i]), &c.args); err != nil {
						t.Errorf("%s: %v in %s", name, err, w[i])
					}
				default:
					i++
					v, err := value(a.Params.Properties[flag], w[i])
					if err != nil {
						t.Errorf("%s: %v in %s", name, err, c.line)
					}
					c.args[flag] = v
				}
			}
			out = append(out, c)
		}
	}
	return out
}

// Every command of every skill is one that its action and its operation take.
func TestSkillCommandsAreValid(t *testing.T) {
	list, err := actions.Skills()
	if err != nil {
		t.Fatal(err)
	}
	m := solapp.Manifest("1")
	n := 0
	for _, s := range list {
		text, err := actions.SkillText(s.Name)
		if err != nil {
			t.Fatal(err)
		}
		if i := strings.Index(text, "crimson do "); i >= 0 && !strings.HasPrefix(text[i:], "crimson do ACTION") {
			t.Errorf("%s teaches crimson do before sol do", s.Name)
		}
		for _, c := range skillCommands(t, s.Name, text) {
			n++
			a, _ := actions.Get(c.action)
			spec, ok := m.Action("crimson." + c.action)
			raw, _ := json.Marshal(c.args)
			if !ok {
				t.Errorf("%s: an agent does not have %s", s.Name, c.action)
			} else if err := spec.Input.Validate(raw); err != nil {
				t.Errorf("%s: Sol refuses %s: %v", s.Name, c.line, err)
			}
			if _, err := a.Params.ResolveObject(c.args); err != nil {
				t.Errorf("%s: %s: %v", s.Name, c.line, err)
			}
			id, _ := c.args["operation"].(string)
			if id == "" {
				continue
			}
			o, ok := op.Get(id)
			if !ok {
				t.Errorf("%s: no operation %s", s.Name, id)
				continue
			}
			if c.action == "run" {
				params, _ := c.args["params"].(map[string]any)
				if _, err := o.Spec().Params.ResolveObject(params); err != nil {
					t.Errorf("%s: %s: %v", s.Name, id, err)
				}
			}
		}
		if n == 0 {
			t.Errorf("%s has no commands", s.Name)
		}
	}
	if n < 50 {
		t.Errorf("only %d commands", n)
	}
	t.Log(n, "commands")
}

func TestRoboticsSkillAsWritten(t *testing.T) {
	text, err := actions.SkillText("robotics-simulation")
	if err != nil {
		t.Fatal(err)
	}
	l := newLab(t)
	var experiment, studyText, then string
	for _, b := range blocks(text, "json") {
		switch {
		case strings.Contains(b, "crimson-experiment/1"):
			experiment = b
		case strings.Contains(b, "crimson-study/1"):
			studyText = b
		case strings.HasPrefix(b, `"then"`):
			then = b
		}
	}
	l.write("models/lever.urdf", blocks(text, "xml")[0])
	l.write("experiments/lift.json", experiment)
	var def map[string]any
	if err := json.Unmarshal([]byte(studyText), &def); err != nil {
		t.Fatal(err)
	}
	must := func(action string, args map[string]any) map[string]any {
		t.Helper()
		out, err := l.do(helper, action, args)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return out
	}
	must("save_study", map[string]any{"study": "lift", "definition": def})
	run := must("run", map[string]any{"study": "lift", "wait": 50, "full": true})
	if run["status"] != "succeeded" || run["check"] != "pass" {
		t.Fatalf("%v %v %v", run["status"], run["check"], run["error"])
	}
	near := func(r map[string]any, name string, want, tol float64) {
		t.Helper()
		m, _ := r["metrics"].(map[string]any)[name].(map[string]any)
		if got, ok := m["value"].(float64); !ok || math.Abs(got-want) > tol*math.Abs(want) {
			t.Errorf("%s = %v, the skill says %v", name, m["value"], want)
		}
	}
	near(run, "hold_pivot_torque", 4.90332, 1e-5)
	near(run, "final_motor_current", 1.44215, 1e-5)

	// The sweep, as the command line in the text has it.
	var sweep map[string]any
	for _, c := range skillCommands(t, "robotics-simulation", text) {
		if c.args["sweep"] != nil {
			sweep = c.args
		}
	}
	if sweep == nil {
		t.Fatal("no sweep in the text")
	}
	sweep["full"] = true
	all := must("run", sweep)
	kids, _ := all["children"].([]any)
	if len(kids) != 4 {
		t.Fatalf("sweep %v: %v", all["status"], all["error"])
	}
	for i, load := range []float64{0.5, 1, 2, 3} {
		near(must("get_run", map[string]any{"run": kids[i], "full": true}), "hold_pivot_torque", 9.80665*(0.25+0.5*load), 2e-4)
	}

	// Reading, as in the text.
	s := must("samples", map[string]any{"run": run["id"], "channels": "Motor currents/motor, load.z", "points": 20})
	if rows, _ := s["rows"].([]any); len(rows) != 20 {
		t.Errorf("samples: %v", s)
	}
	must("report", map[string]any{"title": "Lift", "runs": []any{run["id"], all["id"]}})

	// Every metric, channel and message that the table of errors quotes must exist.
	l.write("experiments/bad.json", strings.Replace(experiment, `"torque_constant": "0.068 N*m/A", `, `"kt": 1, `, 1))
	bad := must("run", map[string]any{"operation": "robot.simulate", "params": map[string]any{"experiment": "experiments/bad.json"}, "wait": 50})
	if e := fmt.Sprint(bad["error"]); !strings.Contains(e, "torque_constant: is required") || !strings.Contains(e, "unknown field") {
		t.Errorf("messages: %s", e)
	}
	if _, ok := op.Get("model.inspect"); ok {
		found := must("run", map[string]any{"operation": "model.inspect", "params": map[string]any{"file": "models/lever.urdf"}, "wait": 50})
		if b, _ := json.Marshal(found); !strings.Contains(string(b), "body load: has a shape and moves with the model but has no mass") {
			t.Errorf("model.inspect: %s", b)
		}
		ready := must("run", map[string]any{"operation": "experiment.check", "params": map[string]any{"experiment": "experiments/lift.json"}, "wait": 50})
		if b, _ := json.Marshal(ready); !strings.Contains(string(b), "ready = 1") {
			t.Errorf("experiment.check: %s", b)
		}
	}

	// The stage needs the stress solver.
	reg := tools.NewRegistry()
	for _, id := range []string{"gmsh", "calculix"} {
		if _, err := reg.Find(id); err != nil {
			t.Log("without the stage: ", err)
			return
		}
	}
	var stage map[string]any
	if err := json.Unmarshal([]byte("{"+then+"}"), &stage); err != nil {
		t.Fatal(err)
	}
	def["then"] = stage["then"]
	must("save_study", map[string]any{"study": "stress", "definition": def})
	chain := must("run", map[string]any{"study": "stress", "wait": 55, "full": true})
	if chain["status"] != "succeeded" {
		t.Fatalf("chain: %v", chain["error"])
	}
	near(chain, "sim.equivalent_tip_load", 9.8642, 1e-4)
	near(chain, "stress.wall_sxx", -0.87682, 1e-3)
}
