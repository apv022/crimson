// Package lab reads robot models and experiment files and says what is wrong
// with them, what is missing and who assumed what (docs/LAB.md,
// docs/EXPERIMENT-FORMAT.md). Everything here is Go; no solver is needed and
// nothing that a project file holds is ever run.
package lab

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/model"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

// maxInput bounds one file that the readers open.
const maxInput = 64 << 20

func init() {
	pose := schema.ArrayOf("Pose", schema.Obj(
		schema.R("joint", schema.Str("Joint")),
		schema.R("position", &schema.Schema{Type: schema.Any, Title: "Position", Description: `rad or m, or text with a unit such as "30 deg".`}),
	)).Doc("Joint positions to show the model in. Absent joints stay where the file draws them; mimic joints follow.").With([]any{})
	pose.MaxItems = 500
	links := schema.ArrayOf("Links to measure", schema.Str("")).Doc("Links whose position, and suggested mass when a density is given, are wanted as metrics.").With([]any{})
	links.MaxItems = 50
	op.Register(op.Func{
		S: op.Spec{
			ID: "model.inspect", Domain: "robotics", Title: "Inspect a robot model", Timeout: 10 * time.Minute,
			Summary: "Read a URDF, SDF or MJCF file: links, joints, masses, what is missing or impossible, and a 3-D view. Runs nothing.",
			Params: schema.Obj(
				schema.R("file", schema.FilePath("Model", ".urdf", ".sdf", ".xml", ".mjcf", ".xacro").Doc("A robot model, such as models/arm.urdf.")),
				schema.F("pose", pose),
				schema.F("density", schema.Qty("Density for suggestions", "kg/m^3").Pos().Doc("Fill the shapes of every link with this density and list the mass and inertia they would have. They are suggestions: a simulation uses them only once you declare them.")),
				schema.F("links", links.Adv()),
			),
			Metrics: []op.MetricDoc{
				{Name: "errors, warnings, notes", Description: "findings by severity; a model with errors cannot be simulated as it is"},
				{Name: "links, joints, degrees_of_freedom", Description: "size of the model; joints counts those that move"},
				{Name: "total_mass", Unit: "kg", Description: "sum of the masses the file gives"},
				{Name: "links_without_mass", Description: "links that move and lack a mass or inertia"},
				{Name: "joint_gaps", Description: "joint properties (effort, velocity, damping, friction) that the file does not give"},
				{Name: "com_x, com_y, com_z", Unit: "m", Description: "centre of mass of the whole model in the chosen pose"},
				{Name: "ixx, iyy, izz, ixy, ixz, iyz", Unit: "kg*m^2", Description: "inertia of the whole model about that centre, in world axes (matrix elements)"},
				{Name: "meshes, open_meshes", Description: "mesh files read, and those that enclose no volume"},
				{Name: "<link>_x, _y, _z", Unit: "m", Description: "position of each link named in links"},
				{Name: "suggested_<link>_mass, _com_x, _ixx and so on", Unit: "kg", Description: "what the link's shapes would have at the given density; only for the links named in links"},
				{Name: "verdict", Description: "one sentence"},
			},
			Assumptions: []string{"The file means what its format's specification says, in SI units."},
		},
		F: inspect,
		L: func(read func(string) ([]byte, error), params map[string]any) ([]string, error) {
			file, _ := params["file"].(string)
			list, _ := model.LinkedModel(read, file) // what is wrong is reported by the run
			return there(read, list), nil
		},
	})

	overrides := schema.ArrayOf("Changed values", schema.Obj(
		schema.R("name", schema.Str("Value").Doc("Dotted path in the experiment, such as control.kp or actuators.shoulder.resistance; list items go by their name.")),
		schema.R("value", &schema.Schema{Type: schema.Any, Title: "New value", Description: `A number in SI, or text with a unit such as "24 V".`}),
	)).Doc("Check the experiment with these values in place of the file's, as robot.simulate would run it.").With([]any{})
	overrides.MaxItems = 200
	op.Register(op.Func{
		S: op.Spec{
			ID: "experiment.check", Domain: "robotics", Title: "Check an experiment", Timeout: 10 * time.Minute,
			Summary: "Read an experiment and its model, circuits, controller and materials, and say what is wrong, what is determined, what is assumed and by whom, and what nobody says. Runs nothing.",
			Params: schema.Obj(
				schema.R("experiment", schema.FilePath("Experiment", ".json").Doc("An experiment file, such as experiments/arm.json.")),
				schema.F("overrides", overrides.Adv()),
			),
			Metrics: []op.MetricDoc{
				{Name: "ready", Description: "1 when the experiment can be simulated, 0 when it has errors"},
				{Name: "errors, warnings, notes", Description: "findings by severity"},
				{Name: "determined", Description: "values that the experiment or the model gives"},
				{Name: "assumed", Description: "choices that the experiment, Crimson or MuJoCo makes instead"},
				{Name: "undetermined", Description: "things that no file says"},
				{Name: "links, joints, degrees_of_freedom, actuators, sensors, circuits", Description: "size of the experiment"},
				{Name: "total_mass", Unit: "kg", Description: "mass of the model with the experiment's values, without the objects around it"},
				{Name: "verdict", Description: "one sentence"},
			},
		},
		F: check,
		L: func(read func(string) ([]byte, error), params map[string]any) ([]string, error) {
			file, _ := params["experiment"].(string)
			list, _ := model.Linked(read, file) // what is wrong is reported by the run
			return there(read, list), nil
		},
	})
}

