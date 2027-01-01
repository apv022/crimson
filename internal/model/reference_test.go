package model

// The readers against MuJoCo, which reads MJCF and URDF itself. Each file is
// loaded by both, put in the same pose, and masses, centres of mass, inertias
// in world axes and body poses are compared.

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const batch = `
import json, sys, mujoco, numpy as np
L = lambda a: np.asarray(a).tolist()
out = []
for line in sys.stdin:
    job = json.loads(line)
    m = mujoco.MjModel.from_xml_path(job["file"])
    d = mujoco.MjData(m)
    for k, v in (job["q"] or {}).items():
        d.qpos[m.joint(k).qposadr[0]] = v
    mujoco.mj_forward(m, d)
    B = {m.body(i).name: {"mass": float(m.body_mass[i]), "pos": L(d.xpos[i]), "mat": L(d.xmat[i]), "com": L(d.xipos[i]),
         "inertia": L(d.ximat[i].reshape(3,3) @ np.diag(m.body_inertia[i]) @ d.ximat[i].reshape(3,3).T)} for i in range(m.nbody)}
    J = {m.joint(i).name: {"range": L(m.jnt_range[i]), "limited": int(m.jnt_limited[i]), "type": int(m.jnt_type[i]), "damping": float(m.dof_damping[m.jnt_dofadr[i]])} for i in range(m.njnt)}
    out.append({"bodies": B, "joints": J, "nv": m.nv, "mass": float(m.body_mass[1:].sum())})
print(json.dumps(out))
`

type refJob struct {
	File string             `json:"file"`
	Q    map[string]float64 `json:"q"`
}

func inMuJoCoItself(t *testing.T, list []refJob) []mjModel {
	t.Helper()
	cmd := exec.Command(mujocoPython(t), "-c", batch)
	var in, stderr strings.Builder
	for _, j := range list {
		b, _ := json.Marshal(j)
		in.Write(append(b, '\n'))
	}
	cmd.Stdin, cmd.Stderr = strings.NewReader(in.String()), &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("MuJoCo: %v\n%s", err, stderr.String())
	}
	var m []mjModel
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// prism is the L-shaped prism of height 1 over (0,0) (2,0) (2,1) (1,1) (1,2)
// (0,2): volume 3, and not convex.
func prism() *Mesh {
	plan := [][2]float64{{0, 0}, {2, 0}, {2, 1}, {1, 1}, {1, 2}, {0, 2}}
	m := &Mesh{}
	for _, z := range []float64{0, 1} {
		for _, p := range plan {
			m.Points = append(m.Points, Vec{p[0], p[1], z})
		}
	}
	for _, t := range [][3]int{{0, 1, 2}, {0, 2, 3}, {0, 3, 4}, {0, 4, 5}} {
		m.Tris = append(m.Tris, [3]int{t[2], t[1], t[0]}, [3]int{t[0] + 6, t[1] + 6, t[2] + 6})
	}
	for i := range 6 {
		j := (i + 1) % 6
		m.Tris = append(m.Tris, [3]int{i, j, j + 6}, [3]int{i, j + 6, i + 6})
	}
	return m
}

func obj(m *Mesh) string {
	var b strings.Builder
	for _, p := range m.Points {
		fmt.Fprintf(&b, "v %g %g %g\n", p[0], p[1], p[2])
	}
	for _, t := range m.Tris {
		fmt.Fprintf(&b, "f %d %d %d\n", t[0]+1, t[1]+1, t[2]+1)
	}
	return b.String()
}

