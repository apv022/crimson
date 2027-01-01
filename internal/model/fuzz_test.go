package model

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// fuzzModel reads the file as a model and inside an experiment. Nothing may
// panic, and what is accepted must be made of finite numbers.
func fuzzModel(t *testing.T, file, text string) {
	if len(text) > 1<<16 {
		return
	}
	f := fs{"m/" + file: text, "m/a.obj": "v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\nf 1 3 2\nf 1 2 4\nf 2 3 4\nf 1 4 3\n", "m/b.xml": "<mujoco><default><geom density='1'/></default></mujoco>"}
	r, err := Inspect(f.read, "m/"+file)
	if err == nil {
		for i, p := range r.Poses(r.Follow(nil), nil) {
			if r.Bodies[i].Parent >= i {
				t.Fatalf("body %d hangs on %d", i, r.Bodies[i].Parent)
			}
			if r.Issues.Count(Error) == 0 {
				for _, v := range append(p.Pos[:], p.Quat[:]...) {
					if math.IsNaN(v) {
						t.Fatalf("body %s has no position", r.Bodies[i].Name)
					}
				}
			}
		}
	}
	for _, fixed := range []string{"", `,"fixed_base":true`} {
		f["e.json"] = `{"format":"crimson-experiment/1","model":{"file":"m/` + file + `"` + fixed + `},"world":{"ground":{"friction":1}},"control":{"type":"none"},"simulation":{"duration":1}}`
		rep := Check(f.read, "e.json", nil)
		if rep.Compiled == nil {
			if rep.Issues.Count(Error) == 0 {
				t.Fatal("refused without a reason")
			}
			continue
		}
		if s := rep.Compiled.MJCF; strings.Contains(s, "NaN") || strings.Contains(s, "+Inf") || strings.Contains(s, "-Inf") {
			t.Fatalf("not a number in %s", s)
		}
		n := 0
		if _, err := parseXML("x", []byte(rep.Compiled.MJCF), &n); err != nil {
			t.Fatalf("the compiled model is not XML: %v\n%s", err, rep.Compiled.MJCF)
		}
	}
}

func FuzzURDF(f *testing.F) {
	f.Add(armURDF)
	f.Add(`<robot name="r"><link name="world"/><link name="a">` + in1 + `<visual><geometry><mesh filename="package://x/a.obj" scale="1 -1 1"/></geometry></visual></link><joint name="j" type="prismatic"><parent link="world"/><child link="a"/><limit lower="0" upper="1"/><mimic joint="j"/></joint></robot>`)
	f.Fuzz(func(t *testing.T, s string) { fuzzModel(t, "r.urdf", s) })
}

func FuzzSDF(f *testing.F) {
	f.Add(strings.Replace(sdfModel, "<xyz AXIS/>", "<xyz>0 0 1</xyz>", 1))
	f.Add(`<sdf version="1.9"><model name="m"><static>1</static><link name="a"><inertial auto="1"><mass>1</mass></inertial><collision name="c"><geometry><mesh><uri>a.obj</uri></mesh></geometry></collision></link><joint name="j" type="ball"><parent>world</parent><child>a</child></joint></model></sdf>`)
	f.Fuzz(func(t *testing.T, s string) { fuzzModel(t, "r.sdf", s) })
}

func FuzzMJCF(f *testing.F) {
	f.Add(`<mujoco><compiler angle="radian" eulerseq="ZYX" meshdir="."/><include file="b.xml"/><default><geom density="5"/><default class="c"><joint damping="1"/></default></default><asset><mesh name="m" file="a.obj" scale="1 2 3"/></asset>
<worldbody><geom type="plane" size="1 1 1"/><body name="a" euler="1 2 3" childclass="c"><freejoint/><geom type="mesh" mesh="m"/><frame pos="1 0 0" zaxis="1 1 0"><geom type="capsule" fromto="0 0 0 1 1 1" size=".1"/><body><joint range="0 1"/><inertial mass="1" pos="0 0 0" diaginertia="1 1 1"/><geom size="1" mass="1"/></body></frame></body></worldbody></mujoco>`)
	f.Fuzz(func(t *testing.T, s string) { fuzzModel(t, "r.xml", s) })
}

