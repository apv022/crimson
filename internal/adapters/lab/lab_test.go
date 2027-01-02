package lab_test

// Every test runs the real operation through the job manager, as the page,
// the CLI and agents do.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/apv022/crimson/internal/adapters/cad"
	_ "github.com/apv022/crimson/internal/adapters/lab"
	_ "github.com/apv022/crimson/internal/adapters/robotics"

	"github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
)

type obj = map[string]any

// A base, an arm on a hinge and a tool that slides on it. The tool has no
// inertial and a mesh that is not there.
const arm = `<robot name="r">
<link name="base"><collision><geometry><box size="0.2 0.2 0.1"/></geometry></collision></link>
<link name="arm"><inertial><origin xyz="0.2 0 0"/><mass value="2"/><inertia ixx="0.001" iyy="0.02" izz="0.02" ixy="0" ixz="0" iyz="0"/></inertial>
 <visual><origin xyz="0.2 0 0"/><geometry><box size="0.4 0.05 0.05"/></geometry></visual></link>
<link name="tool"><collision><geometry><box size="0.1 0.1 0.1"/></geometry></collision><visual><geometry><mesh filename="missing.stl"/></geometry></visual></link>
<joint name="hinge" type="revolute"><origin xyz="0 0 0.1"/><parent link="base"/><child link="arm"/><axis xyz="0 0 1"/><limit lower="-2" upper="2" effort="9" velocity="3"/><dynamics damping="0.1" friction="0"/></joint>
<joint name="slide" type="prismatic"><origin xyz="0.4 0 0"/><parent link="arm"/><child link="tool"/><axis xyz="1 0 0"/><limit lower="0" upper="0.2" effort="9"/></joint>
</robot>`

func rows(b *optest.Bench, r *jobs.Record, title string) [][]any {
	b.T.Helper()
	return b.View(r, op.ViewTable, title).Table.Rows
}

func has(rows [][]any, texts ...string) bool {
	for _, r := range rows {
		line, all := fmt.Sprint(r...), true
		for _, t := range texts {
			all = all && strings.Contains(line, t)
		}
		if all {
			return true
		}
	}
	return false
}

func TestInspect(t *testing.T) {
	b := optest.New(t).File("models/r.urdf", arm)
	r := b.Run("model.inspect", obj{"file": "models/r.urdf", "density": "2700 kg/m^3", "links": []any{"tool"},
		"pose": []any{obj{"joint": "hinge", "position": "90 deg"}, obj{"joint": "slide", "position": 0.1}}})
	b.Near(r, "links", 3, 0, "")
	b.Near(r, "joints", 2, 0, "")
	b.Near(r, "errors", 2, 0, "") // the mesh, and the tool's mass
	b.Near(r, "links_without_mass", 1, 0, "")
	b.Near(r, "joint_gaps", 3, 0, "") // speed limit, damping and friction of the slide
	b.Near(r, "total_mass", 2, 0, "kg")
	// The arm points along y now.
	b.Near(r, "com_x", 0, 1e-15, "m")
	b.Near(r, "com_y", 0.2, 1e-15, "m")
	b.Near(r, "tool_y", 0.5, 1e-15, "m")
	b.Near(r, "tool_z", 0.1, 1e-15, "m")
	// 1 litre of aluminium as a cube: m a^2/6.
	b.Near(r, "suggested_tool_mass", 2.7, 1e-12, "kg")
	b.Near(r, "suggested_tool_ixx", 2.7*0.01/6, 1e-15, "kg*m^2")
	found := rows(b, r, "Findings")
	if !has(found, "error", "missing", "body tool", "models/r.urdf:5") || !has(found, "missing.stl") || !has(found, "warning", "missing", "joint slide", "velocity") {
		t.Errorf("%v", found)
	}
	if !has(rows(b, r, "Links"), "tool", "not given") {
		t.Error("a missing mass must read as not given")
	}
	text := b.View(r, op.ViewText, "How to declare").Text
	if !strings.Contains(text, `{"body": "tool", "mass": "2.7 kg"`) || !strings.Contains(text, "suggestions") || strings.Contains(text, `"arm"`) {
		t.Error(text)
	}
	s := b.View(r, op.ViewScene, "").Scene
	if len(s.Time) != 1 || len(s.Bodies) != 4 || len(s.Joints) != 2 || float64(s.Joints[0].Limit) != 9 || s.Bodies[3].Info["mass"] != "not given" {
		t.Errorf("%+v", s)
	}
	if q := float64(s.Joints[0].Q[0]); math.Abs(q-math.Pi/2) > 1e-15 {
		t.Errorf("q %v", q)
	}
	for _, d := range r.Diagnostics {
		if d.File != "models/r.urdf" || d.Line == 0 {
			t.Errorf("%+v", d)
		}
	}
	b.Fail("model.inspect", obj{"file": "models/r.urdf", "pose": []any{obj{"joint": "x", "position": 1}}}, "no movable joint")
	b.Fail("model.inspect", obj{"file": "models/r.urdf", "pose": []any{obj{"joint": "hinge", "position": "3 m"}}}, "hinge")
	b.Fail("model.inspect", obj{"file": "models/r.urdf", "links": []any{"x"}}, "no link")
	b.File("models/x.urdf.xacro", `<robot xmlns:xacro="http://ros.org/wiki/xacro"/>`)
	b.Fail("model.inspect", obj{"file": "models/x.urdf.xacro"}, "expand it first")
	b.File("models/x.xml", `<html/>`)
	b.Fail("model.inspect", obj{"file": "models/x.xml"}, "root element")
}

