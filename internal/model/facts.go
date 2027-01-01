package model

import (
	"fmt"
	"slices"
	"strings"
)

// Status of a Fact.
const (
	Determined   = "determined"   // a file or the experiment says it
	Assumed      = "assumed"      // somebody chose it: the experiment, Crimson or MuJoCo
	Undetermined = "undetermined" // nobody says it
)

// Who a value comes from, apart from the model file.
const (
	byExperiment = "the experiment"
	byCrimson    = "Crimson"
	byMuJoCo     = "MuJoCo"
)

// Fact is one thing that an experiment depends on, and who says it.
type Fact struct {
	Status string `json:"status"`
	What   string `json:"what"`
	Value  string `json:"value,omitempty"`
	By     string `json:"by,omitempty"`
	Why    string `json:"why,omitempty"`
}

const maxFacts = 2000

func (c *compiler) fact(f Fact) {
	if len(c.facts) < maxFacts {
		c.facts = append(c.facts, f)
	}
}

// given records a value that the experiment file declares.
func (c *compiler) given(where, unit string, raw any, v ...float64) {
	f := Fact{Status: Determined, What: where, Value: strings.TrimSpace(short(v...) + " " + unit), By: byExperiment}
	if s, ok := raw.(string); ok && strings.HasPrefix(strings.TrimSpace(s), "=") {
		f.Why = "worked out: " + clip(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "=")), 80)
	}
	c.fact(f)
}

func short(v ...float64) string {
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = fmt.Sprintf("%.6g", x+0)
	}
	return strings.Join(s, ", ")
}

// assume records a choice that is not in the model or the experiment's own
// values, and who made it.
func (c *compiler) assume(by, format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	if slices.Contains(c.assumptions, s) {
		return
	}
	c.assumptions = append(c.assumptions, s)
	c.fact(Fact{Status: Assumed, What: s, By: by})
}

// account adds what the model says, and what nobody says, to the facts.
func (c *compiler) account() {
	if !c.blind {
		r := c.robot
		groups := r.groups()
		for i, b := range r.Bodies {
			if groups[i] < 0 || b.Mass == nil || *b.Mass <= 0 || b.Inertia == nil || strings.HasPrefix(b.Info.MassSource, assumedBy) {
				continue
			}
			c.fact(Fact{Status: Determined, What: "mass, centre of mass and inertia of body " + b.Name, Value: short(*b.Mass) + " kg", By: r.File, Why: b.Info.MassSource})
		}
		for _, j := range r.Movable() {
			u := jointUnits(j)
			at := "joint " + j.Name + ": "
			if j.Range != nil {
				c.fact(Fact{Status: Determined, What: at + "limits", Value: short(j.Range[:]...) + " " + u.pos, By: r.File})
			}
			if j.Mimic != nil {
				c.fact(Fact{Status: Determined, What: at + "follows " + j.Mimic.Joint, Value: fmt.Sprintf("%.6g q + %.6g", j.Mimic.Multiplier, j.Mimic.Offset), By: r.File})
			}
			if !j.declared && !c.driven(j.Name) {
				for _, x := range []struct {
					name string
					v    *float64
					unit string
				}{{"damping", j.Damping, u.damping[0]}, {"friction", j.Friction, u.force}} {
					if x.v != nil {
						c.fact(Fact{Status: Determined, What: at + x.name, Value: short(*x.v) + " " + x.unit, By: r.File})
					}
				}
			}
			if j.Damping == nil {
				c.fact(Fact{Status: Assumed, What: at + "damping", Value: "0 " + u.damping[0], By: byCrimson, Why: "neither the model nor the experiment gives one"})
			}
			if j.Friction == nil {
				c.fact(Fact{Status: Assumed, What: at + "friction", Value: "0 " + u.force, By: byCrimson, Why: "neither the model nor the experiment gives one"})
			}
		}
	}
	for _, i := range c.issues {
		if !i.Missing || strings.Contains(i.Message, "the simulation uses 0") {
			continue
		}
		why := i.Message
		if i.Severity != Error {
			why += "; the simulation does not depend on it"
		}
		c.fact(Fact{Status: Undetermined, What: i.Where, Why: why})
	}
	for _, k := range c.rep.Circuits {
		// The rest of what it leaves open is an error or an assumption already.
		for _, s := range k.Left {
			c.fact(Fact{Status: Undetermined, What: s, Why: fmt.Sprintf("the schematic %s does not say it; the simulation leaves it out", k.File)})
		}
	}
}

func (c *compiler) driven(joint string) bool {
	return slices.ContainsFunc(c.out.Actuators, func(a Actuator) bool { return a.Joint == joint && a.Type == "dc-motor" })
}

// assumedBy starts the source of a mass that the experiment assumes.
const assumedBy = "assumed in the experiment: "
