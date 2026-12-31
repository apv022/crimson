package systems

import (
	"archive/zip"
	"context"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

//go:embed fmu.py
var fmuScript string

const (
	maxFMU         = 512 << 20
	maxDescription = 32 << 20
	maxEntries     = 20_000
	maxVariables   = 2000 // rows in the table; the counts cover all of them
)

var fmuMetrics = []op.MetricDoc{{Name: "variables", Description: "number of variables"}, {Name: "inputs", Description: "number of inputs"},
	{Name: "outputs", Description: "number of outputs"}, {Name: "parameters", Description: "number of parameters"},
	{Name: "fmi_version", Description: "FMI version (text)"}, {Name: "platforms", Description: "platforms with a binary (text)"}}

func init() {
	fmuFile := func() *schema.Schema { return schema.FilePath("FMU", ".fmu") }
	op.Register(op.Func{S: op.Spec{
		ID: "systems.fmu-info", Domain: domain, Title: "Inspect an FMU",
		Summary:     "List the variables, units and platforms of a Functional Mock-up Unit without running it.",
		Params:      schema.Obj(schema.R("file", fmuFile())),
		Metrics:     fmuMetrics,
		Assumptions: []string{"Only modelDescription.xml and the archive's file names are read; no code of the FMU runs."},
	}, F: func(_ context.Context, env *op.Env) (*op.Result, error) {
		p, err := env.Input("file")
		if err != nil {
			return nil, err
		}
		return describe(p)
	}})

	tolerance := schema.Num("Relative tolerance").Range(1e-14, 1e-1).With(1e-8)
	op.Register(op.Func{S: op.Spec{
		ID: "systems.fmu-simulate", Domain: domain, Title: "Simulate an FMU", Needs: []string{"python:fmpy"}, Risk: op.Code, Timeout: 15 * time.Minute,
		Summary: "Run one FMU (co-simulation or model exchange) with FMPy, with constant inputs.",
		Params: schema.Obj(
			schema.R("file", fmuFile()),
			schema.F("kind", schema.Pick("Interface", "auto", "cs", "me")),
			schema.F("stop", schema.Qty("Stop time", "s").Pos().With("1 s")),
			schema.F("dt", schema.Qty("Output step", "s").Pos().With("0.01 s")),
			schema.F("tolerance", tolerance),
			schema.F("set", overrides("Parameters, inputs and start values")),
			schema.F("variables", schema.ArrayOf("Variables to report", schema.Str("Name")).With([]any{}).Doc("Empty: the outputs.")),
		),
		Metrics: []op.MetricDoc{{Name: "final_<variable>", Description: "value at the stop time; also min_ and max_"}},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		return python(ctx, env, "simulate", env.Params)
	}})

	op.Register(op.Func{S: op.Spec{
		ID: "systems.co-simulation", Domain: domain, Title: "Co-simulation", Needs: []string{"python:fmpy"}, Risk: op.Code, Timeout: 15 * time.Minute,
		Summary: "Couple FMUs (or Modelica models, exported on the way) and step them together at a fixed communication step.",
		Params: schema.Obj(
			schema.R("components", schema.ArrayOf("Components", schema.Obj(
				schema.R("name", schema.Str("Name")),
				schema.R("file", schema.FilePath("FMU or Modelica file", ".fmu", ".mo")),
				schema.F("model", schema.Str("Modelica model").Doc("Class name, for a .mo file.")),
				schema.F("set", overrides("Parameters, inputs and start values")),
			))),
			schema.F("connections", schema.ArrayOf("Connections", schema.Obj(
				schema.R("from", schema.Str("Output").Doc("component.variable")),
				schema.R("to", schema.Str("Input").Doc("component.variable")),
			)).With([]any{})),
			schema.F("stop", schema.Qty("Stop time", "s").Pos().With("1 s")),
			schema.F("step", schema.Qty("Communication step", "s").Pos().With("0.01 s")),
			schema.F("method", schema.Pick("Coupling", "gauss-seidel", "jacobi").Doc("Gauss-Seidel steps the components in order and passes new values on at once; Jacobi steps them all with the old values.")),
			schema.F("tolerance", tolerance),
			schema.F("variables", schema.ArrayOf("Variables to report", schema.Str("component.variable")).With([]any{}).Doc("Empty: all outputs.")),
		),
		Metrics:     []op.MetricDoc{{Name: "final_<component>_<variable>", Description: "value at the stop time; also min_ and max_"}, {Name: "steps", Description: "communication steps taken"}},
		Assumptions: []string{"Inputs are held constant within a communication step, so the coupling error falls in proportion to the step. Sweep the step to see it."},
	}, F: coSimulate})
}

func python(ctx context.Context, env *op.Env, mode string, params map[string]any) (*op.Result, error) {
	py, err := env.Python("fmpy")
	if err != nil {
		return nil, err
	}
	return env.Script(ctx, py, "fmu", fmuScript, nil, map[string]any{"mode": mode, "params": params})
}

func coSimulate(ctx context.Context, env *op.Env) (*op.Result, error) {
	var parts []map[string]any
	if err := env.Decode("components", &parts); err != nil {
		return nil, err
	}
	if len(parts) == 0 || len(parts) > 32 {
		return nil, errors.New("a co-simulation needs 1 to 32 components")
	}
	built := map[string]string{} // file and model to FMU, so instances share one
	for _, c := range parts {
		file, _ := c["file"].(string)
		if !strings.HasSuffix(strings.ToLower(file), ".mo") {
			continue
		}
		model, _ := c["model"].(string)
		if model == "" {
			return nil, fmt.Errorf("component %v: name the model in %s", c["name"], file)
		}
		key := file + "\x00" + model
		if built[key] == "" {
			target := fmt.Sprintf("fmu/%s-%d.fmu", slug(model), len(built)+1)
			if res, err := exportFMU(ctx, env, modelSource{file: file, model: model}, "2.0", "cs", target); err != nil {
				return res, err
			}
			built[key] = target
		}
		c["file"] = built[key]
	}
	params := map[string]any{}
	for k, v := range env.Params {
		params[k] = v
	}
	params["components"] = parts
	return python(ctx, env, "couple", params)
}

// description is what modelDescription.xml says, for FMI 1 to 3.
type description struct {
	fmi, name, tool, text string
	kinds                 []string
	variables             []variable
	types                 map[string]string // declared type to unit
}

type variable struct {
	name, kind, causality, variability, start, unit, declared, text string
}

func (d *description) unit(name string) (unit, text string) {
	if d != nil {
		for _, v := range d.variables {
			if v.name == name {
				return displayUnit(v.unit), v.text
			}
		}
	}
	return "", ""
}

// displayUnit rewrites Modelica's unit syntax ("N.m", "Ohm", "kg.m2/s") into
// the form Crimson's units use.
func displayUnit(u string) string {
	if u == "1" || u == "" {
		return ""
	}
	num, den, div := strings.Cut(u, "/")
	fix := func(s string) string {
		parts := strings.Split(strings.Trim(s, "()"), ".")
		for i, p := range parts {
			if n := strings.IndexAny(p, "-0123456789"); n > 0 {
				p = p[:n] + "^" + p[n:]
			}
			parts[i] = strings.ReplaceAll(p, "Ohm", "ohm")
		}
		return strings.Join(parts, "*")
	}
	if !div {
		return fix(num)
	}
	d := fix(den)
	if strings.Contains(d, "*") {
		d = "(" + d + ")"
	}
	return fix(num) + "/" + d
}

var valueKinds = []string{"Real", "Integer", "Boolean", "String", "Enumeration", "Float32", "Float64", "Int8", "UInt8", "Int16", "UInt16", "Int32", "UInt32", "Int64", "UInt64", "Binary", "Clock"}

// parseDescription reads the XML as a stream. Go's decoder knows no external
// entities, so a description cannot pull in other files.
func parseDescription(r io.Reader) (*description, error) {
	dec := xml.NewDecoder(io.LimitReader(r, maxDescription))
	dec.CharsetReader = func(charset string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(charset) {
		case "utf-8", "us-ascii":
			return in, nil
		case "iso-8859-1", "latin1", "windows-1252":
			return &latin1{in: in}, nil
		}
		return nil, fmt.Errorf("unsupported character set %q", charset)
	}
	d := &description{types: map[string]string{}}
	var path []string
	typeName := ""
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("modelDescription.xml: %w", err)
		}
		if _, ok := tok.(xml.EndElement); ok {
			path = path[:len(path)-1]
			continue
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		at := map[string]string{}
		for _, a := range el.Attr {
			at[a.Name.Local] = a.Value
		}
		tag := el.Name.Local
		path = append(path, tag)
		parent := ""
		if len(path) > 1 {
			parent = path[len(path)-2]
		}
		switch {
		case len(path) == 1:
			if tag != "fmiModelDescription" {
				return nil, errors.New("modelDescription.xml does not describe an FMU")
			}
			d.fmi, d.name, d.tool, d.text = at["fmiVersion"], at["modelName"], at["generationTool"], at["description"]
		case len(path) == 2 && (tag == "CoSimulation" || tag == "ModelExchange" || tag == "ScheduledExecution"):
			d.kinds = append(d.kinds, tag)
		case tag == "SimpleType" || tag == "Type" && parent == "TypeDefinitions":
			typeName = at["name"]
		case parent == "SimpleType" || parent == "Type":
			d.types[typeName] = at["unit"]
		case parent == "TypeDefinitions":
			d.types[at["name"]] = at["unit"]
		case tag == "ScalarVariable":
			d.variables = append(d.variables, variable{name: at["name"], causality: at["causality"], variability: at["variability"], text: at["description"]})
		case parent == "ScalarVariable" && slices.Contains(valueKinds, tag):
			v := &d.variables[len(d.variables)-1]
			v.kind, v.start, v.unit, v.declared = tag, at["start"], at["unit"], at["declaredType"]
		case parent == "ModelVariables" && slices.Contains(valueKinds, tag): // FMI 3
			d.variables = append(d.variables, variable{name: at["name"], kind: tag, causality: at["causality"], variability: at["variability"],
				start: at["start"], unit: at["unit"], declared: at["declaredType"], text: at["description"]})
		}
	}
	if len(path) != 0 || d.fmi == "" {
		return nil, errors.New("modelDescription.xml is incomplete")
	}
	for i := range d.variables {
		if v := &d.variables[i]; v.unit == "" {
			v.unit = d.types[v.declared]
		}
	}
	return d, nil
}

