package model

import (
	"math"
	"os"
	"strings"
	"testing"
)

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if !(math.Abs(got-want) <= tol) {
		t.Errorf("%s = %.12g, want %.12g within %g", what, got, want, tol)
	}
}

// sameAsMuJoCo compares masses, inertias and poses computed here with those
// of the engine.
func sameAsMuJoCo(t *testing.T, r *Robot, m mjModel, q map[string]float64) {
	t.Helper()
	poses := r.Poses(q, nil)
	for i, b := range r.Bodies {
		x, ok := m.Bodies[b.Name]
		if !ok {
			t.Errorf("MuJoCo has no body %q", b.Name)
			continue
		}
		if b.Mass != nil && b.Inertia != nil {
			near(t, b.Name+" mass", x.Mass, *b.Mass, 1e-9+1e-6**b.Mass)
			com := add(poses[i].Pos, rotate(poses[i].Quat, b.COM))
			in := turn(poses[i].Quat, *b.Inertia)
			size := in[0][0] + in[1][1] + in[2][2]
			for k := range 3 {
				near(t, b.Name+" com", x.COM[k], com[k], 1e-7)
				for l := range 3 {
					near(t, b.Name+" inertia", x.Inertia[k][l], in[k][l], 1e-5*size+1e-12)
				}
			}
		}
		rot := toMat(poses[i].Quat)
		for k := range 3 {
			near(t, b.Name+" pos", x.Pos[k], poses[i].Pos[k], 1e-9)
			for l := range 3 {
				near(t, b.Name+" rotation", x.Mat[3*k+l], rot[k][l], 1e-9)
			}
		}
	}
}

const armExperiment = `{
 "format": "crimson-experiment/1", "title": "Arm",
 "model": {"file": "models/arm.urdf", "fixed_base": true},
 "world": {"gravity": [0, 0, -9.80665], "ground": {"friction": 0.8},
  "objects": [{"name": "block", "type": "box", "size": ["4 cm", "4 cm", "4 cm"], "pos": ["0.4 m", "0 m", "2 cm"], "mass": "0.1 kg", "friction": 0.5, "color": "#d9534f"}]},
 "actuators": [
  {"name": "shoulder", "joint": "shoulder", "type": "dc-motor", "resistance": "1.1 ohm", "inductance": "0.4 mH", "torque_constant": "0.068 N*m/A",
   "gear": 100, "voltage": "24 V", "rotor_inertia": "3e-5 kg*m^2", "viscous_friction": "0.3 N*m*s/rad", "coulomb_friction": "0.2 N*m",
   "thermal": {"resistance": "4 K/W", "capacitance": "60 J/K", "ambient": "25 degC", "copper_tempco": 0.00393, "max": "120 degC"}},
  {"name": "elbow", "joint": "elbow", "type": "torque", "limit": "5 N*m"}],
 "sensors": [{"name": "enc", "type": "encoder", "joint": "elbow", "counts_per_rev": 4096}, {"name": "tip", "type": "imu", "body": "forearm", "pos": [0, 0, "10 cm"], "gyro_noise": "0.1 deg/s", "rate": "100 Hz"}],
 "control": {"type": "hold", "rate": "200 Hz", "kp": [1, "2 N*m/rad"], "target": {"elbow": "90 deg"}},
 "initial": {"joints": {"shoulder": "30 deg"}},
 "simulation": {"duration": "5 s", "timestep": "1 ms"}}`

