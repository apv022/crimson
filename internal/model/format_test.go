package model

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const formatURDF = `<robot name="r"><link name="base"/>` +
	`<link name="arm"><inertial><mass value="1"/><inertia ixx="0.01" iyy="0.01" izz="0.01" ixy="0" ixz="0" iyz="0"/></inertial></link>` +
	`<link name="sled"><inertial><mass value="1"/><inertia ixx="0.01" iyy="0.01" izz="0.01" ixy="0" ixz="0" iyz="0"/></inertial></link>` +
	`<link name="bare"><collision><geometry><box size="0.1 0.1 0.1"/></geometry></collision></link>` +
	`<joint name="hinge" type="revolute"><parent link="base"/><child link="arm"/><axis xyz="0 0 1"/><limit lower="-1" upper="1" effort="0" velocity="0"/></joint>` +
	`<joint name="slide" type="prismatic"><parent link="base"/><child link="sled"/><axis xyz="0 0 1"/><limit lower="-1" upper="1" effort="0" velocity="0"/></joint>` +
	`<link name="arm2"><inertial><mass value="1"/><inertia ixx="0.01" iyy="0.01" izz="0.01" ixy="0" ixz="0" iyz="0"/></inertial></link>` +
	`<joint name="hinge2" type="revolute"><parent link="base"/><child link="arm2"/><axis xyz="0 0 1"/><limit lower="-1" upper="1" effort="0" velocity="0"/></joint>` +
	`<joint name="weld" type="fixed"><parent link="arm"/><child link="bare"/></joint></robot>`

// The samples are complete experiments of which one object, at a path, is
// varied. Each must compile as it is.
type jobj = map[string]any

func sampleExperiment() jobj {
	return jobj{
		"format": Format,
		"model":  jobj{"file": "m.urdf", "fixed_base": true},
		"world": jobj{"gravity": []any{0.0, 0.0, -9.8}, "ground": jobj{"friction": 0.5},
			"objects": []any{
				jobj{"name": "box", "type": "box", "size": []any{0.1, 0.1, 0.1}, "pos": []any{0.0, 0.0, 1.0}, "mass": 1.0},
				jobj{"name": "sphere", "type": "sphere", "radius": 0.1, "pos": []any{1.0, 0.0, 1.0}, "mass": 1.0},
				jobj{"name": "cylinder", "type": "cylinder", "radius": 0.1, "length": 0.1, "pos": []any{2.0, 0.0, 1.0}, "mass": 1.0},
				jobj{"name": "capsule", "type": "capsule", "radius": 0.1, "length": 0.1, "pos": []any{3.0, 0.0, 1.0}, "mass": 1.0}},
			"air": jobj{"density": 1.2, "drag": []any{jobj{"body": "box", "coefficient": 1.0, "area": 0.01}}, "wind": []any{1.0, 0.0, 0.0}}},
		"materials": jobj{"steel": jobj{"density": 7800.0, "source": "x"}},
		"assume": []any{jobj{"body": "bare", "mass": 1.0, "inertia": []any{0.01, 0.01, 0.01}, "reason": "x"},
			jobj{"joint": "hinge", "damping": 0.1, "reason": "x"}},
		"actuators": []any{
			jobj{"name": "dc-motor", "type": "dc-motor", "joint": "hinge", "gear": 1.0, "voltage": 12.0, "torque_constant": 0.1, "resistance": 1.0,
				"circuit": jobj{"file": "c.cir", "resistor": "Rw"}, "thermal": jobj{"resistance": 1.0, "capacitance": 1.0, "ambient": 20.0}},
			jobj{"name": "torque", "type": "torque", "joint": "hinge2", "limit": 1.0},
			jobj{"name": "rotor", "type": "rotor", "body": "sphere", "pos": []any{0.0, 0.0, 0.0}, "axis": []any{0.0, 0.0, 1.0}, "thrust_coefficient": 1e-5, "torque_coefficient": 1e-7, "spin": 1.0, "max_speed": 100.0}},
		"sensors": []any{
			jobj{"name": "encoder", "type": "encoder", "joint": "hinge"}, jobj{"name": "imu", "type": "imu", "body": "box"},
			jobj{"name": "lidar", "type": "lidar", "body": "box", "rays": 10.0, "fov": 1.0, "max_range": 1.0},
			jobj{"name": "depth", "type": "depth", "body": "box", "width": 10.0, "height": 10.0, "fovy": 1.0, "max_range": 1.0},
			jobj{"name": "gps", "type": "gps", "body": "box"}, jobj{"name": "barometer", "type": "barometer", "body": "box"},
			jobj{"name": "force-torque", "type": "force-torque", "body": "arm"}},
		"control":    jobj{"type": "none"},
		"initial":    jobj{"joints": jobj{"hinge": 0.1}, "bodies": jobj{"box": jobj{"pos": []any{0.0, 0.0, 2.0}}}},
		"simulation": jobj{"duration": 1.0, "timestep": 0.001, "integrator": "RK4"},
	}
}

