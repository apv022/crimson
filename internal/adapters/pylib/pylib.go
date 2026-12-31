// Package pylib holds the Python modules shared by the numerics, signals and
// analysis adapters: a safe expression parser, table reading and the result
// builder. They are written next to an adapter's script when it runs.
package pylib

import (
	"context"
	_ "embed"
	"fmt"
	"maps"
	"math"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/units"
)

var (
	//go:embed expr.py
	exprPy string
	//go:embed out.py
	outPy string
	//go:embed data.py
	dataPy string
)

// Prefix keeps the modules apart from anything installed.
var modules = map[string]string{"crimson_expr.py": exprPy, "crimson_out.py": outPy, "crimson_data.py": dataPy}

// Job is one adapter script.
type Job struct {
	Name   string
	Source string
	Needs  []string          // Python modules
	Files  []string          // file parameters, replaced by absolute paths
	Extra  map[string]any    // added to the parameters
	Lib    map[string]string // more modules placed next to the script
}

// Run executes the script with crimson_expr, crimson_out and crimson_data
// importable.
func (j Job) Run(ctx context.Context, env *op.Env) (*op.Result, error) {
	py, err := env.Python(j.Needs...)
	if err != nil {
		return nil, err
	}
	params := maps.Clone(env.Params)
	for _, f := range j.Files {
		p, err := env.Input(f)
		if err != nil {
			return nil, err
		}
		params[f] = p
	}
	maps.Copy(params, j.Extra)
	lib := maps.Clone(modules)
	maps.Copy(lib, j.Lib)
	return env.Script(ctx, py, j.Name, j.Source, lib, params)
}

// Constants converts an open object of numbers and quantity texts into plain
// SI numbers, so {"k": "2 kN/m"} becomes 2000.
func Constants(env *op.Env, param string) (map[string]float64, error) {
	m, _ := env.Params[param].(map[string]any)
	out := make(map[string]float64, len(m))
	for name, v := range m {
		f, _, err := SI(v)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", param, name, err)
		}
		out[name] = f
	}
	return out, nil
}

// SI converts a number, a text such as "3 mm" or a {value, unit} object into
// coherent SI and returns the unit it was written in.
func SI(v any) (float64, units.Unit, error) {
	var q units.Quantity
	switch x := v.(type) {
	case float64:
		q.Value = x
	case string:
		var err error
		if q, err = units.Split(x); err != nil {
			return 0, units.Unit{}, err
		}
	case map[string]any:
		f, ok := x["value"].(float64)
		if !ok {
			return 0, units.Unit{}, fmt.Errorf("needs a numeric value")
		}
		q.Value = f
		q.Unit, _ = x["unit"].(string)
	default:
		return 0, units.Unit{}, fmt.Errorf("expected a number or a quantity such as \"3 mm\", got %T", v)
	}
	u, err := units.ParseUnit(q.Unit)
	if err != nil {
		return 0, units.Unit{}, err
	}
	f := u.ToSI(q.Value)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, units.Unit{}, fmt.Errorf("value must be finite")
	}
	return f, u, nil
}

// Scale is how a script turns SI values into a display unit.
type Scale struct {
	Unit   string  `json:"unit"`
	Factor float64 `json:"factor"`
	Offset float64 `json:"offset"`
	Dim    []int   `json:"dim"`
}

// ScaleOf parses a unit for display.
func ScaleOf(unit string) (Scale, error) {
	u, err := units.ParseUnit(unit)
	if err != nil {
		return Scale{}, err
	}
	d := make([]int, len(u.Dim))
	for i, e := range u.Dim {
		d[i] = int(e)
	}
	return Scale{Unit: unit, Factor: u.Factor, Offset: u.Offset, Dim: d}, nil
}

// Scales parses an open object of display units.
func Scales(env *op.Env, param string) (map[string]Scale, error) {
	m, _ := env.Params[param].(map[string]any)
	out := make(map[string]Scale, len(m))
	for name, v := range m {
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s.%s: expected a unit such as \"mm\"", param, name)
		}
		sc, err := ScaleOf(s)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", param, name, err)
		}
		out[name] = sc
	}
	return out, nil
}