const armURDF = `<?xml version="1.0"?>
<robot name="arm">
 <material name="red"><color rgba="1 0 0 1"/></material>
 <link name="base"><visual><geometry><cylinder radius="0.05" length="0.1"/></geometry><material name="red"/></visual><collision><geometry><cylinder radius="0.05" length="0.1"/></geometry></collision></link>
 <link name="upper">
  <inertial><origin xyz="0 0 0.15" rpy="0.1 0.2 0.3"/><mass value="1.2"/><inertia ixx="0.01" iyy="0.011" izz="0.002" ixy="0.0001" ixz="0" iyz="0.0002"/></inertial>
  <visual><origin xyz="0 0 0.15"/><geometry><box size="0.04 0.04 0.3"/></geometry></visual>
  <collision><origin xyz="0 0 0.15"/><geometry><box size="0.04 0.04 0.3"/></geometry></collision>
 </link>
 <link name="forearm">
  <inertial><origin xyz="0 0 0.1"/><mass value="0.5"/><inertia ixx="0.002" iyy="0.002" izz="0.0001" ixy="0" ixz="0" iyz="0"/></inertial>
  <collision><origin xyz="0 0 0.1" rpy="0 0.3 0"/><geometry><cylinder radius="0.02" length="0.2"/></geometry></collision>
 </link>
 <link name="tip"/>
 <joint name="shoulder" type="revolute"><origin xyz="0 0 0.05" rpy="0 0 0.5"/><parent link="base"/><child link="upper"/><axis xyz="0 1 0"/><limit lower="-2" upper="2" effort="200" velocity="6"/><dynamics damping="0.1"/></joint>
 <joint name="elbow" type="revolute"><origin xyz="0 0 0.3" rpy="0.2 0 0"/><parent link="upper"/><child link="forearm"/><axis xyz="0 1 1"/><limit lower="-2.5" upper="2.5" effort="10" velocity="6"/><dynamics damping="0.05" friction="0.01"/></joint>
 <joint name="tool" type="fixed"><origin xyz="0 0 0.2"/><parent link="forearm"/><child link="tip"/></joint>
</robot>`

var arm = fs{"experiments/e.json": armExperiment, "models/arm.urdf": armURDF}

func TestCompileURDF(t *testing.T) {
	c := compile(t, arm)
	if strings.Join(c.Joints, " ") != "shoulder elbow" || c.ControlHz != 200 || c.Simulation.Duration != 5 {
		t.Errorf("%+v", c)
	}
	a := c.Actuators[0]
	if a.Inductance != 0.4e-3 || a.Thermal.Ambient != 25 || a.Thermal.ReferenceTemp != 20 || a.Efficiency != 1 || a.Gear != 100 {
		t.Errorf("%+v %+v", a, a.Thermal)
	}
	target := c.Control["target"].(map[string]any)["elbow"].(float64)
	near(t, "control target", target, math.Pi/2, 1e-12)
	if c.Control["rate"] != 200.0 || c.Control["kp"].([]any)[1] != 2.0 || c.Control["type"] != "hold" {
		t.Errorf("control %v", c.Control)
	}
	near(t, "gyro noise", c.Sensors[1].GyroNoise, 0.1*math.Pi/180, 1e-15)
	rep := Check(arm.read, "experiments/e.json", nil)
	q := map[string]float64{"shoulder": math.Pi / 6, "elbow": -0.7}
	m := inMuJoCo(t, arm, c, q)
	sameAsMuJoCo(t, rep.Robot, m, q)
	s := m.Joints["shoulder"]
	near(t, "armature", s.Armature, 0.3, 1e-12)
	near(t, "damping", s.Damping, 0.4, 1e-12)
	near(t, "friction", s.Friction, 0.2, 1e-12)
	near(t, "block mass", m.Bodies["block"].Mass, 0.1, 1e-12)
	near(t, "block inertia", m.Bodies["block"].Inertia[0][0], 0.1*(2*0.04*0.04)/12, 1e-12)
	if s.Limited != 1 || s.Range != [2]float64{-2, 2} || m.NV != 8 || !m.Finite || m.Gravity[2] != -9.80665 {
		t.Errorf("%+v", m)
	}
	for _, p := range m.Pairs {
		if p[0] != "block" && p[1] != "block" {
			t.Errorf("unexpected contact %v", p)
		}
	}
	if m.Sites["sensor:tip"] != (Vec{0, 0, 0.1}) {
		t.Errorf("sites %v", m.Sites)
	}
	if os.Getenv("SHOW") != "" {
		t.Log(c.MJCF, strings.Join(c.Assumptions, "\n"), strings.Join(c.Warnings, "\n"))
	}
}
