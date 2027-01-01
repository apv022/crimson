// Package systems is Crimson's system modelling domain: OpenModelica
// simulations, Functional Mock-up Units (FMI) and small co-simulations.
package systems

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

const domain = "systems"

func init() {
	tools.Define(tools.Def{ID: "omc", Name: "OpenModelica", Binaries: []string{"omc"}, Env: "CRIMSON_OMC",
		VersionArgs: []string{"--version"}, VersionRe: `v?(\d+\.\d+\.\d+)`, License: "OSMC-PL",
		Homepage: "https://openmodelica.org/", Domain: domain,
		Install: map[string]string{"other": "conda-forge: micromamba create -p ~/.local/share/crimson/modules/omc -c conda-forge openmodelica"}})

	op.Register(op.Func{S: op.Spec{
		ID: "systems.modelica", Domain: domain, Title: "Modelica simulation", Needs: []string{"omc"}, Risk: op.Code, Timeout: 15 * time.Minute,
		Summary: "Compile a Modelica model with OpenModelica, simulate it and plot its variables.",
		Params: schema.Obj(append(modelParams(),
			schema.F("start", schema.Qty("Start time", "s").With(0.0)),
			schema.F("stop", schema.Qty("Stop time", "s").With("1 s")),
			schema.F("intervals", schema.Int("Output intervals").Range(1, 100_000).With(500.0)),
			schema.F("tolerance", schema.Num("Relative tolerance").Range(1e-14, 1e-1).With(1e-8)),
			schema.F("solver", schema.Pick("Integrator", "dassl", "ida", "cvode", "euler", "rungekutta", "trapezoid").Doc("Only dassl limits its steps to a thousandth of the time span, so that it does not miss a short pulse after a quiet stretch.").Adv()),
			schema.F("set", overrides("Parameters and start values to change")),
			schema.F("variables", schema.ArrayOf("Variables to plot and report", schema.Str("Name")).With([]any{}).Doc("Empty: the first eight that change.")),
		)...),
		Metrics: []op.MetricDoc{{Name: "final_<variable>", Description: "value at the stop time; also min_<variable> and max_<variable>, in the unit the model declares"}},
	}, F: runModelica})

	op.Register(op.Func{S: op.Spec{
		ID: "systems.export-fmu", Domain: domain, Title: "Export an FMU", Needs: []string{"omc"}, Risk: op.Code, Timeout: 15 * time.Minute,
		Summary: "Compile a Modelica model into a Functional Mock-up Unit for this platform.",
		Params: schema.Obj(append(modelParams(),
			schema.F("version", schema.Pick("FMI version", "2.0", "3.0")),
			schema.F("kind", schema.Pick("Interface", "cs", "me", "me_cs").Doc("Co-simulation (CVODE inside), model exchange, or both.")),
		)...),
		Metrics: fmuMetrics,
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		target := path.Base(strings.ReplaceAll(env.Str("model"), ".", "/")) + ".fmu"
		if res, err := exportFMU(ctx, env, source(env), env.Str("version"), env.Str("kind"), target); err != nil {
			return res, err
		}
		p, err := env.Path(target)
		if err != nil {
			return nil, err
		}
		return describe(p)
	}})
}

func modelParams() []schema.Field {
	lib := &schema.Schema{Type: schema.String, Title: "Folder", Format: schema.Dir}
	return []schema.Field{
		schema.R("file", schema.FilePath("Modelica file", ".mo")),
		schema.R("model", schema.Str("Model").Doc(`Full class name, such as "Motor" or "Plant.Motor".`)),
		schema.F("libraries", schema.ArrayOf("Library folders", lib).Doc("Project folders that hold a package.mo, loaded before the file.")),
	}
}

func overrides(title string) *schema.Schema {
	return schema.ArrayOf(title, schema.Obj(schema.R("name", schema.Str("Name")), schema.R("value", schema.Num("Value").Doc("In the unit the model declares.")))).With([]any{})
}

type override struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// modelSource says which Modelica class to compile.
type modelSource struct {
	file, model string
	libraries   []string
}

func source(env *op.Env) modelSource {
	s := modelSource{file: env.Str("file"), model: env.Str("model")}
	_ = env.Decode("libraries", &s.libraries)
	return s
}