type latin1 struct{ in io.Reader }

func (l *latin1) Read(p []byte) (int, error) {
	if len(p) < 2 {
		return 0, io.ErrShortBuffer
	}
	buf := make([]byte, len(p)/2)
	n, err := l.in.Read(buf)
	out := p[:0]
	for _, b := range buf[:n] {
		out = append(out, string(rune(b))...)
	}
	return len(out), err
}

// describe opens the archive and reports its description.
func describe(path string) (*op.Result, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("not an FMU: %w", err)
	}
	defer z.Close()
	if len(z.File) > maxEntries {
		return nil, fmt.Errorf("the archive holds more than %d files", maxEntries)
	}
	var d *description
	var platforms []string
	var size uint64
	for _, f := range z.File {
		size += f.UncompressedSize64
		if rest, ok := strings.CutPrefix(f.Name, "binaries/"); ok {
			if p, file, _ := strings.Cut(rest, "/"); file != "" && !slices.Contains(platforms, p) {
				platforms = append(platforms, p)
			}
		}
		if f.Name != "modelDescription.xml" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		d, err = parseDescription(r)
		r.Close()
		if err != nil {
			return nil, err
		}
	}
	if d == nil {
		return nil, errors.New("not an FMU: the archive has no modelDescription.xml")
	}
	res := &op.Result{}
	count := map[string]int{}
	var rows [][]any
	for _, v := range d.variables {
		count[v.causality]++
		if len(rows) < maxVariables {
			rows = append(rows, []any{v.name, v.causality, v.variability, v.kind, v.start, v.unit, v.text})
		}
	}
	if len(d.variables) > len(rows) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("the table shows the first %d of %d variables", len(rows), len(d.variables)))
	}
	text := func(name, value, about string) { res.Set(name, op.Metric{Text: value, Description: about}) }
	res.Set("variables", op.M(float64(len(d.variables)), "", "number of variables"))
	res.Set("inputs", op.M(float64(count["input"]), "", "number of inputs"))
	res.Set("outputs", op.M(float64(count["output"]), "", "number of outputs"))
	res.Set("parameters", op.M(float64(count["parameter"]+count["structuralParameter"]), "", "number of parameters"))
	slices.Sort(platforms)
	text("fmi_version", d.fmi, "FMI version")
	text("platforms", strings.Join(platforms, ", "), "platforms with a binary")
	if len(platforms) == 0 {
		res.Warnings = append(res.Warnings, "the FMU holds no binaries, so it must be compiled from its sources before it can run")
	}
	cols := func(names ...string) (out []op.Column) {
		for _, n := range names {
			out = append(out, op.Column{Name: n})
		}
		return out
	}
	res.Add(op.TableView("FMU", cols("property", "value"), [][]any{{"model", d.name}, {"description", d.text}, {"FMI version", d.fmi},
		{"interfaces", strings.Join(d.kinds, ", ")}, {"platforms", strings.Join(platforms, ", ")}, {"generated by", d.tool},
		{"files", len(z.File)}, {"unpacked bytes", size}}),
		op.TableView("Variables", cols("name", "causality", "variability", "type", "start", "unit", "description"), rows))
	return res, nil
}