func reportOf(t *testing.T, e any) *Report {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	f := fs{"experiments/e.json": string(b), "m.urdf": formatURDF, "c.cir": "motor\nRw 1 0 1\n.end\n"}
	return Check(f.read, "experiments/e.json", nil)
}

// place is an object of the sample: where the compiler reports it, and how to
// reach it.
type place struct {
	at  string
	get func(e jobj) jobj
}

func (p place) in(name string) place {
	return place{joinPath(p.at, name), func(e jobj) jobj { return p.get(e)[name].(jobj) }}
}

func (p place) item(list, name string) place {
	return place{joinPath(p.at, list) + "[" + name + "]", func(e jobj) jobj {
		for _, x := range p.get(e)[list].([]any) {
			for _, k := range itemKeys {
				if x.(jobj)[k] == name {
					return x.(jobj)
				}
			}
		}
		panic("no " + list + " " + name)
	}}
}

// expected begins the message about a wrong unit.
func expected(unit string) string {
	if unit == "" {
		return "plain number"
	}
	return "expected " + unit + " "
}

var knownFields = regexp.MustCompile(`^known fields: (.*)$`)

func issuesAt(r *Report, where string) (out []Issue) {
	for _, i := range r.Issues {
		if i.Where == where {
			out = append(out, i)
		}
	}
	return
}

func said(list []Issue, text string) bool {
	return slices.ContainsFunc(list, func(i Issue) bool { return i.Severity == Error && strings.Contains(i.Message, text) })
}

