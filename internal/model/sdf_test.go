package model

import (
	"math"
	"testing"
)

// MuJoCo does not read SDF, so these values are worked out by hand. All turns
// are quarter turns, which move axes onto axes.
//
// Link a sits at (1, 2, 3), turned 90 degrees about z: its x axis points along
// the model's y and its y axis along -x. Link b is given in a, 0.5 m up and
// turned 90 degrees about x. Together that is Rz(90) Rx(90), which takes
// x to y, y to z and z to x. So b is at (1, 2, 3.5).
const sdfModel = `<?xml version="1.0"?>
<sdf version="1.9"><model name="m">
 <frame name="f" attached_to="a"><pose>0 0 1 0 0 1.5707963267948966</pose></frame>
 <link name="a"><pose degrees="true">1 2 3 0 0 90</pose>
  <inertial><mass>2</mass><inertia><ixx>0.1</ixx><iyy>0.2</iyy><izz>0.25</izz></inertia></inertial>
  <collision name="c"><geometry><box><size>0.4 0.2 0.2</size></box></geometry><surface><friction><ode><mu>0.7</mu><mu2>0.7</mu2></ode></friction></surface></collision>
 </link>
 <link name="b"><pose relative_to="a" degrees="true">0 0 0.5 90 0 0</pose>
  <inertial><pose degrees="true">0 0.3 0.1 0 0 90</pose><mass>1</mass><inertia><ixx>0.02</ixx><iyy>0.01</iyy><izz>0.03</izz></inertia></inertial>
  <visual name="v"><pose rotation_format="quat_xyzw">0.1 0 0 0 0 0.7071067811865476 0.7071067811865476</pose><geometry><cylinder><radius>0.05</radius><length>0.3</length></cylinder></geometry></visual>
 </link>
 <link name="c"><pose relative_to="slide">0 0 0 0 0 0</pose><inertial><mass>0.5</mass><inertia><ixx>0.01</ixx><iyy>0.01</iyy><izz>0.01</izz></inertia></inertial></link>
 <joint name="turn" type="revolute"><parent>a</parent><child>b</child><pose>0 0.2 0 0 0 0</pose>
  <axis><xyz AXIS/><limit><lower>-2</lower><upper>2</upper><effort>5</effort><velocity>3</velocity></limit><dynamics><damping>0.4</damping><friction>0</friction></dynamics></axis></joint>
 <joint name="slide" type="prismatic"><parent>b</parent><child>c</child><pose relative_to="b">0 0 0.6 0 0 0</pose>
  <axis><xyz expressed_in="b">0 0 2</xyz><limit><lower>-1e16</lower><upper>1e16</upper></limit><mimic joint="turn"><multiplier>0.5</multiplier><offset>0.1</offset><reference>0.2</reference></mimic></axis></joint>
</model></sdf>`

func sdfWith(t *testing.T, axis string) *Robot {
	t.Helper()
	r, err := Inspect(fs{"m.sdf": replaceOnce(t, sdfModel, "<xyz AXIS/>", axis)}.read, "m.sdf")
	if err != nil {
		t.Fatal(err)
	}
	if r.Issues.Count(Error) > 0 {
		t.Fatalf("%+v", r.Issues)
	}
	return r
}

func nearVec(t *testing.T, what string, got, want Vec, tol float64) {
	t.Helper()
	for i := range want {
		near(t, what+" "+"xyz"[i:i+1], got[i], want[i], tol)
	}
}