// A suggestion is never used by itself: the experiment fails until it is
// declared, and then runs with the same numbers.
func TestSuggestionsHaveToBeDeclared(t *testing.T) {
	model := strings.Replace(arm, `<visual><geometry><mesh filename="missing.stl"/></geometry></visual>`, "", 1)
	e := func(assume string) string {
		return `{"format":"crimson-experiment/1","model":{"file":"models/r.urdf","fixed_base":true},` + assume + `"control":{"type":"none"},"simulation":{"duration":"10 ms"}}`
	}
	b := optest.New(t).File("models/r.urdf", model).File("experiments/e.json", e(""))
	r := b.Run("model.inspect", obj{"file": "models/r.urdf", "density": 2700.0})
	r = b.Run("experiment.check", obj{"experiment": "experiments/e.json"})
	b.Near(r, "ready", 0, 0, "")
	b.Near(r, "errors", 1, 0, "")
	b.Near(r, "total_mass", 2, 0, "kg")
	r = b.Run("model.inspect", obj{"file": "models/r.urdf", "density": 2700.0})
	text := b.View(r, op.ViewText, "How to declare").Text
	_, entry, _ := strings.Cut(text, "\n\n")
	// The base stands still and is suggested as well.
	b.File("experiments/e.json", e(`"assume":[`+entry+`],`))
	r = b.Run("experiment.check", obj{"experiment": "experiments/e.json"})
	b.Near(r, "ready", 1, 0, "")
	b.Near(r, "total_mass", 2+2.7+2700*0.2*0.2*0.1, 1e-9, "kg")
	if !has(rows(b, r, "Who says what"), "assumed", "tool", "2.7", "the experiment", "") {
		t.Error("the assumption has no author")
	}
}

