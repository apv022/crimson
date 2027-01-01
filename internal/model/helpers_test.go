package model

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fs is a project held in memory.
type fs map[string]string

func (f fs) read(p string) ([]byte, error) {
	s, ok := f[p]
	if !ok {
		return nil, fmt.Errorf("%s: %w", p, os.ErrNotExist)
	}
	return []byte(s), nil
}

func (f fs) with(kv ...string) fs {
	out := fs{}
	for k, v := range f {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

func compile(t *testing.T, f fs, over ...Override) *Compiled {
	t.Helper()
	c, err := Compile(f.read, "experiments/e.json", over)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// wantIssue requires a finding whose place and message contain the texts.
func wantIssue(t *testing.T, list Issues, severity, where, message string) {
	t.Helper()
	for _, i := range list {
		if i.Severity == severity && strings.Contains(i.Where, where) && strings.Contains(i.Message, message) {
			return
		}
	}
	var b strings.Builder
	for _, i := range list {
		fmt.Fprintf(&b, "\n  %s %s: %s", i.Severity, i.Where, i.Message)
	}
	t.Errorf("no %s at %q about %q in:%s", severity, where, message, b.String())
}

// mujocoPython finds a Python that has mujoco, or skips the test.
func mujocoPython(t *testing.T) string {
	t.Helper()
	for _, p := range []string{os.Getenv("CRIMSON_MUJOCO_PYTHON"), "/opt/crimson-modules/robotics/bin/python3", "python3"} {
		if p != "" && exec.Command(p, "-c", "import mujoco").Run() == nil {
			return p
		}
	}
	t.Skip("no Python with mujoco")
	return ""
}

const probe = `
import json, sys, mujoco, numpy as np
m = mujoco.MjModel.from_xml_path(sys.argv[1])
d = mujoco.MjData(m)
q = json.loads(sys.argv[2])
for k, v in q.items():
    d.qpos[m.joint(k).qposadr[0]] = v
mujoco.mj_forward(m, d)
L = lambda a: np.asarray(a).tolist()
B = {m.body(i).name: {"mass": float(m.body_mass[i]), "pos": L(d.xpos[i]), "mat": L(d.xmat[i]), "com": L(d.xipos[i]),
     "inertia": L(d.ximat[i].reshape(3,3) @ np.diag(m.body_inertia[i]) @ d.ximat[i].reshape(3,3).T)} for i in range(m.nbody)}
J = {m.joint(i).name: {"damping": float(m.dof_damping[m.jnt_dofadr[i]]), "friction": float(m.dof_frictionloss[m.jnt_dofadr[i]]),
     "armature": float(m.dof_armature[m.jnt_dofadr[i]]), "range": L(m.jnt_range[i]), "limited": int(m.jnt_limited[i]), "type": int(m.jnt_type[i])} for i in range(m.njnt)}
pairs = sorted({tuple(sorted((m.body(m.geom_bodyid[c.geom1]).name, m.body(m.geom_bodyid[c.geom2]).name))) for c in d.contact})
sliding = {"|".join(sorted((m.body(m.geom_bodyid[c.geom1]).name, m.body(m.geom_bodyid[c.geom2]).name))): float(c.friction[0]) for c in d.contact}
steps = 200
for _ in range(steps):
    mujoco.mj_step(m, d)
S = {m.site(i).name: L(m.site_pos[i]) for i in range(m.nsite)}
print(json.dumps({"bodies": B, "joints": J, "sites": S, "pairs": pairs, "nv": m.nv, "gravity": L(m.opt.gravity), "dt": m.opt.timestep, "nkey": m.nkey, "sliding": sliding, "nu": m.nu,
  "finite": bool(np.isfinite(d.qpos).all()), "friction": {m.geom(i).name: float(m.geom_friction[i][0]) for i in range(m.ngeom)}}))
`

type mjBody struct {
	Mass    float64
	Pos     Vec
	Mat     [9]float64
	COM     Vec
	Inertia Mat
}

type mjJoint struct {
	Damping, Friction, Armature float64
	Range                       [2]float64
	Limited, Type               int
}

type mjModel struct {
	Bodies   map[string]mjBody
	Joints   map[string]mjJoint
	Sites    map[string]Vec
	Friction map[string]float64
	Pairs    [][2]string
	Sliding  map[string]float64 // friction of a contact, by its two bodies
	NV       int                `json:"nv"`
	NU       int                `json:"nu"`
	NKey     int                `json:"nkey"`
	Gravity  Vec
	Dt       float64
	Finite   bool
	Mass     float64
}

// inMuJoCo loads a compiled model in the real engine from a folder with the
// project's files, as the runtime does, and steps it.
func inMuJoCo(t *testing.T, f fs, c *Compiled, q map[string]float64) mjModel {
	t.Helper()
	py := mujocoPython(t)
	dir := t.TempDir()
	for _, name := range c.Files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f[name]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "model.compiled.xml")
	if err := os.WriteFile(file, []byte(c.MJCF), 0o644); err != nil {
		t.Fatal(err)
	}
	if q == nil {
		q = map[string]float64{}
	}
	qs, _ := json.Marshal(q)
	cmd := exec.Command(py, "-c", probe, file, string(qs))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("MuJoCo refuses the model: %v\n%s\n%s", err, stderr.String(), clip(c.MJCF, 6000))
	}
	var m mjModel
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if strings.Count(s, old) != 1 {
		t.Fatalf("%q is not there once", old)
	}
	return strings.Replace(s, old, new, 1)
}
