package model

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func check(f fs) *Report { return Check(f.read, "experiments/e.json", nil) }

const in1 = `<inertial><mass value="1"/><inertia ixx="0.01" iyy="0.01" izz="0.01" ixy="0" ixz="0" iyz="0"/></inertial>`

func box(name, more string) string {
	return `<link name="` + name + `">` + more + `<collision><geometry><box size="0.1 0.1 0.1"/></geometry></collision></link>`
}

func experiment(model, more string) string {
	return `{"format":"crimson-experiment/1","model":{"file":"` + model + `"},"world":{"gravity":[0,0,-9.80665]},"control":{"type":"none"},"simulation":{"duration":"1 s","timestep":"1 ms"}` + more + `}`
}

// A file with many mistakes gets all of them reported at once, each with its
// path, including those that have nothing to do with a model that is missing.
func TestEveryProblemAtOnce(t *testing.T) {
	f := arm.with("circuits/m.cir", "motor\nRw 1 2 1.1\nLw 2 0 0.4m\n.end\n", "experiments/e.json", `{
 "format": "crimson-experiment/1", "titel": "x",
 "model": {"file": "models/arm.urdf", "fixed_base": true},
 "world": {"ground": {}, "objects": [
   {"name": "block", "type": "box", "pos": [0, 0, 1], "mass": "1 kg", "color": "red"},
   {"name": "ball", "type": "sphere", "radius": "5 cm", "material": "lead"}]},
 "actuators": [
   {"name": "m", "joint": "shoulder", "type": "dc-motor", "gear": 100, "voltage": "24 m", "circuit": {"file": "circuits/m.cir", "resistor": "Rw", "inductor": "Lw"}},
   {"name": "n", "joint": "nope", "type": "torque"}],
 "sensors": [{"name": "s", "type": "lidar", "body": "tip", "rays": 0, "fov": "400 deg"}],
 "control": {"type": "hold", "kp": "3 Nm"},
 "initial": {"joints": {"elbow": "200 deg"}},
 "simulation": {"timestep": "1 ms"}}`)
	want := [][2]string{
		{"titel", "unknown field"},
		{"world.ground.friction", "is required"},
		{"world.objects[block].size", "three edge lengths"},
		{"world.objects[block].color", "#rrggbb"},
		{"world.objects[ball].pos", "is required"},
		{"world.objects[ball].material", "no material"},
		{"actuators[m].voltage", ""},
		{"actuators[m].torque_constant", "is required"},
		{"actuators[n].joint", "no movable joint"},
		{"sensors[s].rays", "whole number"},
		{"sensors[s].fov", "360"},
		{"sensors[s].max_range", "is required"},
		{"control.kp", "looks like a quantity"},
		{"initial.joints.elbow", "outside its limits"},
		{"simulation.duration", "is required"},
	}
	rep := check(f)
	for _, w := range want {
		wantIssue(t, rep.Issues, Error, w[0], w[1])
	}
	if n := rep.Issues.Count(Error); n != len(want) {
		t.Errorf("%d errors, want %d", n, len(want))
		for _, i := range rep.Issues {
			t.Log(i.Severity, i.Where, i.Message)
		}
	}
	// Without the model, what depends on it cannot be said, and the rest is.
	delete(f, "models/arm.urdf")
	f["experiments/e.json"] = strings.Replace(f["experiments/e.json"], `"gear": 100,`, `"gear": "100 rad/m", "coulomb_friction": "3 N", "viscous_friction": "1 N*s/m",`, 1)
	rep = check(f)
	for _, i := range rep.Issues {
		if strings.Contains(i.Where, "friction") && i.Where != "world.ground.friction" || strings.HasSuffix(i.Where, "gear") {
			t.Errorf("without the model nobody can say that this is wrong: %+v", i)
		}
	}
	wantIssue(t, rep.Issues, Error, "model", "cannot be read")
	for i, w := range want {
		if strings.Contains(w[0], "[n].joint") || strings.HasPrefix(w[0], "initial.") {
			continue
		}
		wantIssue(t, rep.Issues, Error, want[i][0], w[1])
	}
	if rep.Robot != nil || rep.Compiled != nil {
		t.Error("a report without a model has a model")
	}
}

