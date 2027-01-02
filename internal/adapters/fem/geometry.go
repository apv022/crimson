package fem

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/adapters/cad"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	tools.Define(tools.Def{
		ID: "gmsh", Name: "Gmsh", Domain: "fem", Env: "CRIMSON_GMSH", Binaries: []string{"gmsh"},
		VersionArgs: []string{"--version"}, VersionRe: `(\d+\.\d+\.\d+)`,
		License: "GPL-2.0-or-later", Homepage: "https://gmsh.info/",
		Install: map[string]string{"apt": "gmsh", "pacman": "gmsh"},
	})
}

func mm(title string) *schema.Schema { return schema.Qty(title, "mm").Range(1e-3, 1e6) }

func vec3(title, unit string) *schema.Schema {
	s := schema.ArrayOf(title, schema.Qty("", unit).Range(-1e12, 1e12))
	s.MaxItems = 3
	return s
}

func geometryField() schema.Field {
	s := schema.Obj(
		schema.F("shape", schema.Pick("Shape", "box", "cylinder", "tube", "step").Doc("A box has one corner at the origin. A cylinder or tube stands on z = 0 around the z axis.")),
		schema.F("length", mm("Length (x)").With(100.0)),
		schema.F("width", mm("Width (y)").With(10.0)),
		schema.F("height", mm("Height (z)").With(10.0)),
		schema.F("diameter", mm("Diameter")),
		schema.F("inner_diameter", mm("Inner diameter")),
		schema.F("sector", schema.Pick("Sector", "full", "half", "quarter").Doc("Model a half (y >= 0) or a quarter (x, y >= 0) of a cylinder or tube and hold its cut faces for symmetry.")),
		schema.F("file", schema.FilePath("STEP file", ".step", ".stp")),
		schema.F("bonded", schema.Bool("Bond touching solids").Doc("A STEP file with several solids is joined where they touch. All get the same material.")),
	)
	s.Title = "Geometry"
	return schema.F("geometry", s)
}

func meshField() schema.Field {
	refine := schema.Obj(
		schema.F("point", vec3("Centre x, y, z", "mm")),
		schema.F("radius", mm("Radius")),
		schema.F("size", mm("Element size")),
	)
	list := schema.ArrayOf("Finer regions", refine)
	list.MaxItems = 50
	s := schema.Obj(
		schema.F("size", mm("Element size").Doc("Leave empty for a size that gives a few thousand elements.")),
		schema.F("order", schema.Pick("Element order", "2", "1").Doc("2 is a 10-node tetrahedron. 1 is a 4-node tetrahedron, far too stiff in bending unless very fine.")),
		schema.F("structured", schema.Bool("Regular mesh for a box").With(true).Adv()),
		schema.F("per_circle", schema.Int("Elements around a full circle").With(0.0).Range(0, 200).Doc("Refines curved surfaces; 0 uses the element size only.")),
		schema.F("refine", list.Adv()),
		schema.F("max_nodes", schema.Int("Largest mesh, nodes").With(300000.0).Range(100, 5e6).Adv()),
	)
	s.Title = "Mesh"
	return schema.F("mesh", s)
}

// Geometry says what to mesh.
type Geometry struct {
	Shape                                 string
	Length, Width, Height, Diameter, Bore float64
	Sector                                string
	Step                                  []byte // STEP data for shape "step"
	Bonded                                bool
}

// MeshOptions control Gmsh.
type MeshOptions struct {
	Size       float64
	Order      int
	Structured bool
	PerCircle  int
	Refine     []Refine
	MaxNodes   int
}

// Refine asks for smaller elements inside a ball.
type Refine struct {
	Point        [3]float64
	Radius, Size float64
}

func num(m map[string]any, k string) float64 { f, _ := m[k].(float64); return f }