var (
	classRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	variableRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*(\[[0-9]+\][A-Za-z0-9_.]*)*$`)
	messageRe  = regexp.MustCompile(`\[([^\[\]]*):(\d+):(\d+)-\d+:\d+:\w+\] (Error|Warning): (.*)`)
	plainRe    = regexp.MustCompile(`(?:^|")(Error|Warning): (.*)`)
	notSlug    = regexp.MustCompile(`[^a-z0-9]+`)
)

func slug(s string) string {
	return strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "_"), "_")
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// build runs one omc command on a loaded model in its own folder below
// .crimson, so the many generated files stay out of the results.
func build(ctx context.Context, env *op.Env, omc *tools.Tool, src modelSource, name, command string) (string, *op.Result, error) {
	if !classRe.MatchString(src.model) {
		return "", nil, fmt.Errorf("model: %q is not a Modelica class name", src.model)
	}
	var mos strings.Builder
	for _, l := range src.libraries {
		fmt.Fprintf(&mos, "loadFile(%s); getErrorString();\n", quote(filepath.Join(env.Work, l, "package.mo")))
	}
	fmt.Fprintf(&mos, "loadFile(%s); getErrorString();\n%s; getErrorString();\n", quote(filepath.Join(env.Work, src.file)), command)
	dir := ".crimson/" + name
	job, err := env.Write(dir+"/job.mos", []byte(mos.String()))
	if err != nil {
		return "", nil, err
	}
	var out bytes.Buffer
	_, err = env.Exec(ctx, omc, sandbox.Cmd{Args: []string{job}, Dir: filepath.Dir(job), ReadOnly: []string{env.Work}, Stdout: &limited{w: &out, left: 4 << 20}})
	res := &op.Result{}
	seen := map[string]bool{}
	for _, line := range strings.Split(out.String(), "\n") {
		d := op.Diagnostic{}
		if m := messageRe.FindStringSubmatch(line); m != nil {
			d.File = strings.TrimPrefix(m[1], env.Work+"/")
			d.Line, _ = strconv.Atoi(m[2])
			d.Column, _ = strconv.Atoi(m[3])
			d.Severity, d.Message = strings.ToLower(m[4]), m[5]
		} else if m := plainRe.FindStringSubmatch(line); m != nil {
			d.Severity, d.Message = strings.ToLower(m[1]), m[2]
		} else {
			continue
		}
		// Runs are offline, so omc's attempt to look up libraries says nothing.
		if strings.HasPrefix(d.Message, "Curl error") || strings.Contains(d.Message, "download package index") {
			continue
		}
		if key := d.Message + d.File + strconv.Itoa(d.Line); !seen[key] && len(res.Diagnostics) < 100 {
			seen[key] = true
			res.Diagnostics = append(res.Diagnostics, d)
		}
	}
	return filepath.Dir(job), res, err
}

// failure picks the most useful message: the first that names a place in a
// file, or else the last. omc exits 0 even when it failed.
func failure(res *op.Result, what string) error {
	last := "OpenModelica " + what + "; see the log"
	for _, d := range res.Diagnostics {
		if d.Severity != "error" {
			continue
		}
		if d.File != "" {
			return fmt.Errorf("%s:%d: %s", d.File, d.Line, d.Message)
		}
		last = d.Message
	}
	return errors.New(last)
}