func TestSDFFrames(t *testing.T) {
	const tol = 1e-12
	// Each of these is the model's x axis, seen from another frame.
	for name, axis := range map[string]string{
		"in the model": `<xyz expressed_in="__model__">1 0 0</xyz>`,
		"in the joint": `<xyz>0 0 1</xyz>`, // b's z is the model's x
		"in link a":    `<xyz expressed_in="a">0 -1 0</xyz>`,
		// f turns a further quarter about z, so its x is the model's -x.
		"in a frame": `<xyz expressed_in="f">-1 0 0</xyz>`,
	} {
		t.Run(name, func(t *testing.T) {
			r := sdfWith(t, axis)
			j, _ := r.Joint("turn")
			nearVec(t, "axis in b", j.Axis, Vec{0, 0, 1}, tol)
			nearVec(t, "anchor in b", j.Pos, Vec{0, 0.2, 0}, tol)

			at := r.Poses(nil, nil)
			nearVec(t, "a", at[0].Pos, Vec{1, 2, 3}, tol)
			nearVec(t, "b", at[1].Pos, Vec{1, 2, 3.5}, tol)
			nearVec(t, "c", at[2].Pos, Vec{1.6, 2, 3.5}, tol) // 0.6 along b's z

			// The anchor is b + 0.2 along b's y: (1, 2, 3.7). A quarter turn
			// about the model's x takes z to -y and so b, 0.2 below the
			// anchor, to 0.2 on its +y side. b's axes are then x up, y along
			// -y and z along x.
			q := r.Follow(map[string]float64{"turn": math.Pi / 2})
			near(t, "slide", q["slide"], 0.5*(math.Pi/2-0.2)+0.1, tol)
			q["slide"] = 0.25
			at = r.Poses(q, nil)
			nearVec(t, "b turned", at[1].Pos, Vec{1, 2.2, 3.7}, tol)
			nearVec(t, "b's x", rotate(at[1].Quat, Vec{1, 0, 0}), Vec{0, 0, 1}, tol)
			nearVec(t, "b's y", rotate(at[1].Quat, Vec{0, 1, 0}), Vec{0, -1, 0}, tol)
			nearVec(t, "c turned", at[2].Pos, Vec{1.85, 2.2, 3.7}, tol)

			// The inertial frame of b is turned a quarter about z, so ixx and
			// iyy change places: diag(0.01, 0.02, 0.03) in b.
			b := r.Body("b")
			near(t, "ixx in b", b.Inertia[0][0], 0.01, tol)
			near(t, "iyy in b", b.Inertia[1][1], 0.02, tol)
			world := turn(at[1].Quat, *b.Inertia)
			for i, w := range (Vec{0.03, 0.02, 0.01}) {
				near(t, "world inertia", world[i][i], w, tol)
			}

			// Centres of mass: a (1, 2, 3); b + (0, 0.3, 0.1) in b is
			// (1.1, 1.9, 3.7); c (1.85, 2.2, 3.7).
			m, com, in, whole := r.Composite(at)
			near(t, "mass", m, 3.5, tol)
			want := Vec{(2*1 + 1.1 + 0.5*1.85) / 3.5, (2*2 + 1.9 + 0.5*2.2) / 3.5, (2*3 + 3.7 + 0.5*3.7) / 3.5}
			nearVec(t, "centre of mass", com, want, tol)
			// Izz = own izz + m times the squared distance in the x-y plane.
			// a turned about z keeps izz; b's is 0.01 as above.
			izz := 0.25 + 0.01 + 0.01
			for _, p := range [][3]float64{{2, 1, 2}, {1, 1.1, 1.9}, {0.5, 1.85, 2.2}} {
				izz += p[0] * ((p[1]-want[0])*(p[1]-want[0]) + (p[2]-want[1])*(p[2]-want[1]))
			}
			near(t, "izz", in[2][2], izz, tol)
			if !whole {
				t.Error("not whole")
			}
		})
	}
}

// What the compiler writes for the same model, in MuJoCo.
func TestSDFCompiled(t *testing.T) {
	f := fs{"m.sdf": replaceOnce(t, sdfModel, "<xyz AXIS/>", "<xyz>0 0 1</xyz>"), "experiments/e.json": `{"format":"crimson-experiment/1","model":{"file":"m.sdf","fixed_base":true},
	 "world":{"gravity":[0,0,-9.80665]},"control":{"type":"none"},"initial":{"joints":{"turn":"90 deg"}},"simulation":{"duration":"1 s"}}`}
	c := compile(t, f)
	m := inMuJoCo(t, f, c, c.Initial.Joints)
	rep := Check(f.read, "experiments/e.json", nil)
	sameAsMuJoCo(t, rep.Robot, m, c.Initial.Joints)
	near(t, "slide follows", c.Initial.Joints["slide"], 0.5*(math.Pi/2-0.2)+0.1, 1e-12)
	near(t, "friction of a", m.Friction["a:collision:0"], 0.7, 0)
	near(t, "damping", m.Joints["turn"].Damping, 0.4, 0)
	nearVec(t, "b", m.Bodies["b"].Pos, Vec{1, 2.2, 3.7}, 1e-12)
	if j := m.Joints["slide"]; j.Limited != 0 {
		t.Errorf("limits of 1e16 mean none: %+v", j)
	}
}