// A schematic gives the winding and nothing about the torque.
func TestSchematicDoesNotDetermineMotion(t *testing.T) {
	arm := arm.with("models/arm.urdf", strings.Replace(armURDF, `<link name="base">`, `<link name="base">`+in1, 1))
	motor := `"name":"m","joint":"shoulder","type":"dc-motor","gear":100,"voltage":"24 V","circuit":{"file":"c.cir","resistor":"Rw","inductor":"Lw"}`
	f := arm.with("c.cir", "motor\nV1 1 0 24\nRw 1 2 1.1\nLw 2 0 0.4m\n.end\n",
		"experiments/e.json", experiment("models/arm.urdf", `,"actuators":[{`+motor+`}]`))
	rep := check(f)
	wantIssue(t, rep.Issues, Error, "actuators[m].torque_constant", "is required")
	if len(rep.Circuits) != 1 || !strings.Contains(strings.Join(rep.Circuits[0].Open, "\n"), "torque constant and back-EMF constant of motor m") {
		t.Errorf("%+v", rep.Circuits)
	}
	open := func(rep *Report, what string) bool {
		for _, x := range rep.Facts {
			if x.Status == Undetermined && strings.Contains(x.What, what) {
				return true
			}
		}
		return false
	}
	if !open(rep, "torque_constant") || !open(rep, "tolerances") || open(rep, "gear") {
		t.Errorf("%+v", rep.Facts)
	}
	f = f.with("experiments/e.json", experiment("models/arm.urdf", `,"actuators":[{`+motor+`,"torque_constant":"0.07 N*m/A"}]`))
	rep = check(f)
	if rep.Compiled == nil || open(rep, "torque_constant") || !open(rep, "tolerances") {
		t.Errorf("%+v %+v", rep.Issues, rep.Facts)
	}
	near(t, "resistance", rep.Compiled.Actuators[0].Resistance, 1.1, 0)
	near(t, "inductance", rep.Compiled.Actuators[0].Inductance, 0.4e-3, 1e-18)
}