func vecOf(v any, at string, required bool) ([3]float64, error) {
	l, _ := v.([]any)
	var out [3]float64
	if len(l) == 0 && !required {
		return out, nil
	}
	if len(l) != 3 {
		return out, fmt.Errorf("%s needs x, y and z", at)
	}
	for i := range 3 {
		out[i], _ = l[i].(float64)
	}
	return out, nil
}

func parseGeometry(env *op.Env) (*Geometry, error) {
	p, _ := env.Params["geometry"].(map[string]any)
	g := &Geometry{Length: num(p, "length"), Width: num(p, "width"), Height: num(p, "height"), Diameter: num(p, "diameter"), Bore: num(p, "inner_diameter")}
	g.Shape, _ = p["shape"].(string)
	g.Sector, _ = p["sector"].(string)
	g.Bonded, _ = p["bonded"].(bool)
	switch g.Shape {
	case "cylinder", "tube":
		if g.Diameter == 0 {
			return nil, fmt.Errorf("geometry: a %s needs a diameter", g.Shape)
		}
		if g.Shape == "tube" && !(g.Bore > 0 && g.Bore < g.Diameter) {
			return nil, errors.New("geometry: a tube needs an inner_diameter smaller than its diameter")
		}
	case "step":
		rel, _ := p["file"].(string)
		if rel == "" {
			return nil, errors.New("geometry: choose a STEP file")
		}
		path, err := cad.CheckInput(env, rel, ".step", ".stp")
		if err != nil {
			return nil, err
		}
		if g.Step, err = safepath.ReadRegular(path, 256<<20); err != nil {
			return nil, err
		}
	}
	return g, nil
}

func parseMesh(v any) (MeshOptions, error) {
	p, _ := v.(map[string]any)
	o := MeshOptions{Size: num(p, "size"), Order: 2, PerCircle: int(num(p, "per_circle")), MaxNodes: int(num(p, "max_nodes"))}
	if p["order"] == "1" {
		o.Order = 1
	}
	o.Structured, _ = p["structured"].(bool)
	list, _ := p["refine"].([]any)
	for i, x := range list {
		m, _ := x.(map[string]any)
		at := fmt.Sprintf("mesh.refine[%d]", i)
		pt, err := vecOf(m["point"], at+".point", true)
		if err != nil {
			return o, err
		}
		r := Refine{Point: pt, Radius: num(m, "radius"), Size: num(m, "size")}
		if r.Radius == 0 || r.Size == 0 {
			return o, fmt.Errorf("%s needs a radius and a size", at)
		}
		o.Refine = append(o.Refine, r)
	}
	return o, nil
}

func g17(f float64) string { return strconv.FormatFloat(f, 'g', 17, 64) }

// gmshRun runs Gmsh on a script Crimson wrote and returns its messages.
func gmshRun(ctx context.Context, env *op.Env, args ...string) ([]string, error) {
	t, err := env.Tool("gmsh")
	if err != nil {
		return nil, err
	}
	limits := env.Limits
	if env.Limits.MemoryMB == 0 {
		env.Limits.MemoryMB = 16 << 10
	}
	defer func() { env.Limits = limits }()
	var lines []string
	sink := lineSink(func(l string) {
		if len(lines) < 20000 {
			lines = append(lines, l)
		}
	})
	_, err = env.Exec(ctx, t, sandbox.Cmd{Args: append([]string{"-nopopup", "-nt", "1"}, args...), Stdout: sink, Stderr: sink})
	if err != nil {
		return lines, err
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "Error") {
			return lines, errors.New("Gmsh: " + strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(l, "Error"), "   :")))
		}
	}
	return lines, nil
}

type lineSink func(string)

// Write receives whole lines from the sandbox.
func (s lineSink) Write(p []byte) (int, error) {
	s(strings.TrimRight(string(p), "\r\n"))
	return len(p), nil
}