// randomMJCF writes a chain of bodies that uses every way MJCF has to say the
// same thing.
func randomMJCF(r *rand.Rand) (string, map[string]float64) {
	u := func(s float64) float64 { return math.Round((2*r.Float64()-1)*s*1e4) / 1e4 }
	p := func(s float64) float64 { return math.Round((0.2+r.Float64())*s*1e4) / 1e4 }
	vec := func(s float64) string { return nums(u(s), u(s), u(s)) }
	deg := r.Intn(2) == 0
	ang := func() float64 {
		if deg {
			return u(170)
		}
		return u(3)
	}
	seq := []string{"", "xyz", "ZYX", "XyZ", "zxz", "yZx"}[r.Intn(6)]
	turn := func() string {
		switch r.Intn(7) {
		case 0:
			return fmt.Sprintf(` quat="%s"`, nums(u(1), u(1), u(1), 0.3+u(0.2)))
		case 1:
			return fmt.Sprintf(` axisangle="%s %s"`, vec(1), num(ang()))
		case 2:
			return fmt.Sprintf(` euler="%s"`, nums(ang(), ang(), ang()))
		case 3:
			return fmt.Sprintf(` xyaxes="1 %s %s %s 1 %s"`, num(u(0.5)), num(u(0.5)), num(u(0.5)), num(u(0.5)))
		case 4:
			return fmt.Sprintf(` zaxis="%s"`, vec(1))
		}
		return ""
	}
	n := 0
	joints := map[string]string{}
	geom := func() string {
		mass := []string{fmt.Sprintf(`mass="%g"`, p(1)), fmt.Sprintf(`density="%g"`, p(2000)), `class="steel"`, ``}[r.Intn(4)]
		var shape string
		switch r.Intn(8) {
		case 0:
			shape = fmt.Sprintf(`type="box" size="%g %g %g"`, p(.1), p(.1), p(.1))
		case 1:
			shape = fmt.Sprintf(`size="%g"`, p(.1))
		case 2:
			shape = fmt.Sprintf(`type="capsule" size="%g %g"`, p(.1), p(.1))
		case 3:
			shape = fmt.Sprintf(`type="cylinder" size="%g %g"`, p(.1), p(.1))
		case 4:
			shape = fmt.Sprintf(`type="ellipsoid" size="%g %g %g"`, p(.1), p(.1), p(.1))
		case 5:
			return fmt.Sprintf(`<geom type="capsule" size="%g" fromto="%s %s" %s/>`, p(.05), vec(.3), vec(.3), mass)
		case 6:
			return fmt.Sprintf(`<geom type="cylinder" size="%g" fromto="%s %s" %s/>`, p(.05), vec(.3), vec(.3), mass)
		case 7:
			shape = `type="mesh" mesh="ell"`
		}
		return fmt.Sprintf(`<geom %s pos="%s"%s %s/>`, shape, vec(.3), turn(), mass)
	}
	var body func(depth int) string
	body = func(depth int) string {
		n++
		name := fmt.Sprintf("b%d", n)
		var b strings.Builder
		fmt.Fprintf(&b, `<body name="%s" pos="%s"%s>`, name, vec(.5), turn())
		for k := range r.Intn(3) {
			j := fmt.Sprintf("%s_j%d", name, k)
			kind := []string{"hinge", "slide"}[r.Intn(2)]
			joints[j] = kind
			ref := ""
			if r.Intn(3) == 0 {
				ref = fmt.Sprintf(` ref="%g"`, u(0.5))
			}
			rng := ""
			if r.Intn(2) == 0 {
				rng = fmt.Sprintf(` range="%g %g"`, -p(2), p(2))
			}
			fmt.Fprintf(&b, `<joint name="%s" type="%s" axis="%s" pos="%s"%s%s/>`, j, kind, vec(1), vec(.2), ref, rng)
		}
		if r.Intn(3) == 0 {
			if r.Intn(2) == 0 {
				fmt.Fprintf(&b, `<inertial mass="%g" pos="%s"%s diaginertia="0.03 0.02 0.04"/>`, p(3), vec(.1), turn())
			} else {
				fmt.Fprintf(&b, `<inertial mass="%g" pos="%s" fullinertia="0.03 0.02 0.04 0.001 -0.002 0.003"/>`, p(3), vec(.1))
			}
		}
		for range 1 + r.Intn(3) {
			b.WriteString(geom())
		}
		if r.Intn(2) == 0 {
			fmt.Fprintf(&b, `<frame pos="%s"%s>%s`, vec(.2), turn(), geom())
			if depth < 3 {
				b.WriteString(body(depth + 1))
			}
			b.WriteString(`</frame>`)
		} else if depth < 3 {
			b.WriteString(body(depth + 1))
		}
		b.WriteString(`</body>`)
		return b.String()
	}
	compiler := ""
	if deg {
		if r.Intn(2) == 0 {
			compiler = ` angle="degree"`
		}
	} else {
		compiler = ` angle="radian"`
	}
	if seq != "" {
		compiler += ` eulerseq="` + seq + `"`
	}
	// The class steel nests in main, which gives the geoms without one a density.
	x := `<mujoco><compiler` + compiler + `/><default><geom density="500"/><default class="steel"><geom density="7850" rgba="1 0 0 1"/></default></default>` +
		`<asset><mesh name="ell" file="ell.obj" scale="0.05 -0.04 0.06"/></asset><worldbody>` + body(0) + body(0) + `</worldbody></mujoco>`
	q := map[string]float64{}
	for j := range joints {
		q[j] = u(1.5)
	}
	return x, q
}