func FuzzMesh(f *testing.F) {
	f.Add(true, []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\nf 1 3 2\nf 1/1 2//2 -1\nf 2 3 4\nf 1 4 3\n"))
	f.Add(false, []byte("solid a\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid\n"))
	binaryOne := make([]byte, 134)
	binary.LittleEndian.PutUint32(binaryOne[80:], 1)
	binary.LittleEndian.PutUint32(binaryOne[96:], math.Float32bits(1))
	binary.LittleEndian.PutUint32(binaryOne[112:], math.Float32bits(1))
	f.Add(false, binaryOne)
	f.Fuzz(func(t *testing.T, wavefront bool, data []byte) {
		name := "a.stl"
		if wavefront {
			name = "a.obj"
		}
		m, err := readMesh(name, data)
		if err != nil {
			return
		}
		for _, x := range m.Tris {
			if max(x[0], x[1], x[2]) >= len(m.Points) || min(x[0], x[1], x[2]) < 0 {
				t.Fatal("a triangle names a point that is not there")
			}
		}
		if s, err := m.solid(Vec{1e-3, -1e-3, 1e-3}); err == nil && (!(s.mass > 0) || math.IsInf(s.mass, 0) || math.IsNaN(s.inertia[0][0]+s.com[0])) {
			t.Fatalf("%+v", s)
		}
	})
}

func FuzzNetlist(f *testing.F) {
	f.Add("t\nV1 1 0 DC 24\nRw 1 2 1.1\n+ tc=0.1\nLw 2 3 {L}\nX1 3 0 drv params: a=1\nQ1 a b c sub npn\n.model npn npn()\n.subckt drv a b\nR1 a b 1k\n.ends\n.control\nshell x\n.endc\n.end\n")
	f.Fuzz(func(t *testing.T, s string) {
		n, err := readNetlist(s)
		if err != nil {
			return
		}
		rep := &Report{}
		rep.addCircuit("c.cir", "m", n, func(string) bool { return false })
		for _, p := range n.parts {
			if p.value != nil && (math.IsNaN(*p.value) || math.IsInf(*p.value, 0)) {
				t.Fatalf("%+v", p)
			}
		}
	})
}

// The experiment file itself: whatever it says, a check ends with a compiled
// experiment or a reason, also when its model cannot be read.
func FuzzExperiment(f *testing.F) {
	f.Add(armExperiment)
	f.Add(`{"format":"crimson-experiment/1","model":{"file":"models/gone.urdf"},"parameters":{"a":"= b","b":"= a*2"},"materials":{"x":{"density":1}},"assume":[{"body":"upper","density":"= a"},{"joint":"elbow","friction":1}],
 "actuators":[{"name":"r","type":"rotor","body":"tip","pos":[0,0,0],"axis":[0,0,1],"thrust_coefficient":1,"torque_coefficient":1,"spin":1,"max_speed":1},{"name":"m","type":"dc-motor","joint":"elbow","gear":1,"voltage":1,"circuit":{"file":"c.cir","resistor":"R1"}}],
 "sensors":[{"name":"l","type":"lidar","body":"tip","rays":9,"fov":1,"max_range":1},{"name":"d","type":"depth","body":"tip","width":9,"height":9,"fovy":1,"max_range":1}],"simulation":{"duration":1}}`)
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 1<<15 {
			return
		}
		files := arm.with("experiments/e.json", s, "c.cir", "t\nR1 1 0 1\n")
		rep := Check(files.read, "experiments/e.json", []Override{{Name: "control.kp", Value: 2.0}})
		if (rep.Compiled == nil) != (rep.Issues.Count(Error) > 0) {
			t.Fatalf("compiled %v with %+v", rep.Compiled != nil, rep.Issues)
		}
		_, _ = Linked(files.read, "experiments/e.json")
	})
}
