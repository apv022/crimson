package model

import (
	"fmt"
	"strings"
	"testing"
)

func airProject(air string) fs {
	return fs{
		"models/b.urdf": `<robot name="b"><link name="ball"><inertial><mass value="1"/><inertia ixx="0.01" iyy="0.01" izz="0.01" ixy="0" ixz="0" iyz="0"/></inertial></link></robot>`,
		"models/b.xml":  `<mujoco><option density="1.2"/><worldbody><body name="ball"><freejoint/><inertial pos="0 0 0" mass="1" diaginertia="0.01 0.01 0.01"/></body></worldbody></mujoco>`,
		"experiments/e.json": fmt.Sprintf(`{"format": "crimson-experiment/1", "model": {"file": "models/b.urdf"}, "world": {"gravity": [0, 0, -9.80665], "air": %s,
			"objects": [{"name": "crate", "type": "box", "size": [1, 1, 1], "pos": [3, 0, 0], "mass": "2 kg"}, {"name": "post", "type": "box", "size": [1, 1, 1], "pos": [6, 0, 0], "fixed": true}]},
			"control": {"type": "none"}, "simulation": {"duration": "1 s"}}`, air),
	}
}

func TestAir(t *testing.T) {
	c := compile(t, airProject(`{"density": "1.2 g/L", "wind": ["36 km/h", 0, 0], "from": "500 ms", "drag": [{"body": "ball", "coefficient": 0.5, "area": "20 cm^2"}, {"body": "crate", "coefficient": 1, "area": 1}]}`),
		Override{Name: "world.air.drag.ball.coefficient", Value: 0.4})
	a := c.Air
	if a == nil || len(a.Drag) != 2 {
		t.Fatalf("air %+v", a)
	}
	near(t, "density", a.Density, 1.2, 1e-12)
	near(t, "wind", a.Wind[0], 10, 1e-12)
	near(t, "start", a.From, 0.5, 1e-15)
	near(t, "area", a.Drag[0].Area, 2e-3, 1e-15)
	near(t, "overridden coefficient", a.Drag[0].Coefficient, 0.4, 1e-15)
	if s := strings.Join(c.Assumptions, "\n"); !strings.Contains(s, `Air drag on "ball"`) || !strings.Contains(s, `Air drag on "crate"`) {
		t.Errorf("the drag model is not among the assumptions: %s", s)
	}
}

func TestAirRefusals(t *testing.T) {
	const drag = `"drag": [{"body": "ball", "coefficient": 1, "area": 1}]`
	for _, x := range []struct{ air, where, message string }{
		{`{` + drag + `}`, "world.air.density", "is required"},
		{`{"density": 1.2, "wind": [1, 0, 0]}`, "world.air.drag", "is required"},
		{`{"density": 1.2, "from": "1 s", ` + drag + `}`, "world.air.wind", "is required"},
		{`{"density": 1.2, "wind": [1, 0, 0], "from": "2 s", "until": "1 s", ` + drag + `}`, "world.air.until", "after from"},
		{`{"density": 1.2, "drag": [{"body": "post", "coefficient": 1, "area": 1}]}`, "world.air.drag", "cannot move"},
		{`{"density": 1.2, "drag": [{"body": "bird", "coefficient": 1, "area": 1}]}`, "world.air.drag", "no body"},
		{`{"density": 1.2, "drag": [{"body": "ball", "coefficient": 1}]}`, "world.air.drag", "is required"},
		{`{"density": 1.2, "gust": 1, ` + drag + `}`, "world.air.gust", "unknown field"},
	} {
		r := Check(airProject(x.air).read, "experiments/e.json", nil)
		wantIssue(t, r.Issues, Error, x.where, x.message)
	}
	// MuJoCo's own air and this one would act twice.
	f := airProject(`{"density": 1.2, ` + drag + `}`)
	f["experiments/e.json"] = strings.Replace(f["experiments/e.json"], "b.urdf", "b.xml", 1)
	wantIssue(t, Check(f.read, "experiments/e.json", nil).Issues, Error, "world.air", "air of its own")
	if c := compile(t, airProject(`null`)); c.Air != nil {
		t.Errorf("air from nothing: %+v", c.Air)
	}
}
