package lab

import (
	"context"
	"fmt"
	"strings"

	"github.com/apv022/crimson/internal/model"
	"github.com/apv022/crimson/internal/op"
)

func check(_ context.Context, env *op.Env) (*op.Result, error) {
	var changes []model.Override
	if env.Params["overrides"] != nil {
		if err := env.Decode("overrides", &changes); err != nil {
			return nil, err
		}
	}
	rep := model.Check(reader(env), env.Str("experiment"), changes)
	res := &op.Result{Assumptions: rep.Assumptions}
	ready := rep.Compiled != nil
	yes := 0.0
	if ready {
		yes = 1
	}
	res.Set("ready", op.M(yes, "", "1 when the experiment can be simulated"))
	counts(res, rep.Issues)
	n := map[string]int{}
	for _, f := range rep.Facts {
		n[f.Status]++
	}
	res.Set("determined", op.M(float64(n[model.Determined]), "", "values that the experiment or the model gives"))
	res.Set("assumed", op.M(float64(n[model.Assumed]), "", "choices that the experiment, Crimson or MuJoCo makes instead"))
	res.Set("undetermined", op.M(float64(n[model.Undetermined]), "", "things that no file says"))
	res.Set("circuits", op.M(float64(len(rep.Circuits)), "", "schematics used"))
	if r := rep.Robot; r != nil {
		size(res, r)
		res.Set("total_mass", op.M(r.TotalMass(), "kg", "mass of the model, without the objects around it"))
	}
	res.Set("actuators", op.M(float64(rep.Actuators), "", "motors, torque sources and rotors"))
	res.Set("sensors", op.M(float64(rep.Sensors), "", "sensors"))

	verdict := "The experiment can be simulated."
	errors := rep.Issues.Count(model.Error)
	if !ready {
		verdict = fmt.Sprintf("The experiment cannot be simulated: %s.", plural(errors, "error", "errors"))
	} else if n[model.Undetermined] > 0 {
		verdict = fmt.Sprintf("The experiment can be simulated. It leaves out %s that no file says.", plural(n[model.Undetermined], "thing", "things"))
	}
	res.Set("verdict", op.Metric{Text: verdict})

	res.Add(op.View{Type: op.ViewText, Title: "What decides the result", Text: explain(rep, verdict, n)})
	d := newDrawing()
	d.world(rep)
	if rep.Robot != nil {
		d.robot(rep.Robot, rep.Robot.Poses(rep.Initial.Joints, rep.Initial.Bodies), rep.Initial.Joints)
	}
	d.objects(rep)
	if len(d.scene.Bodies) > 1 || len(d.scene.Bodies[0].Geoms) > 0 {
		res.Add(op.View{Type: op.ViewScene, Title: "Start", Scene: d.done(res)})
	}
	res.Add(findings(res, allIssues(rep)))
	rows := [][]any{}
	for _, status := range []string{model.Undetermined, model.Assumed, model.Determined} {
		for _, f := range rep.Facts {
			if f.Status == status {
				by := f.By
				if status == model.Undetermined {
					by = "nobody"
				}
				rows = append(rows, []any{f.Status, f.What, f.Value, by, f.Why})
			}
		}
	}
	res.Add(op.TableView("Who says what", []op.Column{{Name: "Status"}, {Name: "What"}, {Name: "Value"}, {Name: "Said by"}, {Name: "Why"}}, rows))
	if len(rep.Circuits) > 0 {
		rows = [][]any{}
		for _, c := range rep.Circuits {
			rows = append(rows, []any{c.File, c.Motor, c.Parts, c.Nodes, strings.Join(c.Fixes, "; "), strings.Join(c.Open, "; ")})
		}
		res.Add(op.TableView("Schematics", []op.Column{{Name: "File"}, {Name: "Motor"}, {Name: "Parts"}, {Name: "Nodes"}, {Name: "It says"}, {Name: "Neither it nor the experiment says"}}, rows))
	}
	return res, nil
}

// allIssues adds what is odd in the schematics to the findings. Those do not
// stop a simulation, which takes only the named parts from them.
func allIssues(rep *model.Report) model.Issues {
	out := append(model.Issues{}, rep.Issues...)
	for _, c := range rep.Circuits {
		out = append(out, c.Issues...)
	}
	return out
}

// explain says in words what the tables say in rows.
func explain(rep *model.Report, verdict string, n map[string]int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", verdict)
	fmt.Fprintf(&b, "%d values are determined: the experiment or the model gives them.\n", n[model.Determined])
	by := map[string]int{}
	for _, f := range rep.Facts {
		if f.Status == model.Assumed {
			by[f.By]++
		}
	}
	fmt.Fprintf(&b, "%d are assumed: %d by the experiment, with its reasons, %d by Crimson and %d by MuJoCo.\n", n[model.Assumed], by["the experiment"], by["Crimson"], by["MuJoCo"])
	fmt.Fprintf(&b, "%d are not determined by any file.\n", n[model.Undetermined])
	for _, c := range rep.Circuits {
		fmt.Fprintf(&b, "\nThe schematic %s of motor %q says %s. On its own it does not determine how anything moves: it cannot hold %s.\n",
			c.File, c.Motor, strings.Join(c.Fixes, " and "), strings.Join(c.Missing, "; "))
		if len(c.Open) == 0 {
			continue
		}
		b.WriteString("Neither the schematic nor the experiment gives:\n")
		for _, s := range c.Open {
			b.WriteString("- " + s)
			if strings.HasPrefix(s, "the torque constant") {
				b.WriteString(". Without it the current says nothing about the torque, so the motion is not determined")
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}
