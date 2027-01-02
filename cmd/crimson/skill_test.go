package main

// The robotics skill is what an agent works from, so its example is run as
// written: the files, the study, the sweep, the stage and the numbers.

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/tools"
)

func blocks(text, kind string) []string {
	var out []string
	for _, m := range regexp.MustCompile("(?s)```"+kind+"\n(.*?)```").FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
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

	// The sweep, read out of the command line in the text.
	cmd := regexp.MustCompile(`(?s)--params '(\{.*?\})' \\\n\s*--sweep '(\{.*?\})'`).FindStringSubmatch(text)
	if cmd == nil {
		t.Fatal("no sweep in the text")
	}
	var params, sweep map[string]any
	if json.Unmarshal([]byte(cmd[1]), &params) != nil || json.Unmarshal([]byte(cmd[2]), &sweep) != nil {
		t.Fatal("the sweep is not JSON")
	}
	all := must("run", map[string]any{"operation": "robot.simulate", "params": params, "sweep": sweep, "wait": 50, "full": true})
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