type limited struct {
	w    io.Writer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	n := min(len(p), l.left)
	l.left -= n
	if n > 0 {
		if _, err := l.w.Write(p[:n]); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func exportFMU(ctx context.Context, env *op.Env, src modelSource, version, kind, target string) (*op.Result, error) {
	omc, err := env.Tool("omc")
	if err != nil {
		return nil, err
	}
	env.Report(0.1, "compiling "+src.model)
	command := fmt.Sprintf(`setCommandLineOptions("--fmiFlags=s:cvode"); buildModelFMU(%s, version=%s, fmuType=%s, fileNamePrefix="unit")`, src.model, quote(version), quote(kind))
	dir, res, err := build(ctx, env, omc, src, "build-"+slug(target), command)
	if err != nil {
		return res, err
	}
	rel, err := filepath.Rel(env.Work, filepath.Join(dir, "unit.fmu"))
	if err != nil {
		return res, err
	}
	data, err := env.Read(rel, maxFMU)
	if err != nil {
		return res, failure(res, "did not produce an FMU for "+src.model)
	}
	_, err = env.Write(target, data)
	return res, err
}

func runModelica(ctx context.Context, env *op.Env) (*op.Result, error) {
	omc, err := env.Tool("omc")
	if err != nil {
		return nil, err
	}
	var set []override
	var names []string
	if err := errors.Join(env.Decode("set", &set), env.Decode("variables", &names)); err != nil {
		return nil, err
	}
	return simulate(ctx, env, omc, source(env), run{start: env.Float("start"), stop: env.Float("stop"), intervals: env.Int("intervals"),
		tolerance: env.Float("tolerance"), solver: env.Str("solver"), set: set, names: names})
}

type run struct {
	start, stop, tolerance float64
	intervals              int
	solver                 string
	set                    []override
	names                  []string
}

func num(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

func simulate(ctx context.Context, env *op.Env, omc *tools.Tool, src modelSource, r run) (*op.Result, error) {
	if !(r.stop > r.start) {
		return nil, errors.New("the stop time must be after the start time")
	}
	// Without a limit the integrator steps right over a short pulse that comes
	// after a quiet stretch. Only dassl obeys the limit in OpenModelica 1.28.
	longest := (r.stop - r.start) / 1000
	args := []string{"-r=result.csv", "-maxStepSize=" + num(longest)}
	if len(r.set) > 0 {
		var pairs []string
		for _, o := range r.set {
			if !variableRe.MatchString(o.Name) {
				return nil, fmt.Errorf("set: %q is not a variable name", o.Name)
			}
			pairs = append(pairs, o.Name+"="+num(o.Value))
		}
		args = append(args, "-override="+strings.Join(pairs, ","))
	}
	env.Report(0.1, "compiling "+src.model)
	command := fmt.Sprintf(`buildModel(%s, startTime=%s, stopTime=%s, numberOfIntervals=%d, tolerance=%s, method=%s, outputFormat="csv", fileNamePrefix="model")`,
		src.model, num(r.start), num(r.stop), r.intervals, num(r.tolerance), quote(r.solver))
	dir, res, err := build(ctx, env, omc, src, "build", command)
	if err != nil {
		return res, err
	}
	rel := func(name string) string { return ".crimson/build/" + name }
	info, err := env.Read(rel("model_init.xml"), 64<<20)
	if err != nil {
		return res, failure(res, "could not build "+src.model)
	}
	env.Report(0.6, "simulating")
	var log bytes.Buffer
	_, err = env.Exec(ctx, omc, sandbox.Cmd{Path: filepath.Join(dir, "model"), Args: args, Dir: dir, Stdout: &limited{w: &log, left: 4 << 20}})
	if err != nil {
		return res, err
	}
	// A misspelled override only prints a warning and changes nothing.
	if _, rest, bad := strings.Cut(log.String(), "override variable name not found in model: "); bad {
		name, _, _ := strings.Cut(rest, "\n")
		return res, fmt.Errorf("set: the model has no variable or parameter called %q", strings.TrimSpace(name))
	}
	data, err := env.Read(rel("result.csv"), 512<<20)
	if err != nil {
		return res, errors.New("the simulation wrote no results; see the log")
	}
	if _, err := env.Write("result.csv", data); err != nil {
		return res, err
	}
	variables, _ := parseDescription(bytes.NewReader(info))
	switch r.solver {
	case "dassl":
		res.Assumptions = append(res.Assumptions, fmt.Sprintf("Changes shorter than %.3g s (a thousandth of the time span) can be missed unless the model marks them as events.", longest))
	case "ida", "cvode":
		res.Assumptions = append(res.Assumptions, "The integrator picks its own steps and can miss a short pulse after a quiet stretch; compare with dassl.")
	}
	return res, report(res, data, variables, r)
}

// report turns a result table (first column time) into plots and metrics.
func report(res *op.Result, data []byte, desc *description, r run) error {
	names := r.names
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil || len(rows) < 2 {
		return errors.New("the result file holds no samples")
	}
	head := rows[0]
	columns := make([][]float64, len(head))
	for _, row := range rows[1:] {
		for i, cell := range row {
			v, err := strconv.ParseFloat(cell, 64)
			if err != nil {
				v = math.NaN()
			}
			columns[i] = append(columns[i], v)
		}
	}
	t := columns[0]
	// terminate() in a model ends the run early and the program still exits 0.
	if end := t[len(t)-1]; !(end >= r.stop-1e-6*(r.stop-r.start)) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("the model ended the simulation at t = %g s, before the stop time of %g s; values \"at the end\" are from then", end, r.stop))
	}
	if len(names) == 0 {
		for i, h := range head[1:] {
			if lo, hi := slices.Min(columns[i+1]), slices.Max(columns[i+1]); lo != hi && !strings.ContainsAny(h, "($") && len(names) < 8 {
				names = append(names, h)
			}
		}
	}
	if len(names) == 0 {
		names = head[1:min(len(head), 9)]
		res.Warnings = append(res.Warnings, "nothing in this model changed during the simulation")
	}
	type group struct {
		unit   string
		series []op.Series
	}
	var groups []*group
	for _, name := range names {
		i := slices.Index(head, name)
		if i < 1 {
			return fmt.Errorf("the model has no variable called %q; it has %s", name, strings.Join(head[1:min(len(head), 40)], ", "))
		}
		unit, text := desc.unit(name)
		y := columns[i]
		last := y[len(y)-1]
		if math.IsNaN(last) || math.IsInf(last, 0) {
			return fmt.Errorf("%s is not finite at the end of the simulation", name)
		}
		if text == "" {
			text = name
		}
		res.Set("final_"+slug(name), op.M(last, unit, text+" at the end"))
		res.Set("min_"+slug(name), op.M(slices.Min(y), unit, "lowest "+name))
		res.Set("max_"+slug(name), op.M(slices.Max(y), unit, "highest "+name))
		g := slices.IndexFunc(groups, func(g *group) bool { return g.unit == unit })
		if g < 0 {
			groups = append(groups, &group{unit: unit})
			g = len(groups) - 1
		}
		groups[g].series = append(groups[g].series, op.Line(name, t, y))
	}
	for _, g := range groups {
		var list []string
		for _, s := range g.series {
			list = append(list, s.Name)
		}
		res.Add(op.PlotView(strings.Join(list, ", "), "time", "s", "", g.unit, g.series...))
	}
	return nil
}