// script writes the geometry part of a Gmsh script. Every value in it is a
// number Crimson formatted or a fixed file name, never text from a user.
func (g *Geometry) script() string {
	var b strings.Builder
	b.WriteString("SetFactory(\"OpenCASCADE\");\nGeometry.OCCTargetUnit = \"MM\";\n")
	angle := map[string]string{"half": ", Pi", "quarter": ", Pi/2"}[g.Sector]
	switch g.Shape {
	case "box":
		fmt.Fprintf(&b, "Box(1) = {0, 0, 0, %s, %s, %s};\n", g17(g.Length), g17(g.Width), g17(g.Height))
	case "cylinder", "tube":
		fmt.Fprintf(&b, "Cylinder(1) = {0, 0, 0, 0, 0, %s, %s%s};\n", g17(g.Height), g17(g.Diameter/2), angle)
		if g.Shape == "tube" {
			fmt.Fprintf(&b, "Cylinder(2) = {0, 0, 0, 0, 0, %s, %s%s};\nBooleanDifference{ Volume{1}; Delete; }{ Volume{2}; Delete; }\n", g17(g.Height), g17(g.Bore/2), angle)
		}
	case "step":
		b.WriteString("s() = ShapeFromFile(\"part.step\");\n")
		if g.Bonded {
			b.WriteString("v() = Volume{:};\nIf (#v() > 1)\nBooleanFragments{ Volume{v()}; Delete; }{}\nEndIf\n")
		}
	}
	return b.String()
}