func TestMJCFAsMuJoCoReadsIt(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	files := fs{"ell.obj": obj(prism())}
	write("ell.obj", files["ell.obj"])
	rnd := rand.New(rand.NewSource(7))
	var list []refJob
	var robots []*Robot
	for i := range 60 {
		x, q := randomMJCF(rnd)
		name := fmt.Sprintf("m%d.xml", i)
		r, err := Inspect(files.with(name, x).read, name)
		if err != nil {
			t.Fatal(err)
		}
		if r.Issues.Count(Error) > 0 {
			t.Fatalf("model %d: %+v\n%s", i, r.Issues, x)
		}
		list, robots = append(list, refJob{write(name, x), q}), append(robots, r)
	}
	bodies := 0
	for i, m := range inMuJoCoItself(t, list) {
		sameAsMuJoCo(t, robots[i], m, list[i].Q)
		near(t, "total mass", robots[i].TotalMass(), m.Mass, 1e-9*m.Mass)
		for _, j := range robots[i].Movable() {
			x := m.Joints[j.Name]
			if (x.Limited == 1) != (j.Range != nil) {
				t.Errorf("model %d: joint %s limited %d, read as %v", i, j.Name, x.Limited, j.Range)
			} else if j.Range != nil {
				near(t, j.Name+" lower", j.Range[0], x.Range[0], 1e-12)
				near(t, j.Name+" upper", j.Range[1], x.Range[1], 1e-12)
			}
		}
		if t.Failed() {
			t.Fatalf("model %d, q %v:\n%s", i, list[i].Q, readFile(t, list[i].File))
		}
		bodies += len(robots[i].Bodies)
	}
	t.Logf("%d models with %d bodies agree", len(robots), bodies)
}

func readFile(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// randomURDF uses what URDF has: rotated origins, rotated inertial frames, and
// fixed, revolute and prismatic joints.
func randomURDF(r *rand.Rand) (string, map[string]float64) {
	u := func(s float64) float64 { return math.Round((2*r.Float64()-1)*s*1e4) / 1e4 }
	origin := func(s float64) string {
		return fmt.Sprintf(`<origin xyz="%s" rpy="%s"/>`, nums(u(s), u(s), u(s)), nums(u(3), u(1.5), u(3)))
	}
	var b strings.Builder
	b.WriteString(`<robot name="r"><mujoco><compiler fusestatic="false" balanceinertia="false" discardvisual="false"/></mujoco><link name="l0"/>`)
	q := map[string]float64{}
	for i := 1; i < 8; i++ {
		fmt.Fprintf(&b, `<link name="l%d"><inertial>%s<mass value="%g"/><inertia ixx="0.03" iyy="0.02" izz="0.04" ixy="%g" ixz="%g" iyz="%g"/></inertial>`, i, origin(.2), 0.5+r.Float64(), u(.003), u(.003), u(.003))
		fmt.Fprintf(&b, `<visual>%s<geometry><box size="0.1 0.2 0.3"/></geometry></visual></link>`, origin(.2))
		kind := []string{"revolute", "prismatic", "fixed", "continuous"}[r.Intn(4)]
		fmt.Fprintf(&b, `<joint name="j%d" type="%s">%s<parent link="l%d"/><child link="l%d"/><axis xyz="%s"/>`, i, kind, origin(.4), r.Intn(i), i, nums(u(1), u(1), 0.3))
		if kind != "fixed" {
			b.WriteString(`<limit lower="-2" upper="2" effort="1" velocity="1"/>`)
			q[fmt.Sprintf("j%d", i)] = u(1.9)
		}
		b.WriteString(`</joint>`)
	}
	return b.String() + `</robot>`, q
}

func TestURDFAsMuJoCoReadsIt(t *testing.T) {
	dir := t.TempDir()
	rnd := rand.New(rand.NewSource(11))
	var list []refJob
	var robots []*Robot
	for i := range 30 {
		x, q := randomURDF(rnd)
		name := fmt.Sprintf("m%d.urdf", i)
		r, err := Inspect(fs{name: x}.read, name)
		if err != nil {
			t.Fatal(err)
		}
		if r.Issues.Count(Error) > 0 {
			t.Fatalf("model %d: %+v\n%s", i, r.Issues, x)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(x), 0o644); err != nil {
			t.Fatal(err)
		}
		// MuJoCo turns the root link into the world.
		r.Bodies[0].Name = "world"
		list, robots = append(list, refJob{p, q}), append(robots, r)
	}
	for i, m := range inMuJoCoItself(t, list) {
		sameAsMuJoCo(t, robots[i], m, list[i].Q)
		if t.Failed() {
			t.Fatalf("model %d, q %v:\n%s", i, list[i].Q, readFile(t, list[i].File))
		}
	}
}