// The table of fields in format.go is what agents and editors are shown. Here
// the compiler itself is asked about each object: which fields it knows, which
// it misses, and for each field the unit, the sign, the limit and the choices.
func TestFormatTableIsWhatTheCompilerReads(t *testing.T) {
	if r := reportOf(t, sampleExperiment()); r.Issues.Count(Error) > 0 {
		t.Fatalf("the sample has errors: %+v", r.Issues)
	}
	checked := 0
	var visit func(p place, s *shape)
	visitFields := func(p place, fields []field, by, name string) {
		// Which fields it knows.
		e := sampleExperiment()
		p.get(e)["zz"] = 1.0
		var known []string
		for _, i := range issuesAt(reportOf(t, e), joinPath(p.at, "zz")) {
			if m := knownFields.FindStringSubmatch(i.Fix); m != nil {
				known = strings.Split(m[1], ", ")
			}
		}
		var mine []string
		for _, f := range fields {
			mine = append(mine, f.name)
		}
		if by != "" {
			mine = append(mine, by)
		}
		if p.at != "" && strings.HasPrefix(p.at, "assume[") { // it asks for both before it knows which
			known = slices.DeleteFunc(known, func(k string) bool { return (k == "body" || k == "joint") && k != name })
		}
		slices.Sort(mine)
		if !slices.Equal(mine, known) {
			t.Errorf("%s (%s): the compiler knows %v, format.go has %v", p.at, name, known, mine)
		}
		for _, f := range fields {
			checked++
			where := joinPath(p.at, f.name)
			with := func(v any) *Report {
				e := sampleExperiment()
				if v == nil {
					delete(p.get(e), f.name)
				} else {
					p.get(e)[f.name] = v
				}
				return reportOf(t, e)
			}
			// Without it. A name is the label of the object, so its place
			// changes; any finding about the field will do.
			missed := false
			bare := sampleExperiment()
			o := p.get(bare)
			for _, k := range slices.Collect(maps.Keys(o)) {
				if k != by && k != "name" && k != name {
					delete(o, k)
				}
			}
			if f.name == "name" || f.name == name {
				bare = sampleExperiment()
				delete(p.get(bare), f.name)
			}
			for _, i := range append(with(nil).Issues, reportOf(t, bare).Issues...) {
				if i.Severity == Error && (strings.HasSuffix(i.Where, "."+f.name) || i.Where == f.name || strings.HasSuffix(i.Where, "]") && f.name == name) &&
					(strings.Contains(i.Message, "required") || strings.Contains(i.Message, "needs its") || strings.Contains(i.Message, "expected \"crimson-") || strings.Contains(i.Message, "name either")) {
					missed = true
				}
			}
			if missed != f.need && f.kind != kObject {
				t.Errorf("%s: required by the compiler: %v, by format.go: %v", where, missed, f.need)
			}
			fails := func(v any, want string) {
				t.Helper()
				r := with(v)
				if got := issuesAt(r, where); !said(got, want) {
					t.Errorf("%s = %v: want an error about %q, got %+v", where, v, want, got)
				}
			}
			switch f.kind {
			case kText:
				// Without a name, the place of a list item has its number.
				if !slices.ContainsFunc(with(5.0).Issues, func(i Issue) bool {
					return strings.HasSuffix(joinPath("", i.Where), f.name) && i.Message == "expected text"
				}) {
					t.Errorf("%s: the compiler takes a number for a text", where)
				}
			case kFlag:
				fails("yes", "expected true or false")
			case kChoice:
				if len(f.options) > 1 {
					fails("zz", "is not one of "+strings.Join(f.options, ", "))
				}
			case kNumber, kQty:
				fails("1 cd", expected(f.unit))
				bad := 0.0
				if f.sign == notNegative {
					bad = -1
				}
				if got := issuesAt(with(bad), where); f.sign != anySign && !said(got, map[int]string{positive: "greater than zero", notNegative: "cannot be negative"}[f.sign]) &&
					!said(got, fmt.Sprintf("must be a whole number from %d", map[int]int{positive: 1, notNegative: 0}[f.sign])) {
					t.Errorf("%s = %v: want a refusal, got %+v", where, bad, got)
				} else if f.sign == anySign && f.name != "spin" && said(issuesAt(with(-1.0), where), "than zero") {
					t.Errorf("%s: the compiler refuses a negative value", where)
				}
				// The limit itself passes, and a bit more does not.
				if f.max != 0 {
					over := any(f.max * 1.001)
					if f.max > 100 {
						over = f.max + 1
					}
					if got := issuesAt(with(over), where); len(got) == 0 {
						t.Errorf("%s = %v is above the limit of format.go, and the compiler takes it", where, over)
					}
					if got := issuesAt(with(f.max*0.999), where); said(got, "above") || said(got, "must be a whole number from") && f.max < 2 {
						t.Errorf("%s: below the limit of format.go, and the compiler says %+v", where, got)
					}
				}
				if f.also != "" && f.unit != "" && p.at != "" {
					unit, _, _ := strings.Cut(f.also, " ")
					e := sampleExperiment()
					o := p.get(e)
					o["joint"] = "slide"
					o[f.name] = "1 cd"
					e["actuators"] = []any{}
					if strings.HasPrefix(p.at, "actuators") {
						e["actuators"] = []any{o}
					}
					at := strings.Replace(where, "[hinge]", "[slide]", 1)
					if got := issuesAt(reportOf(t, e), at); !said(got, expected(unit)) {
						t.Errorf("%s on a slide: want %s, got %+v", at, unit, got)
					}
				}
			case kVec:
				fails([]any{1.0}, fmt.Sprintf("expected a list of %d values", f.count))
				bad := make([]any, f.count)
				for i := range bad {
					bad[i] = "1 cd"
				}
				want := expected(f.unit)
				if got := issuesAt(with(bad), where+"[0]"); !said(got, want) {
					t.Errorf("%s: want %s, got %+v", where, want, got)
				}
			case kObject:
				fails("x", "expected an object")
				if f.of != nil {
					visit(p.in(f.name), f.of)
				}
			case kList:
				fails("x", "expected a list")
			}
		}
	}
	visit = func(p place, s *shape) {
		visitFields(p, s.fields, "", "")
		for _, f := range s.fields {
			if f.kind == kList && f.of.variants != nil {
				for _, v := range f.of.variants {
					name := v.name
					switch name {
					case "body":
						name = "bare"
					case "joint":
						name = "hinge"
					}
					q := p.item(f.name, name)
					by := f.of.by
					visitFields(q, v.fields, by, map[bool]string{true: v.name, false: ""}[by == ""])
					for _, x := range v.fields {
						if x.kind == kObject && x.of != nil {
							visitFields(q.in(x.name), x.of.fields, "", "")
						}
					}
				}
				// An unknown variant names the known ones.
				if f.of.by != "" {
					e := sampleExperiment()
					q := p.item(f.name, f.of.variants[0].name)
					q.get(e)[f.of.by] = "zz"
					var names []string
					for _, v := range f.of.variants {
						names = append(names, v.name)
					}
					if got := issuesAt(reportOf(t, e), joinPath(q.at, f.of.by)); !said(got, strings.Join(names, ", ")) {
						t.Errorf("%s: the types are %v, the compiler says %+v", q.at, names, got)
					}
				}
			} else if f.kind == kList {
				visitFields(p.item(f.name, "box"), f.of.fields, "", "")
			}
		}
	}
	root := place{"", func(e jobj) jobj { return e }}
	visit(root, experimentShape)
	visitFields(root.in("materials").in("steel"), materialShape.fields, "", "")
	visitFields(root.in("initial").in("bodies").in("box"), poseShape.fields, "", "")
	if checked < 140 {
		t.Errorf("only %d fields were checked", checked)
	}
	t.Log(checked, "fields compared")
}

func TestExperimentSchemaParts(t *testing.T) {
	for part, want := range map[string]string{"": "part actuators.dc-motor, actuators.torque", "all": "quadrotor", "objects.box": "edge lengths", "actuators.torque, sensors.gps": "vertical_noise", "actuators": "dc-motor", "actuators.dc-motor": "torque_constant", "sensors.imu": "gyro_noise",
		"simulation.integrator": "implicitfast", "world": "ground", "control.python": "file", "control": "quadrotor"} {
		m, err := ExperimentSchema(part)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(m)
		if err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s: %v %s", part, err, b)
		}
	}
	for part, want := range map[string]string{"motors": "its parts are format", "actuators.servo": "dc-motor", "control.pid": "hold"} {
		if _, err := ExperimentSchema(part); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", part, err)
		}
	}
}