// Generate meshes the geometry with Gmsh and checks the result.
func (g *Geometry) Generate(ctx context.Context, env *op.Env, o MeshOptions) (*Mesh, []string, error) {
	var warnings []string
	if g.Shape == "step" {
		if _, err := env.Write("part.step", g.Step); err != nil {
			return nil, nil, err
		}
	}
	volume := 0.0
	switch g.Shape {
	case "box":
		volume = g.Length * g.Width * g.Height
	case "cylinder", "tube":
		volume = math.Pi / 4 * (g.Diameter*g.Diameter - g.Bore*g.Bore) * g.Height
		if g.Shape == "cylinder" {
			volume = math.Pi / 4 * g.Diameter * g.Diameter * g.Height
		}
		volume /= map[string]float64{"full": 1, "half": 2, "quarter": 4}[g.Sector]
	case "step":
		// The empty line ends a progress bar that newer versions of Gmsh leave open.
		probe := g.script() + "v() = Volume{:};\nn = #v();\nPrintf(\"\");\nPrintf(\"@@volumes %g\", n);\nFor i In {0:n-1}\nm() = Mass Volume{v(i)};\nPrintf(\"@@volume %.17g\", m(0));\nEndFor\n"
		if _, err := env.Write("probe.geo", []byte(probe)); err != nil {
			return nil, nil, err
		}
		lines, err := gmshRun(ctx, env, "-parse_and_exit", "probe.geo")
		if err != nil {
			return nil, nil, fmt.Errorf("the STEP file could not be read: %w", err)
		}
		n := 0
		for _, l := range lines {
			if rest, ok := strings.CutPrefix(l, "@@volumes "); ok {
				n, _ = strconv.Atoi(strings.TrimSpace(rest))
			} else if rest, ok := strings.CutPrefix(l, "@@volume "); ok {
				v, _ := strconv.ParseFloat(strings.TrimSpace(rest), 64)
				volume += math.Abs(v)
			}
		}
		if n == 0 || !(volume > 0) {
			return nil, nil, errors.New("the STEP file holds no closed solid to mesh")
		}
		if n > 1 && !g.Bonded {
			return nil, nil, fmt.Errorf("the STEP file holds %d separate solids; set geometry.bonded to join them where they touch", n)
		}
		if n > 1 {
			warnings = append(warnings, fmt.Sprintf("%d solids are perfectly bonded where they touch and share one material.", n))
		}
	}
	h := o.Size
	if h == 0 {
		h = math.Cbrt(volume / 2500)
		h, _ = strconv.ParseFloat(strconv.FormatFloat(h, 'g', 2, 64), 64)
	}
	// About 8.5 tetrahedra per h^3 and 1.4 nodes (order 2) or 0.2 (order 1) each.
	perCell := map[int]float64{1: 1.7, 2: 12}[o.Order]
	if est := perCell * volume / (h * h * h); est > 1.5*float64(o.MaxNodes) {
		return nil, nil, fmt.Errorf("an element size of %.3g mm needs about %.2g nodes, more than max_nodes (%d); use a larger size", h, est, o.MaxNodes)
	}

	var s string
	if g.Shape == "box" && o.Structured && len(o.Refine) == 0 {
		cells := func(l float64) int { return max(1, int(math.Round(l/h))) }
		s = fmt.Sprintf("Point(1) = {0, 0, 0};\nExtrude {%s, 0, 0} { Point{1}; Layers{%d}; }\nExtrude {0, %s, 0} { Curve{1}; Layers{%d}; }\ns() = Surface{:};\nExtrude {0, 0, %s} { Surface{s(0)}; Layers{%d}; }\n",
			g17(g.Length), cells(g.Length), g17(g.Width), cells(g.Width), g17(g.Height), cells(g.Height))
	} else {
		s = g.script()
		s += fmt.Sprintf("Mesh.MeshSizeMax = %s;\nMesh.MeshSizeMin = %s;\nMesh.MeshSizeFromPoints = 0;\nMesh.MeshSizeFromCurvature = %d;\n", g17(h), g17(h/1000), o.PerCircle)
		var ids []string
		for i, r := range o.Refine {
			n := i + 1
			s += fmt.Sprintf("Field[%d] = Ball;\nField[%d].XCenter = %s;\nField[%d].YCenter = %s;\nField[%d].ZCenter = %s;\nField[%d].Radius = %s;\nField[%d].Thickness = %s;\nField[%d].VIn = %s;\nField[%d].VOut = %s;\n",
				n, n, g17(r.Point[0]), n, g17(r.Point[1]), n, g17(r.Point[2]), n, g17(r.Radius), n, g17(r.Radius), n, g17(r.Size), n, g17(h))
			ids = append(ids, strconv.Itoa(n))
		}
		if len(ids) > 0 {
			n := len(ids) + 1
			s += fmt.Sprintf("Field[%d] = Min;\nField[%d].FieldsList = {%s};\nBackground Field = %d;\n", n, n, strings.Join(ids, ", "), n)
		}
	}
	s += fmt.Sprintf("Mesh.ElementOrder = %d;\nMesh.HighOrderOptimize = %d;\nMesh.SaveAll = 1;\nMesh.Binary = 0;\n", o.Order, o.Order-1)
	if _, err := env.Write("model.geo", []byte(s)); err != nil {
		return nil, nil, err
	}
	env.Report(0.1, "meshing")
	if _, err := gmshRun(ctx, env, "-3", "-format", "msh22", "-o", "mesh.msh", "model.geo"); err != nil {
		return nil, nil, err
	}
	m, err := loadMesh(env, "mesh.msh")
	if err != nil {
		return nil, nil, err
	}
	if len(m.Tets) == 0 {
		return nil, nil, errors.New("Gmsh made no volume elements")
	}
	if len(m.Nodes) > o.MaxNodes {
		return nil, nil, fmt.Errorf("the mesh has %d nodes, more than max_nodes (%d); use a larger size", len(m.Nodes), o.MaxNodes)
	}
	m.Size = h
	if d := math.Abs(m.Volume-volume) / volume; d > 0.02 {
		warnings = append(warnings, fmt.Sprintf("The mesh volume differs from the geometry by %.1f %%; use smaller elements on curved faces.", 100*d))
	}
	if m.MinQuality < 0.05 {
		warnings = append(warnings, fmt.Sprintf("The worst element is badly shaped (quality %.3f of 1); results near it are doubtful.", m.MinQuality))
	}
	return m, warnings, nil
}
