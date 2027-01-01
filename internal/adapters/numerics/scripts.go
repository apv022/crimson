package numerics

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/apv022/crimson/internal/adapters/langkit"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

type script struct {
	id, title, ext, helper, example string
	needs                           []string
}

func init() {
	for _, s := range []script{
		{"python", "Python", ".py", "crimson.metric(name, value, unit), crimson.plot(x, y, label=..., unit=...) and matplotlib figures (import crimson)", "import math\nimport crimson\n\ncrimson.metric(\"tau\", 2 * math.pi)\n", []string{"python"}},
		{"octave", "Octave", ".m", "crimson_metric(name, value, unit), crimson_plot(x, y, label, unit) and, with gnuplot installed, ordinary figures", "x = linspace(0, 1, 101);\ncrimson_metric(\"area\", trapz(x, x.^2));\n", []string{"octave"}},
		{"julia", "Julia", ".jl", "Crimson.metric(name, value, unit), Crimson.plot(x, y; label, unit) and figures that can show as PNG", "Crimson.metric(\"sum\", sum(1 ./ (1:100)))\n", []string{"julia"}},
	} {
		op.Register(op.Func{S: op.Spec{
			ID: "script." + s.id, Domain: domain, Title: s.title + " script", Risk: op.Code, Needs: s.needs,
			Summary: "Run a " + s.title + " program in the sandbox and keep its output, metrics, plots and files.",
			Params: schema.Obj(
				schema.F("file", schema.FilePath("Script file", s.ext).Doc("Used instead of typed code.")),
				schema.F("code", schema.Source("Code", s.id).Doc("Report results with "+s.helper+".").With(s.example)),
				schema.F("inputs", schema.ArrayOf("Data files", schema.FilePath("File")).Doc("Project files the script reads, under the same relative paths. Nothing else from the project is visible.")),
				schema.F("arguments", schema.ArrayOf("Arguments", schema.Str("Argument")).Adv())),
			Assumptions: []string{"The script's own numbers are reported as they are; Crimson does not check them."},
		}, F: s.run})
	}
}

func (s script) run(ctx context.Context, env *op.Env) (*op.Result, error) {
	file := env.Str("file")
	if file == "" {
		file = "main" + s.ext
		if _, err := env.Write(file, []byte(env.Str("code"))); err != nil {
			return nil, err
		}
	} else if filepath.Ext(file) != s.ext {
		return nil, fmt.Errorf("%s is not a %s file", file, s.ext)
	}
	helper, err := env.Path(".crimson")
	if err != nil {
		return nil, err
	}
	dir, err := langkit.Extract(s.id, helper)
	if err != nil {
		return nil, err
	}
	var argv []string
	if err := env.Decode("arguments", &argv); err != nil {
		return nil, err
	}
	out := filepath.Join(helper, "script.json")
	var t *tools.Tool
	c := sandbox.Cmd{}
	switch s.id {
	case "python":
		if t, err = pythonFor(env); err != nil {
			return nil, err
		}
		c.Args = append([]string{"-E", "-s", filepath.Join(dir, "crimson_run.py"), file, out}, argv...)
	case "octave":
		if t, err = env.Tool("octave"); err != nil {
			return nil, err
		}
		c.Args = langkit.OctaveArgs(append([]string{filepath.Join(dir, "main.m")}, argv...)...)
		// The path is ours and the script name went through FilePath; quoting
		// still keeps odd names from being read as code.
		main := "warning ('off', 'Octave:shadowed-function');\naddpath (" + quote(dir) + ");\ncrimson_run (" + quote(file) + ", " + quote(out) + ");\n"
		if err := jsonx.WriteBytes(filepath.Join(dir, "main.m"), []byte(main), 0o600); err != nil {
			return nil, err
		}
	case "julia":
		if t, err = env.Tool("julia"); err != nil {
			return nil, err
		}
		c.Args = langkit.JuliaArgs(append([]string{filepath.Join(dir, "crimson.jl"), "run", file, out}, argv...)...)
	}
	_, runErr := env.Exec(ctx, t, c)
	var got struct {
		op.Result
		Metrics any `json:"metrics"`
	}
	if err := env.ReadJSON(".crimson/script.json", &got); err != nil {
		if runErr != nil {
			return nil, runErr
		}
		return nil, fmt.Errorf("the script ended without a result: %w", err)
	}
	res := got.Result
	if err := metrics(&res, got.Metrics); err != nil {
		return nil, err
	}
	if runErr != nil {
		var x *op.ExitError
		if errors.As(runErr, &x) && !x.Result.TimedOut && len(res.Diagnostics) > 0 {
			d := res.Diagnostics[0]
			if d.Line > 0 {
				return &res, fmt.Errorf("%s:%d: %s", d.File, d.Line, d.Message)
			}
			return &res, errors.New(d.Message)
		}
		return &res, runErr
	}
	return &res, nil
}

// pythonFor prefers an interpreter with the usual scientific modules and
// falls back to any Python 3.
func pythonFor(env *op.Env) (*tools.Tool, error) {
	for _, mods := range [][]string{{"numpy", "scipy", "matplotlib"}, {"numpy", "scipy"}, {"numpy"}} {
		if _, err := env.Tools.Python(mods...); err == nil {
			return env.Python(mods...)
		}
	}
	return env.Python()
}

// metrics accepts an object (Python) or a list of {name, metric} (Octave and
// Julia, whose maps would mangle names or lose order).
func metrics(res *op.Result, v any) error {
	set := func(name string, m any) error {
		o, ok := m.(map[string]any)
		if !ok || name == "" {
			return errors.New("the script reported a malformed metric")
		}
		f, ok := o["value"].(float64)
		x := op.Metric{}
		if ok {
			x = op.M(f, "", "")
		} else {
			x = op.M(nan, "", "")
		}
		x.Unit, _ = o["unit"].(string)
		x.Text, _ = o["text"].(string)
		x.Description, _ = o["description"].(string)
		res.Set(name, x)
		return nil
	}
	switch m := v.(type) {
	case map[string]any:
		for name, x := range m {
			if err := set(name, x); err != nil {
				return err
			}
		}
	case []any:
		for _, x := range m {
			o, _ := x.(map[string]any)
			name, _ := o["name"].(string)
			if err := set(name, o["metric"]); err != nil {
				return err
			}
		}
	}
	return nil
}