// The findings that model.inspect exists for, each once.
func TestURDFFindings(t *testing.T) {
	j := func(more string) string {
		return `<joint name="j" type="revolute"><parent link="a"/><child link="b"/><axis xyz="0 0 1"/>` + more + `</joint>`
	}
	lim := `<limit lower="-1" upper="1" effort="1" velocity="1"/>`
	in := func(mass, ixx, iyy, izz string) string {
		return `<inertial><mass value="` + mass + `"/><inertia ixx="` + ixx + `" iyy="` + iyy + `" izz="` + izz + `" ixy="0" ixz="0" iyz="0"/></inertial>`
	}
	for _, c := range []struct{ robot, severity, where, message string }{
		{`<link name="a"/>` + box("b", "") + j(lim), Error, "body b", "no mass and inertia"},
		{`<link name="a"/>` + box("b", `<inertial><mass value="1"/></inertial>`) + j(lim), Error, "body b", "a mass but no inertia"},
		{`<link name="a"/>` + box("b", `<inertial><inertia ixx="1" iyy="1" izz="1"/></inertial>`) + j(lim), Error, "body b", "an inertia but no mass"},
		{`<link name="a"/>` + box("b", in("1", "0.01", "0.01", "-0.01")) + j(lim), Error, "body b", "not positive definite"},
		{`<link name="a"/>` + box("b", in("1", "0.01", "0.01", "0.03")) + j(lim), Error, "body b", "triangle inequality"},
		{`<link name="a"/>` + box("b", in("-1", "0.01", "0.01", "0.01")) + j(lim), Error, "body b", "negative mass"},
		{`<link name="a"/>` + box("b", in("100", "0.1", "0.1", "0.1")) + j(lim), Warning, "body b", "out of proportion"}, // 100 t/m^3
		{`<link name="a"/>` + box("b", in("0.001", "1e-6", "1e-6", "1e-6")) + j(lim), Warning, "body b", "only 1 kg/m^3"},
		{`<link name="a"/>` + box("b", in("1", "1700", "1700", "1700")) + j(lim), Warning, "body b", "far too large"}, // kg*mm^2
		{`<link name="a"/>` + box("b", strings.Replace(in1, `<mass`, `<origin xyz="0 0 50"/><mass`, 1)) + j(lim), Warning, "body b", "outside its shapes"},
		{`<link name="a"/>` + box("b", in1) + j(""), Error, "joint j", "needs limits"},
		{`<link name="a"/>` + box("b", in1) + j(`<limit lower="-1" upper="1"/>`), Warning, "joint j", "no effort limit"},
		{`<link name="a"/>` + box("b", in1) + j(`<limit lower="-1" upper="1" effort="1"/>`), Warning, "joint j", "no velocity limit"},
		{`<link name="a"/>` + box("b", in1) + j(`<limit upper="1" effort="1" velocity="1"/>`), Warning, "joint j", "no lower"},
		{`<link name="a"/>` + box("b", in1) + j(`<limit lower="-90" upper="90" effort="1" velocity="1"/>`), Warning, "joint j", "look like degrees"},
		{`<link name="a"/>` + box("b", in1) + j(`<origin rpy="0 0 90"/>`+lim), Warning, "joint j", "looks like degrees"},
		{`<link name="a"/>` + box("b", in1) + j(lim), Warning, "joint j", "no damping"},
		{`<link name="a"/>` + box("b", in1) + j(lim), Warning, "joint j", "no friction"},
		{`<link name="a"/>` + box("b", in1) + j(lim+`<mimic joint="j"/>`), Error, "joint j", "follows itself"},
		{`<link name="a"/>` + box("b", in1) + j(lim+`<mimic joint="k"/>`), Error, "joint j", "not a movable joint"},
		{`<link name="a"/>` + box("b", in1) + box("b", in1) + j(lim), Error, "body b", "two links"},
		{`<link name="a"/>` + box("b", in1) + j(lim) + j(lim), Error, "joint j", "two joints"},
		{`<link name="a"/>` + box("b", in1) + j(lim) + `<transmission name="t"/>`, Warning, "transmission t", "not applied"},
		{`<link name="a"/>` + box("b", in1) + j(lim) + `<gazebo><plugin name="p" filename="x.so"/></gazebo>`, Warning, "gazebo", "never run"},
		{`<link name="a"/>` + box("b", in1), Error, "model", "one root link"},
		{`<link name="a"/><link name="b"><visual><geometry><mesh filename="no.stl"/></geometry></visual></link>` + j(lim), Error, "body b", "cannot be read"},
		{`<link name="a"/><link name="b"><collision><geometry><mesh filename="/etc/passwd"/></geometry></collision></link>` + j(lim), Error, "body b", "absolute path"},
		{`<link name="a"/><link name="b"><collision><geometry><mesh filename="../../x.stl"/></geometry></collision></link>` + j(lim), Error, "body b", "out of the project"},
		{`<link name="a"/><link name="b"><visual><geometry><mesh filename="open.obj"/></geometry></visual></link>` + j(lim), Warning, "mesh m/open.obj", "not closed"},
		{`<link name="a"/><link name="b">` + in1 + `<collision><geometry><mesh filename="mm.obj"/></geometry></collision></link>` + j(lim), Warning, "body b", "reaches 200 m"},
	} {
		m := prism()
		open := *m
		open.Tris = m.Tris[1:]
		f := fs{"m/r.urdf": "<robot name=\"r\">\n" + c.robot + "</robot>", "m/open.obj": obj(&open), "m/mm.obj": strings.ReplaceAll(obj(m), "v 2", "v 200")}
		r, err := Inspect(f.read, "m/r.urdf")
		if err != nil {
			t.Errorf("%s: %v", c.message, err)
			continue
		}
		wantIssue(t, r.Issues, c.severity, c.where, c.message)
		n := 0
		for _, i := range r.Issues {
			if i.Severity == c.severity && i.Where == c.where && strings.Contains(i.Message, c.message) {
				n++
			}
			if i.Line == 0 && !strings.HasPrefix(i.Where, "mesh ") {
				t.Errorf("no line: %+v", i)
			}
		}
		if n > 1 {
			t.Errorf("%s: reported %d times: %+v", c.message, n, r.Issues)
		}
	}
}