func TestCheck(t *testing.T) {
	b := optest.New(t).File("models/r.urdf", arm).File("circuits/m.cir", "driver\nV1 a 0 24\nRw a b 1.1\nLw b 0 0.4m\n.control\nshell touch /tmp/never\n.endc\n.end\n").
		File("control/mine.py", "raise SystemExit('this must never run')\n").
		File("experiments/e.json", `{"format":"crimson-experiment/1","title":"T","model":{"file":"models/r.urdf","fixed_base":true},
 "world":{"ground":{"friction":0.8},"objects":[{"name":"ball","type":"sphere","radius":"5 cm","pos":[1,0,1],"mass":"1 kg"}]},
 "actuators":[{"name":"m","joint":"hinge","type":"dc-motor","gear":100,"voltage":"24 V","circuit":{"file":"circuits/m.cir","resistor":"Rw","inductor":"Lw"}}],
 "sensors":[{"name":"s","type":"encoder","joint":"nope"}],
 "control":{"type":"python","file":"control/mine.py"},
 "simulation":{"duration":"1 s"}}`)
	r := b.Run("experiment.check", obj{"experiment": "experiments/e.json"})
	b.Near(r, "ready", 0, 0, "")
	b.Near(r, "errors", 4, 0, "") // torque constant, sensor joint, tool's mass, mesh
	b.Near(r, "circuits", 1, 0, "")
	found := rows(b, r, "Findings")
	for _, w := range [][]string{{"actuators[m].torque_constant", "missing"}, {"sensors[s].joint", "hinge, slide"}, {"body tool", "no mass"}, {"missing.stl"}, {"circuit circuits/m.cir", "never run"}} {
		if !has(found, w...) {
			t.Errorf("no finding %v in %v", w, found)
		}
	}
	text := b.View(r, op.ViewText, "What decides").Text
	for _, w := range []string{"On its own it does not determine how anything moves", "- the torque constant and back-EMF constant of motor m. Without it", "- the rotor inertia of motor m", "cannot be simulated: 4 errors"} {
		if !strings.Contains(text, w) {
			t.Errorf("the text does not say %q:\n%s", w, text)
		}
	}
	if strings.Contains(text, "- the gear ratio") {
		t.Error("the experiment gives the gear ratio")
	}
	facts := rows(b, r, "Who says what")
	for _, w := range [][]string{{"undetermined", "torque_constant", "nobody"}, {"assumed", "no rotor_inertia given", "Crimson"}, {"assumed", "joint slide: friction", "0 N", "Crimson"}, {"assumed", "the larger one counts", "MuJoCo"}, {"determined", "actuators[m].voltage", "24 V", "the experiment"}, {"determined", "body arm", "2 kg", "models/r.urdf"}} {
		if !has(facts, w...) {
			t.Errorf("no fact %v in %v", w, facts)
		}
	}
	s := b.View(r, op.ViewScene, "").Scene
	if s.Bodies[0].Geoms[0].Type != "plane" || s.Bodies[len(s.Bodies)-1].Name != "ball" {
		t.Errorf("%+v", s.Bodies)
	}
	if len(r.Solvers) != 0 {
		t.Errorf("a check used %v", r.Solvers)
	}
	// Files that are not there, also the model itself, are findings.
	if err := os.Remove(filepath.Join(b.Project.Root, "models", "r.urdf")); err != nil {
		t.Fatal(err)
	}
	r = b.Run("experiment.check", obj{"experiment": "experiments/e.json"})
	if found = rows(b, r, "Findings"); !has(found, "model", "cannot be read") || !has(found, "torque_constant") {
		t.Errorf("%v", found)
	}
	b.File("experiments/bad.json", `{"format":`)
	r = b.Run("experiment.check", obj{"experiment": "experiments/bad.json"})
	if !has(rows(b, r, "Findings"), "line 1", "not a valid experiment") {
		t.Error("broken JSON")
	}
	b.File("experiments/out.json", `{"format":"crimson-experiment/1","model":{"file":"../../etc/passwd"},"simulation":{"duration":1}}`)
	r = b.Run("experiment.check", obj{"experiment": "experiments/out.json"})
	if !has(rows(b, r, "Findings"), "model.file", "out of the project") {
		t.Error("a path out of the project")
	}
}

// The start that a check draws is the start that a simulation has.
func TestCheckShowsTheStartOfTheSimulation(t *testing.T) {
	model := strings.Replace(arm, `<visual><geometry><mesh filename="missing.stl"/></geometry></visual>`, `<inertial><mass value="1"/><inertia ixx="0.01" iyy="0.01" izz="0.01" ixy="0" ixz="0" iyz="0"/></inertial>`, 1)
	b := optest.New(t).File("models/r.urdf", model).File("experiments/e.json", `{"format":"crimson-experiment/1","model":{"file":"models/r.urdf","fixed_base":true,"pos":[0,0,1],"rpy":["30 deg",0,0]},
 "world":{"gravity":[0,0,-9.80665],"objects":[{"name":"ball","type":"box","size":[0.1,0.2,0.3],"pos":[1,0,1],"rpy":[0.1,0.2,0.3],"mass":"1 kg"}]},
 "initial":{"joints":{"hinge":"40 deg","slide":"5 cm"},"bodies":{"ball":{"pos":[2,0,1]}}},"control":{"type":"none"},"simulation":{"duration":"10 ms"}}`)
	p := obj{"experiment": "experiments/e.json"}
	sim := b.View(b.Run("robot.simulate", p), op.ViewScene, "").Scene
	still := b.View(b.Run("experiment.check", p), op.ViewScene, "").Scene
	if len(sim.Bodies) != len(still.Bodies) {
		t.Fatalf("%d and %d bodies", len(sim.Bodies), len(still.Bodies))
	}
	for i, a := range sim.Bodies {
		c := still.Bodies[i]
		if a.Name != c.Name || a.Parent != c.Parent || len(a.Geoms) != len(c.Geoms) {
			t.Errorf("%+v\n%+v", a, c)
		}
		for k := range 3 {
			if d := float64(a.Pos[k] - c.Pos[k]); math.Abs(d) > 1e-5 { // the scene is rounded
				t.Errorf("%s pos %d differs by %g", a.Name, k, d)
			}
		}
		dot := 0.0
		for k := range 4 {
			dot += float64(a.Quat[k] * c.Quat[k])
		}
		if math.Abs(math.Abs(dot)-1) > 1e-5 {
			t.Errorf("%s turned by %g", a.Name, dot)
		}
		for k := range a.Geoms {
			if a.Geoms[k].Type != c.Geoms[k].Type || a.Geoms[k].Role != c.Geoms[k].Role {
				t.Errorf("%+v\n%+v", a.Geoms[k], c.Geoms[k])
			}
		}
	}
}