func TestSDFFindings(t *testing.T) {
	link := func(more string) string {
		return `<sdf version="1.9"><model name="m">` + "\n" + `<link name="a">` + more + `</link></model></sdf>`
	}
	for _, c := range []struct{ text, severity, where, message string }{
		{link(`<inertial><mass>1</mass></inertial>`), Warning, "body a", "no inertia"},
		{link(`<inertial auto="true"/><collision name="c"><geometry><sphere><radius>0.1</radius></sphere></geometry></collision>`), Error, "body a", "default density"},
		{link(`<inertial><mass>1</mass><inertia><ixx>1</ixx><iyy>1</iyy></inertia></inertial>`), Error, "body a", "lacks izz"},
		{link(`<visual name="v"><geometry><heightmap/></geometry></visual>`), Warning, "body a", "heightmap"},
		{link(`<sensor name="s" type="camera"><plugin name="p" filename="x.so"/></sensor>`), Warning, "body a", "never run"},
		{link(`<pose>0 0 0 0 0 90</pose>`), Warning, "link a", "degrees"},
		{link(`<pose frame="b">0 0 0 0 0 0</pose>`), Error, "link a", "old attribute"},
		{link(`</link><link name="a">`), Error, "link a", "used twice"},
		{link(`</link><joint name="j" type="fixed"><parent>a</parent><child>nobody</child></joint><link name="b">`), Error, "joint j", "must be links"},
		{link(`</link><link name="b"></link><joint name="j" type="revolute"><parent>a</parent><child>b</child></joint><link name="c">`), Error, "joint j", "has no axis"},
		{link(`</link><link name="b"></link><joint name="j" type="revolute2"><parent>a</parent><child>b</child></joint><link name="c">`), Error, "joint j", "revolute2"},
		{link(`</link><include><uri>model://x</uri></include><link name="c">`), Error, "model", "nested <include>"},
	} {
		r, err := Inspect(fs{"m.sdf": c.text}.read, "m.sdf")
		if err != nil {
			t.Errorf("%s: %v", c.text, err)
			continue
		}
		wantIssue(t, r.Issues, c.severity, c.where, c.message)
	}
	// Chains of frames that bite their tail.
	loop := link(`</link><frame name="f"><pose relative_to="g"/></frame><frame name="g"><pose relative_to="f"/></frame><link name="c">`)
	if _, err := Inspect(fs{"m.sdf": loop}.read, "m.sdf"); err == nil {
		t.Error("a loop of frames was accepted")
	}
}

// An automatic inertia from a declared density: a 0.2 x 0.4 x 0.6 m box of
// 500 kg/m^3 weighs 24 kg, with Ixx = m/12 (0.4^2 + 0.6^2) = 1.04 kg*m^2.
func TestSDFAutoInertia(t *testing.T) {
	x := `<sdf version="1.11"><model name="m"><link name="a"><inertial auto="true"><density>1</density></inertial>
	 <collision name="c"><pose>1 0 0 0 0 0</pose><density>500</density><geometry><box><size>0.2 0.4 0.6</size></box></geometry></collision></link></model></sdf>`
	r, err := Inspect(fs{"m.sdf": x}.read, "m.sdf")
	if err != nil {
		t.Fatal(err)
	}
	b := r.Bodies[0]
	near(t, "mass", *b.Mass, 24, 1e-12)
	near(t, "ixx", b.Inertia[0][0], 1.04, 1e-12)
	nearVec(t, "com", b.COM, Vec{1, 0, 0}, 1e-12)
}