// Findings of one kind cannot push an error off the list.
func TestErrorsSurviveManyWarnings(t *testing.T) {
	var b strings.Builder
	for i := range 2 * maxIssues {
		fmt.Fprintf(&b, "<odd%d/>", i)
	}
	r, err := Inspect(fs{"r.urdf": `<robot name="r">` + box("a", "") + b.String() + `<gazebo/><link name="b"/></robot>`}.read, "r.urdf")
	if err != nil {
		t.Fatal(err)
	}
	wantIssue(t, r.Issues, Error, "model", "one root link")
	if n := r.Issues.Count(Warning); n != maxIssues+1 {
		t.Errorf("%d warnings", n)
	}
}

// A root link called world is the world: MuJoCo refuses a second body of that
// name, and what hangs on it must not fall.
func TestWorldLink(t *testing.T) {
	f := fs{"r.urdf": `<robot name="r">` + box("world", "") + box("a", in1) + box("b", in1) +
		`<joint name="f" type="fixed"><origin xyz="1 0 0" rpy="0 0 1.5707963267948966"/><parent link="world"/><child link="a"/></joint>` +
		`<joint name="j" type="continuous"><origin xyz="1 0 0"/><parent link="a"/><child link="b"/><axis xyz="0 0 1"/></joint></robot>`,
		"experiments/e.json": strings.Replace(experiment("r.urdf", ""), `"r.urdf"`, `"r.urdf","pos":[0,0,2]`, 1)}
	c := compile(t, f)
	m := inMuJoCo(t, f, c, nil)
	nearVec(t, "a", m.Bodies["a"].Pos, Vec{1, 0, 2}, 1e-12)
	nearVec(t, "b", m.Bodies["b"].Pos, Vec{1, 1, 2}, 1e-12)
	if m.NV != 1 {
		t.Errorf("%d degrees of freedom, want the joint only", m.NV)
	}
	wantIssue(t, check(f.with("experiments/e.json", strings.Replace(experiment("r.urdf", ""), `"r.urdf"`, `"r.urdf","fixed_base":false`, 1))).Issues, Error, "model.fixed_base", "called world")
}

// Shapes on both sides of a joint may overlap, also through links that are
// fixed to them, and the others collide. MuJoCo leaves out contacts next to
// the world only when told to.
func TestContactsAcrossJoints(t *testing.T) {
	f := fs{"r.urdf": `<robot name="r">` + box("base", "") + box("plate", "") + box("a", in1) + box("tool", in1) + box("b", in1) +
		`<joint name="f1" type="fixed"><parent link="base"/><child link="plate"/></joint>` +
		`<joint name="j1" type="continuous"><parent link="plate"/><child link="a"/><axis xyz="0 0 1"/></joint>` +
		`<joint name="f2" type="fixed"><parent link="a"/><child link="tool"/></joint>` +
		`<joint name="j2" type="continuous"><origin xyz="0.05 0 0"/><parent link="a"/><child link="b"/><axis xyz="0 0 1"/></joint></robot>`,
		"experiments/e.json": strings.Replace(experiment("r.urdf", ""), `"r.urdf"`, `"r.urdf","fixed_base":true`, 1)}
	m := inMuJoCo(t, f, compile(t, f), nil)
	got := fmt.Sprint(m.Pairs)
	if got != "[[b base] [b plate]]" {
		t.Errorf("contacts %s; only b and the base side are not joined directly", got)
	}
}

