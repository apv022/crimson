package actions

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

func init() {
	// A body that falls for 2 s, sampled at 1 kHz, as robot runs report it.
	op.Register(op.Func{S: op.Spec{ID: "act.fall", Domain: "test", Title: "Fall", Params: schema.Obj(schema.F("g", schema.Num("g").With(10)))},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			n := 2001
			g := env.Float("g")
			t, z, pos, quat, slow, slowT := make([]float64, n), make([]float64, n), []float64{}, []float64{}, []float64{}, []float64{}
			for i := range n {
				t[i] = float64(i) * 1e-3
				z[i] = -g * t[i] * t[i] / 2
				pos, quat = append(pos, 1, 2, z[i]), append(quat, 1, 0, 0, 0)
				if i%100 == 0 {
					slowT, slow = append(slowT, t[i]), append(slow, t[i])
				}
			}
			z[500] = 7 // one sample out of line, which thinning must not hide
			r := &op.Result{}
			r.Set("g", op.M(g, "m/s^2", ""))
			p := op.PlotView("Height", "Time", "s", "Height", "m", op.Line("ball", t, z), op.Line("clock", slowT, slow))
			p.Plot.Series[1].Unit = "s"
			r.Add(p, op.PlotView("Path", "x", "m", "y", "m", op.Line("loop", []float64{0, 1, 0, -1}, []float64{1, 0, -1, 0})),
				op.View{Type: op.ViewScene, Title: "Motion", Scene: &op.Scene{Time: t, Bodies: []op.SceneBody{
					{Name: "post", Mass: 3, Pos: []float64{0, 0, 0}, Quat: []float64{1, 0, 0, 0}},
					{Name: "ball", Mass: 1, Pos: pos, Quat: quat, Geoms: []op.SceneGeom{{Type: "sphere", Size: []float64{0.1}}}}}}})
			return r, nil
		}})
}

func TestSamples(t *testing.T) {
	c := newCore(t)
	id := do(t, c, agent, "project_create", map[string]any{"name": "S"})["id"]
	run := do(t, c, agent, "run", map[string]any{"project": id, "operation": "act.fall", "wait": 30})["run"]
	read := func(args map[string]any) (map[string]any, error) {
		args["project"], args["run"] = id, run
		out, err := tryDo(c, agent, "samples", args)
		if err != nil {
			return nil, err
		}
		b, _ := json.Marshal(out)
		var m map[string]any
		return m, json.Unmarshal(b, &m)
	}
	list, err := read(map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	lines := list["channels"].([]any)
	if len(lines) != 6 || lines[0] != "Height/ball [m]: 2001 points, min -20 at 2 s, max 7 at 0.5 s, last -20" {
		t.Fatalf("channels %q", lines)
	}

	// Two curves with different sampling share rows; the spike shows in the
	// extremes though no row falls on it.
	got, err := read(map[string]any{"channels": "Height/ball, clock, motion/ball.z", "points": 5})
	if err != nil {
		t.Fatal(err)
	}
	rows := got["rows"].([]any)
	if len(rows) != 5 || len(got["columns"].([]any)) != 4 {
		t.Fatalf("%v %v", got["columns"], rows)
	}
	for i, r := range rows {
		x := float64(i) * 0.5
		z := -5 * x * x
		v := r.([]any)
		if i == 1 {
			z = 7 // the sample itself, not an interpolation
		}
		if v[0].(float64) != x || math.Abs(v[1].(float64)-z) > 1e-4 || math.Abs(v[2].(float64)-x) > 1e-9 || math.Abs(v[3].(float64)+5*x*x) > 1e-4 {
			t.Errorf("row %d: %v", i, v)
		}
	}
	got, err = read(map[string]any{"channels": "height/ball", "from": 1, "to": 1.25, "points": 3})
	if err != nil {
		t.Fatal(err)
	}
	if rows = got["rows"].([]any); len(rows) != 3 || rows[0].([]any)[0] != 1.0 || rows[2].([]any)[0] != 1.25 || !strings.Contains(got["channels"].([]any)[0].(string), "251 points") {
		t.Errorf("range %v %v", got["channels"], rows)
	}
	if got, err = read(map[string]any{"channels": "loop"}); err != nil || len(got["rows"].([]any)) != 4 {
		t.Errorf("a closed curve: %v %v", got, err)
	}
	for args, want := range map[string]string{"nothing": "no channel matches", "loop,height/ball": "different x axes"} {
		if _, err := read(map[string]any{"channels": args}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", args, err)
		}
	}
	if _, err := read(map[string]any{"channels": "height/ball", "from": 5}); err == nil || !strings.Contains(err.Error(), "from 0 to 2 s") {
		t.Errorf("beyond the end: %v", err)
	}

	// The large views come as a description, which is small.
	v, err := tryDo(c, agent, "view", map[string]any{"project": id, "run": run, "index": 2})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(v); len(b) > 1500 || !strings.Contains(string(b), "1.0000, 2.0000, -20.0000") {
		t.Errorf("scene %s", b[:min(len(b), 1500)])
	}
	if b, _ := json.Marshal(do(t, c, agent, "view", map[string]any{"project": id, "run": run, "index": 2, "full": true})); len(b) < 20000 {
		t.Error("full=true gives no scene")
	}

	// Comparing is one line per metric that changed.
	other := do(t, c, agent, "run", map[string]any{"project": id, "operation": "act.fall", "params": map[string]any{"g": 5}, "wait": 30})["run"]
	cmp := do(t, c, agent, "compare", map[string]any{"project": id, "runs": []any{run, other}})
	if m := cmp["metrics"].([]any); len(m) != 1 || m[0] != "g [m/s^2]: 10 | 5 (-5, -50 %)" {
		t.Errorf("compare %v", cmp)
	}

	// A sweep's answer holds what its checks look at, for every value.
	sweep := do(t, c, agent, "run", map[string]any{"project": id, "operation": "act.fall", "wait": 30, "sweep": map[string]any{"param": "g", "values": []any{1, 2}},
		"checks": []any{map[string]any{"metric": "g", "op": "<=", "value": "1.5 m/s^2"}}})
	if b, _ := json.Marshal(sweep); sweep["check"] != "fail" || !strings.Contains(string(b), "check pass; g = 1 m/s^2") || !strings.Contains(string(b), "check fail; g = 2 m/s^2") {
		t.Errorf("sweep %v", sweep)
	}
}

func TestSkills(t *testing.T) {
	c := newCore(t)
	list := do(t, c, agent, "skills", nil)["skills"].([]any)
	if len(list) < 11 {
		t.Fatalf("%d skills", len(list))
	}
	for _, s := range list {
		s := s.(map[string]any)
		name, about := s["name"].(string), s["description"].(string)
		text := do(t, c, agent, "skill", map[string]any{"name": name})["text"].(string)
		// The limits of the Agent Skills format.
		if about == "" || len(about) > 1024 || frontValue(text, "name") != name || len(text) > 24<<10 {
			t.Errorf("%s: name %q, %d characters about it, %d bytes", name, frontValue(text, "name"), len(about), len(text))
		}
	}
	if _, err := tryDo(c, agent, "skill", map[string]any{"name": "../README"}); err == nil {
		t.Error("read outside the skills")
	}
}
