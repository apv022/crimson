package lab

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/model"
	"github.com/apv022/crimson/internal/op"
)

// suggest lists what the links would weigh if their shapes were solid and of
// one density. Nothing uses the values until somebody declares them, which
// the texts below are ready for.
func suggest(res *op.Result, r *model.Robot, density float64, links []string) {
	rows := [][]any{}
	var snippets []string
	for _, b := range r.Bodies {
		if len(b.Geoms) == 0 {
			continue
		}
		s, from, err := b.Measure(density)
		if err != nil {
			rows = append(rows, []any{b.Name, number(b.Mass), err.Error(), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil})
			continue
		}
		i := s.Inertia
		rows = append(rows, []any{b.Name, number(b.Mass), from, s.Mass, s.COM[0], s.COM[1], s.COM[2], i[0][0], i[1][1], i[2][2], i[0][1], i[0][2], i[1][2]})
		if slices.Contains(links, b.Name) {
			at := "suggested_" + key(b.Name) + "_"
			what := fmt.Sprintf("of the %s of %s filled with %.6g kg/m^3; a suggestion", from, b.Name, density)
			res.Set(at+"mass", op.M(s.Mass, "kg", "mass "+what))
			for k, a := range []string{"x", "y", "z"} {
				res.Set(at+"com_"+a, op.M(s.COM[k], "m", "centre of mass "+what))
			}
			elements(res, at, i, what)
		}
		if b.Mass == nil || b.Inertia == nil {
			snippets = append(snippets, snippet(b, s, from, density))
		}
	}
	c := []op.Column{{Name: "Link"}, {Name: "Mass in the file", Unit: "kg"}, {Name: "Measured"}, {Name: "Suggested mass", Unit: "kg"}, {Name: "COM x", Unit: "m"}, {Name: "COM y", Unit: "m"}, {Name: "COM z", Unit: "m"}}
	for _, n := range []string{"Ixx", "Iyy", "Izz", "Ixy", "Ixz", "Iyz"} {
		c = append(c, op.Column{Name: n, Unit: "kg*m^2"})
	}
	res.Add(op.TableView(fmt.Sprintf("Suggestions at %.6g kg/m^3, not used", density), c, rows))
	text := "No link lacks a mass and an inertia, so there is nothing to declare."
	if len(snippets) > 0 {
		text = "These values are suggestions: the volume of each link's shapes times the density you gave, as if every part were solid.\n" +
			"No simulation uses them unless you put them into the experiment, under \"assume\", with your own reason:\n\n" + strings.Join(snippets, ",\n")
	}
	res.Add(op.View{Type: op.ViewText, Title: "How to declare the suggestions", Text: text})
	res.Assumptions = append(res.Assumptions, fmt.Sprintf("Suggested masses take every shape as solid, with %.6g kg/m^3 throughout, and count overlapping shapes twice.", density))
}

// snippet is an entry for the experiment's "assume" list.
func snippet(b *model.Body, s model.Solid, from string, density float64) string {
	quantity := func(v float64, unit string) string { return strconv.Quote(digits(v) + " " + unit) }
	list := func(unit string, v ...float64) string {
		out := make([]string, len(v))
		for i, x := range v {
			out[i] = quantity(x, unit)
		}
		return "[" + strings.Join(out, ", ") + "]"
	}
	name, _ := json.Marshal(b.Name)
	i := s.Inertia
	return fmt.Sprintf("{\"body\": %s, \"mass\": %s, \"com\": %s,\n \"inertia\": %s,\n \"reason\": \"volume of its %s times %s kg/m^3\"}", name,
		quantity(s.Mass, "kg"), list("m", s.COM[:]...), list("kg*m^2", i[0][0], i[1][1], i[2][2], i[0][1], i[0][2], i[1][2]), from, digits(density))
}

func digits(v float64) string {
	if math.Abs(v) < 1e-18 {
		v = 0
	}
	return strconv.FormatFloat(v, 'g', 7, 64)
}