// What collides is also seen, unless the file puts it in one of MuJoCo's hidden
// groups; a body that has only such shapes shows them. Check and run agree.
func TestShapesThatCollideAreSeen(t *testing.T) {
	b := optest.New(t).File("models/m.xml", `<mujoco><worldbody><body name="a" pos="0 0 1"><freejoint/><inertial pos="0 0 0" mass="1" diaginertia="0.01 0.01 0.01"/>
 <geom type="box" size="0.1 0.1 0.1"/><geom type="sphere" size="0.1" contype="0" conaffinity="0"/><geom type="box" size="0.2 0.2 0.2" group="3"/></body>
 <body name="b" pos="2 0 1"><freejoint/><inertial pos="0 0 0" mass="1" diaginertia="0.01 0.01 0.01"/><geom type="sphere" size="0.1" group="3"/></body></worldbody></mujoco>`).
		File("experiments/e.json", `{"format":"crimson-experiment/1","model":{"file":"models/m.xml"},"world":{"gravity":[0,0,-9.80665]},"control":{"type":"none"},"simulation":{"duration":"10 ms"}}`)
	for _, op_ := range []string{"experiment.check", "robot.simulate"} {
		got := ""
		for _, body := range b.View(b.Run(op_, obj{"experiment": "experiments/e.json"}), op.ViewScene, "").Scene.Bodies {
			for _, g := range body.Geoms {
				got += g.Role + " "
			}
		}
		if got != "both visual collision both " {
			t.Errorf("%s: %s", op_, got)
		}
	}
}

// From a CAD part to a link's inertial: the STL that cad.part writes, in mm,
// gives the same mass, centre and inertia through a URDF mesh with a scale.
func TestCADPartToInertial(t *testing.T) {
	b := optest.New(t)
	shapes := []any{obj{"kind": "box", "width": "60 mm", "depth": "40 mm", "height": "10 mm", "anchor": "corner"}, obj{"kind": "box", "width": "10 mm", "depth": "40 mm", "height": "50 mm", "anchor": "corner"}}
	part := b.Run("cad.part", obj{"features": shapes, "density": "2700 kg/m^3"})
	// By hand: 60x40x10 + 10x40x40 above it = 24000 + 16000 mm^3.
	b.Near(part, "volume", 40000, 1e-6, "mm^3")
	name := ""
	for _, a := range part.Artifacts {
		if strings.HasSuffix(a.Path, ".stl") {
			name = a.Path
		}
	}
	data, err := os.ReadFile(filepath.Join(b.Project.Root, "runs", part.ID, "work", name))
	if err != nil {
		t.Fatal(err)
	}
	b.File("models/part.stl", string(data)).File("models/p.urdf", `<robot name="p"><link name="part"><visual><geometry><mesh filename="part.stl" scale="0.001 0.001 0.001"/></geometry></visual></link></robot>`)
	r := b.Run("model.inspect", obj{"file": "models/p.urdf", "density": "2700 kg/m^3", "links": []any{"part"}})
	value := func(name string) float64 { return float64(part.Metrics[name].Value) }
	b.Near(r, "suggested_part_mass", 0.108, 1e-9, "kg")
	b.Near(r, "suggested_part_mass", value("mass"), 1e-9, "kg")
	// x: (24000*30 + 16000*5)/40000 = 20 mm; z: (24000*5 + 16000*30)/40000 = 15 mm.
	b.Near(r, "suggested_part_com_x", 0.020, 1e-9, "m")
	b.Near(r, "suggested_part_com_z", 0.015, 1e-9, "m")
	for _, i := range []string{"ixx", "iyy", "izz", "ixy", "ixz", "iyz"} {
		b.Near(r, "suggested_part_"+i, value(i)*1e-6, 1e-11, "kg*m^2")
	}
}