// Of two frictions the larger counts, one alone counts, and one declared for a
// body in the experiment decides.
func TestContactFriction(t *testing.T) {
	block := func(name, mu string, x float64) string {
		return fmt.Sprintf(`{"name":"%s","type":"box","size":[0.1,0.1,0.1],"pos":[%g,0,0.049],"mass":"1 kg"%s}`, name, x, mu)
	}
	f := fs{"r.urdf": `<robot name="r">` + box("a", in1) + `</robot>`}
	for _, c := range []struct {
		model string
		want  float64
	}{{`"friction":0.3`, 0.5}, {`"friction":0.7`, 0.7}, {`"fixed_base":false`, 0.5}} {
		f = f.with("experiments/e.json", `{"format":"crimson-experiment/1","model":{"file":"r.urdf","pos":[0,0,0.049],`+c.model+`},"control":{"type":"none"},"simulation":{"duration":"1 s"},
		 "world":{"ground":{"friction":0.5},"objects":[`+block("rough", `,"friction":0.9`, 1)+`,`+block("bare", "", 2)+`]}}`)
		m := inMuJoCo(t, f, compile(t, f), nil)
		near(t, c.model, m.Sliding["a|world"], c.want, 0)
		near(t, "rough", m.Sliding["rough|world"], 0.9, 0)
		near(t, "bare", m.Sliding["bare|world"], 0.5, 0)
	}
	f["experiments/e.json"] = strings.Replace(f["experiments/e.json"], `"world":`, `"assume":[{"body":"a","friction":0.1,"reason":"ice"}],"world":`, 1)
	near(t, "declared for the body", inMuJoCo(t, f, compile(t, f), nil).Sliding["a|world"], 0.1, 0)
}

// Mimic joints that follow a follower start where the chain puts them.
func TestMimicChain(t *testing.T) {
	lim := `<limit lower="-1" upper="1" effort="1" velocity="1"/>`
	fixed := func(joints string) string {
		return strings.Replace(experiment("r.urdf", `,"initial":{"joints":`+joints+`}`), `"r.urdf"`, `"r.urdf","fixed_base":true`, 1)
	}
	f := fs{"r.urdf": `<robot name="r"><link name="base"/>` + box("a", in1) + box("b", in1) + box("c", in1) +
		`<joint name="third" type="revolute"><parent link="b"/><child link="c"/><axis xyz="0 0 1"/>` + lim + `<mimic joint="second" multiplier="-1" offset="0.1"/></joint>` +
		`<joint name="second" type="revolute"><parent link="a"/><child link="b"/><axis xyz="0 0 1"/>` + lim + `<mimic joint="first" multiplier="2" offset="0.05"/></joint>` +
		`<joint name="first" type="revolute"><parent link="base"/><child link="a"/><axis xyz="0 0 1"/>` + lim + `</joint></robot>`,
		"experiments/e.json": fixed(`{"first":0.3}`)}
	c := compile(t, f)
	near(t, "second", c.Initial.Joints["second"], 0.65, 1e-12)
	near(t, "third", c.Initial.Joints["third"], -0.55, 1e-12)
	// A follower that starts outside its own limits is as wrong as any other.
	bad := f.with("experiments/e.json", fixed(`{"first":0.6}`))
	wantIssue(t, check(bad).Issues, Error, "initial.joints.second", "outside its limits")
}