// there keeps the files that can be read. A missing one is a finding of the
// run and must not keep it from starting.
func there(read func(string) ([]byte, error), list []string) []string {
	return slices.DeleteFunc(list, func(f string) bool { _, err := read(f); return err != nil })
}

func reader(env *op.Env) model.Reader {
	return func(p string) ([]byte, error) { return env.Read(p, maxInput) }
}

var notKey = regexp.MustCompile(`[^a-z0-9]+`)

// key turns a name into part of a metric's name, as robot.simulate does.
func key(s string) string {
	if s = strings.Trim(notKey.ReplaceAllString(strings.ToLower(s), "_"), "_"); s == "" {
		return "x"
	}
	return s
}

func inspect(_ context.Context, env *op.Env) (*op.Result, error) {
	r, err := model.Inspect(reader(env), env.Str("file"))
	if err != nil {
		return nil, err
	}
	res := &op.Result{}
	var pose []struct {
		Joint    string
		Position any
	}
	if env.Params["pose"] != nil {
		if err := env.Decode("pose", &pose); err != nil {
			return nil, err
		}
	}
	q := map[string]float64{}
	for _, p := range pose {
		j, _ := r.Joint(p.Joint)
		if j == nil || j.Type != "hinge" && j.Type != "slide" {
			return nil, fmt.Errorf("pose: the model has no movable joint %q", clip(p.Joint, 60))
		}
		if _, twice := q[j.Name]; twice {
			return nil, fmt.Errorf("pose: the joint %q is given twice", j.Name)
		}
		if q[j.Name], err = j.Position(p.Position); err != nil {
			return nil, fmt.Errorf("pose: %s: %w", j.Name, err)
		}
		if l := j.Range; l != nil && (q[j.Name] < l[0]-1e-9 || q[j.Name] > l[1]+1e-9) {
			res.Warnings = append(res.Warnings, fmt.Sprintf("The joint %s is shown at %.4g, outside its limits %.4g to %.4g.", j.Name, q[j.Name], l[0], l[1]))
		}
	}
	q = r.Follow(q)
	poses := r.Poses(q, nil)

	counts(res, r.Issues)
	size(res, r)
	gaps := 0
	bare := map[string]bool{}
	for _, i := range r.Issues {
		switch {
		case i.Missing && strings.HasPrefix(i.Where, "joint ") && i.Severity == model.Warning:
			gaps++
		case i.Missing && strings.HasPrefix(i.Where, "body ") && i.Severity == model.Error:
			bare[i.Where] = true
		}
	}
	res.Set("links_without_mass", op.M(float64(len(bare)), "", "links that move and lack a mass or inertia"))
	res.Set("joint_gaps", op.M(float64(gaps), "", "joint properties that the file does not give"))
	mass, com, in, whole := r.Composite(poses)
	res.Set("total_mass", op.M(mass, "kg", "sum of the masses the file gives"))
	if mass > 0 {
		for k, a := range []string{"x", "y", "z"} {
			res.Set("com_"+a, op.M(com[k], "m", "centre of mass of the model in this pose"))
		}
		if whole {
			elements(res, "", in, "of the model about its centre of mass, in world axes")
		}
	}
	errors := r.Issues.Count(model.Error)
	verdict := fmt.Sprintf("The model gives everything that decides its motion except what the %s.", plural(r.Issues.Count(model.Warning), "warning says", "warnings say"))
	switch {
	case errors > 0:
		verdict = fmt.Sprintf("The model cannot be simulated as it is: %s.", plural(errors, "error", "errors"))
	case r.Issues.Count(model.Warning) == 0:
		verdict = "The model gives everything that decides its motion."
	}
	res.Set("verdict", op.Metric{Text: verdict})

	d := newDrawing()
	d.robot(r, poses, q)
	res.Add(op.View{Type: op.ViewScene, Title: "Model", Scene: d.done(res)})
	res.Add(findings(res, r.Issues))
	res.Add(linkTable(r), jointTable(r))
	meshes(res, r)
	var links []string
	if env.Params["links"] != nil {
		if err := env.Decode("links", &links); err != nil {
			return nil, err
		}
	}
	for _, name := range links {
		i := slices.IndexFunc(r.Bodies, func(b *model.Body) bool { return b.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("links: the model has no link %q", clip(name, 60))
		}
		for k, a := range []string{"x", "y", "z"} {
			res.Set(key(name)+"_"+a, op.M(poses[i].Pos[k], "m", "position of "+name))
		}
	}
	if rho := env.Float("density"); rho > 0 {
		suggest(res, r, rho, links)
	}
	return res, nil
}

func counts(res *op.Result, list model.Issues) {
	for _, x := range [][2]string{{"errors", model.Error}, {"warnings", model.Warning}, {"notes", model.Note}} {
		res.Set(x[0], op.M(float64(list.Count(x[1])), "", "findings of this severity"))
	}
}

func size(res *op.Result, r *model.Robot) {
	res.Set("links", op.M(float64(len(r.Bodies)), "", "links of the model"))
	res.Set("joints", op.M(float64(len(r.Movable())), "", "joints that turn or slide"))
	res.Set("degrees_of_freedom", op.M(float64(r.DOF()), "", "independent motions, with those of a free base once it floats"))
}

func elements(res *op.Result, prefix string, m model.Mat, what string) {
	for _, e := range []struct {
		name string
		i, j int
	}{{"ixx", 0, 0}, {"iyy", 1, 1}, {"izz", 2, 2}, {"ixy", 0, 1}, {"ixz", 0, 2}, {"iyz", 1, 2}} {
		res.Set(prefix+e.name, op.M(m[e.i][e.j], "kg*m^2", "inertia "+what))
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// maxDiagnostics keeps a run's record small; the table has every finding.
const maxDiagnostics = 200

// findings makes the table of what was found, worst first, and the run's
// diagnostics for all but the notes.
func findings(res *op.Result, list model.Issues) op.View {
	rank := map[string]int{model.Error: 0, model.Warning: 1, model.Note: 2}
	sorted := slices.Clone(list)
	slices.SortStableFunc(sorted, func(a, b model.Issue) int { return rank[a.Severity] - rank[b.Severity] })
	rows := [][]any{}
	for _, i := range sorted {
		place := i.File
		if i.Line > 0 {
			place = fmt.Sprintf("%s:%d", i.File, i.Line)
		}
		kind := "wrong"
		switch {
		case i.Missing:
			kind = "missing"
		case i.Severity == model.Note:
			kind = "note"
		case i.Severity == model.Warning:
			kind = "check"
		}
		rows = append(rows, []any{i.Severity, kind, i.Where, i.Message, i.Fix, place})
		if i.Severity != model.Note && len(res.Diagnostics) < maxDiagnostics {
			text := i.Where + ": " + i.Message
			if i.Fix != "" {
				text += ". To fix it: " + i.Fix
			}
			res.Diagnostics = append(res.Diagnostics, op.Diagnostic{Severity: i.Severity, Message: text, File: i.File, Line: i.Line})
		}
	}
	return op.TableView("Findings", []op.Column{{Name: "Severity"}, {Name: "Kind"}, {Name: "Where"}, {Name: "Finding"}, {Name: "What to do"}, {Name: "File"}}, rows)
}

func number(v *float64) any {
	if v == nil {
		return "not given"
	}
	return *v
}

func linkTable(r *model.Robot) op.View {
	rows := [][]any{}
	for _, b := range r.Bodies {
		parent := "world"
		if b.Parent >= 0 {
			parent = r.Bodies[b.Parent].Name
		}
		row := []any{b.Name, parent, number(b.Mass), b.Info.MassSource}
		if b.Mass != nil && *b.Mass > 0 {
			row = append(row, b.COM[0], b.COM[1], b.COM[2])
		} else {
			row = append(row, nil, nil, nil)
		}
		if i := b.Inertia; i != nil {
			row = append(row, i[0][0], i[1][1], i[2][2], i[0][1], i[0][2], i[1][2])
		} else {
			row = append(row, "not given", nil, nil, nil, nil, nil)
		}
		if b.Volume > 0 {
			row = append(row, b.Volume, *b.Mass/b.Volume)
		} else {
			row = append(row, nil, nil)
		}
		rows = append(rows, row)
	}
	c := []op.Column{{Name: "Link"}, {Name: "On"}, {Name: "Mass", Unit: "kg"}, {Name: "Mass comes from"}, {Name: "COM x", Unit: "m"}, {Name: "COM y", Unit: "m"}, {Name: "COM z", Unit: "m"}}
	for _, n := range []string{"Ixx", "Iyy", "Izz", "Ixy", "Ixz", "Iyz"} {
		c = append(c, op.Column{Name: n, Unit: "kg*m^2"})
	}
	return op.TableView("Links", append(c, op.Column{Name: "Volume of its shapes", Unit: "m^3"}, op.Column{Name: "Mean density", Unit: "kg/m^3"}), rows)
}

func jointTable(r *model.Robot) op.View {
	rows := [][]any{}
	for _, b := range r.Bodies {
		for _, j := range b.Joints {
			parent := "world"
			if b.Parent >= 0 {
				parent = r.Bodies[b.Parent].Name
			}
			unit, axis := "rad, N*m", fmt.Sprintf("%.4g %.4g %.4g", j.Axis[0], j.Axis[1], j.Axis[2])
			lower, upper := any("none"), any("none")
			if j.Type == "slide" {
				unit = "m, N"
			}
			if j.Range != nil {
				lower, upper = j.Range[0], j.Range[1]
			}
			if j.Type == "ball" || j.Type == "free" {
				rows = append(rows, []any{j.Name, j.Type, parent, b.Name, nil, nil, nil, nil, nil, nil, nil, nil, nil})
				continue
			}
			follows := any(nil)
			if j.Mimic != nil {
				follows = fmt.Sprintf("%.6g %s + %.6g", j.Mimic.Multiplier, j.Mimic.Joint, j.Mimic.Offset)
			}
			rows = append(rows, []any{j.Name, j.Type, parent, b.Name, axis, unit, lower, upper, number(j.Effort), number(j.Velocity), number(j.Damping), number(j.Friction), follows})
		}
	}
	return op.TableView("Joints", []op.Column{{Name: "Joint"}, {Name: "Type"}, {Name: "From"}, {Name: "To"}, {Name: "Axis in the child"}, {Name: "Units"}, {Name: "Lower"}, {Name: "Upper"},
		{Name: "Effort limit"}, {Name: "Speed limit"}, {Name: "Damping"}, {Name: "Friction"}, {Name: "Follows"}}, rows)
}

func meshes(res *op.Result, r *model.Robot) {
	type use struct {
		file  string
		scale model.Vec
	}
	seen := map[use]bool{}
	files, open := map[string]bool{}, map[string]bool{}
	rows := [][]any{}
	for _, b := range r.Bodies {
		for _, g := range b.Geoms {
			u := use{g.File, g.Scale}
			if g.Mesh == nil || g.File == "" || seen[u] {
				continue
			}
			seen[u], files[g.File] = true, true
			s := g.Mesh.Size(g.Scale)
			closed, volume := "yes", any(g.Mesh.Volume(g.Scale))
			if !g.Mesh.Closed {
				closed, volume, open[g.File] = "no", nil, true
			}
			rows = append(rows, []any{g.File, fmt.Sprintf("%g %g %g", g.Scale[0], g.Scale[1], g.Scale[2]), len(g.Mesh.Tris), closed, s[0], s[1], s[2], volume})
		}
	}
	res.Set("meshes", op.M(float64(len(files)), "", "mesh files read"))
	res.Set("open_meshes", op.M(float64(len(open)), "", "mesh files that enclose no volume"))
	if len(rows) > 0 {
		res.Add(op.TableView("Meshes", []op.Column{{Name: "File"}, {Name: "Scale"}, {Name: "Triangles"}, {Name: "Closed"}, {Name: "Size x", Unit: "m"}, {Name: "Size y", Unit: "m"}, {Name: "Size z", Unit: "m"}, {Name: "Volume", Unit: "m^3"}}, rows))
	}
}