// A mesh in millimetres with a mirrored scale: volume, centre and inertia of
// the L prism by hand. Two boxes of 2x1x1 at (1, 0.5) and 1x1x1 at (0.5, 1.5)
// give a centre of (5/6, 5/6, 1/2) and Izz = 2(4+1)/12 + 2/12 + 2(1/36+1/9) +
// 1(1/9+4/9) = 11/6.
func TestMeshMassProperties(t *testing.T) {
	m := prism()
	if err := m.check(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []float64{1, -1} {
		k := 1e-3
		p, err := m.solid(Vec{s * k, k, k})
		if err != nil {
			t.Fatal(err)
		}
		near(t, "volume", p.mass, 3e-9, 1e-21)
		nearVec(t, "centre", p.com, Vec{s * 5 / 6e3, 5 / 6e3, 0.5e-3}, 1e-15)
		near(t, "izz", p.inertia[2][2], 11./6*1e-15, 1e-27)
		// Ixy of a solid is -sum m x y about the centre: 2(1/6)(1/3) +
		// (1/3)(2/3) = 1/3, and the signs of the offsets differ.
		near(t, "ixy", p.inertia[0][1], s*1./3*1e-15, 1e-27)
	}
}

// Hostile files are refused or read in little time.
func TestHostileFiles(t *testing.T) {
	deep := strings.Repeat("<a>", 1000)
	many := strings.Repeat("<joint/>", 300_000)
	comments := "<link name='a'>" + strings.Repeat("1<!---->", 2_000_000) + "</link>"
	chain := `<link name="world"/>`
	for i := range maxBodies - 1 {
		chain += fmt.Sprintf(`<link name="l%d"><collision><geometry><sphere radius="1"/></geometry></collision></link><joint name="j%d" type="continuous"><parent link="%s"/><child link="l%d"/></joint>`, i, i, map[bool]string{true: "world", false: fmt.Sprintf("l%d", i-1)}[i == 0], i)
	}
	classes := strings.Repeat("<default class='c'><geom/>", 150) + strings.Repeat("</default>", 150)
	attrs := ""
	for i := range 50_000 {
		attrs += fmt.Sprintf(" a%d='1'", i)
	}
	files := fs{
		"entity.urdf":  `<!DOCTYPE r [<!ENTITY a "aaaa"><!ENTITY b "&a;&a;&a;">]><robot name="&b;"><link name="a"/></robot>`,
		"deep.urdf":    `<robot name="r">` + deep,
		"text.urdf":    `<robot name="r">` + comments + `</robot>`,
		"chain.urdf":   `<robot name="r">` + chain + `</robot>`,
		"joints.xml":   `<mujoco><worldbody><body>` + many + `</body></worldbody></mujoco>`,
		"default.xml":  `<mujoco><default><geom` + attrs + `/>` + classes + `</default><worldbody><body><geom/></body></worldbody></mujoco>`,
		"self.xml":     `<mujoco><include file="self.xml"/></mujoco>`,
		"out.xml":      `<mujoco><include file="../secret.xml"/></mujoco>`,
		"fanout.xml":   `<mujoco>` + strings.Repeat(`<include file="self2.xml"/>`, 2) + `</mujoco>`,
		"self2.xml":    `<mujoco/>`,
		"lying.stl":    strings.Repeat("\x00", 80) + "\xff\xff\xff\xff" + strings.Repeat("\x00", 50),
		"lying.urdf":   `<robot name="r"><link name="a"><visual><geometry><mesh filename="lying.stl"/></geometry></visual></link></robot>`,
		"netlist.cir":  "t\nR1 1 0 1\n" + strings.Repeat("+1\n", 1_000_000),
		"instance.xml": `<mujoco><asset><mesh name="m" file="big.obj"/></asset><worldbody><body name="b"><inertial mass="1" pos="0 0 0" diaginertia="1 1 1"/>` + strings.Repeat(`<geom type="mesh" mesh="m"/>`, 100_000) + `</body></worldbody></mujoco>`,
		"big.obj":      obj(prism()) + strings.Repeat("f 1 2 3\nf 3 2 1\n", 100_000),
	}
	for name, refused := range map[string]string{"entity.urdf": "document types", "deep.urdf": "nested", "text.urdf": "", "chain.urdf": "", "joints.xml": "", "default.xml": "",
		"self.xml": "included twice", "out.xml": "out of the project", "fanout.xml": "included twice", "lying.urdf": ""} {
		start := time.Now()
		_, err := Inspect(files.read, name)
		if refused == "" && err != nil || refused != "" && (err == nil || !strings.Contains(err.Error(), refused)) {
			t.Errorf("%s: %v, want %q", name, err, refused)
		}
		t.Logf("%s: %v", name, time.Since(start))
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
	start := time.Now()
	if _, err := readNetlist(files["netlist.cir"]); err != nil {
		t.Error(err)
	}
	if _, err := Inspect(files.read, "instance.xml"); err != nil {
		t.Error(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %v", d)
	}
}

// Numbers on both sides of a comment stay apart.
func TestCommentInsideNumbers(t *testing.T) {
	r, err := Inspect(fs{"m.sdf": `<sdf version="1.9"><model name="m"><link name="a"><pose>1 <!-- x --> 2 3<!-- y --> 0 0 0</pose></link></model></sdf>`}.read, "m.sdf")
	if err != nil {
		t.Fatal(err)
	}
	nearVec(t, "pose", r.Bodies[0].Pose.Pos, Vec{1, 2, 3}, 0)
}

// An MJCF file in degrees whose limits were meant in rad, and findings that
// name the included file they are in.
func TestMJCFFindings(t *testing.T) {
	f := fs{"m/a.xml": `<mujoco><include file="sub/b.xml"/></mujoco>`, "m/sub/b.xml": `<mujoco><include file="c.xml"/></mujoco>`,
		"m/sub/c.xml": "<mujoco><worldbody>\n<body name='x'><joint name='j' range='-1.57 1.57'/><geom name='g' size='1'/></body>\n<body name='x'><geom size='1' mass='1'/></body></worldbody></mujoco>"}
	r, err := Inspect(f.read, "m/a.xml")
	if err != nil {
		t.Fatal(err)
	}
	wantIssue(t, r.Issues, Warning, "joint j", "look like rad")
	wantIssue(t, r.Issues, Error, "body x", "default density")
	wantIssue(t, r.Issues, Error, "body x", "used twice")
	for _, i := range r.Issues {
		if i.File != "m/sub/c.xml" || i.Line < 2 {
			t.Errorf("%+v", i)
		}
	}
	near(t, "range", r.Movable()[0].Range[1], 1.57*math.Pi/180, 1e-15)
}

// What an MJCF file switches off is said, and sizes that only fill the memory
// and numbers that are none are refused before MuJoCo sees them.
func TestMJCFSwitchesAndSizes(t *testing.T) {
	model := func(top, body, geom string) string {
		return `<mujoco>` + top + `<worldbody><body name="b" pos="0 0 1"` + body + `><freejoint/><inertial mass="1" pos="0 0 0" diaginertia="0.01 0.01 0.01"/><geom name="g" type="box" size="0.1 0.1 0.1" mass="0" friction="0.5"` + geom + `/></body></worldbody></mujoco>`
	}
	for _, c := range []struct{ text, severity, want string }{
		{model(`<option><flag contact="disable"/></option>`, "", ""), Warning, "switches contacts off"},
		{model(`<option><flag passive="disable" limit="disable"/></option>`, "", ""), Warning, "switches joint limits off"},
		{model(`<option><flag sensor="disable"/></option>`, "", ""), Error, "sensors off"},
		{model("", ` gravcomp="0.5"`, ""), Warning, "holds 50 % of its weight"},
		{model("", "", ` solref="nan 1"`), Error, "is not a number"},
		{model(`<option impratio="-NaN"/>`, "", ""), Error, "is not a number"},
		{model(`<asset><texture name="x" type="2d" builtin="checker" width="50000" height="50000"/></asset>`, "", ""), Error, "numbers of memory"},
		{model(`<asset><texture name="x" type="cube" builtin="flat" width="4000" height="4000"/></asset>`, "", ""), Error, "numbers of memory"},
		{model(`<asset><hfield name="x" nrow="30000" ncol="30000" size="1 1 1 1"/></asset>`, "", ""), Error, "numbers of memory"},
		{model(`<sensor>`+strings.Repeat(`<user dim="9000000"/>`, 4)+`</sensor>`, "", ""), Error, "numbers of memory"},
		{model(`<asset><texture name="sky" type="skybox" builtin="gradient" width="512" height="3072"/></asset>`, "", ""), "", ""},
	} {
		f := fs{"m.xml": c.text, "experiments/e.json": `{"format":"crimson-experiment/1","model":{"file":"m.xml"},"simulation":{"duration":1}}`}
		r := check(f)
		if c.want != "" {
			found := false
			for _, i := range r.Issues {
				found = found || i.Severity == c.severity && strings.Contains(i.Message, c.want)
			}
			if !found {
				t.Errorf("no %s %q in %+v", c.severity, c.want, r.Issues)
			}
		} else {
			for _, i := range r.Issues {
				if i.Severity != Note {
					t.Errorf("%+v", i)
				}
			}
		}
	}
	off := compile(t, fs{"m.xml": model(`<option><flag contact="disable"/></option>`, "", ""), "experiments/e.json": `{"format":"crimson-experiment/1","model":{"file":"m.xml"},"simulation":{"duration":1}}`})
	for _, a := range off.Assumptions {
		if strings.Contains(a, "ontacts") {
			t.Errorf("contacts are off, but: %s", a)
		}
	}
}
