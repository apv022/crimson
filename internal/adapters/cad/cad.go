// Package cad builds, assembles and measures solids with FreeCAD's
// OpenCASCADE kernel, renders OpenSCAD programs and measures STL meshes.
// Lengths are millimetres and densities kg/m^3 throughout.
package cad

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

const domain = "cad"

var sizeMetrics = []op.MetricDoc{
	{Name: "size_x", Unit: "mm", Description: "Bounding box along x (also size_y, size_z; min_x, min_y, min_z give its corner)"},
	{Name: "volume", Unit: "mm^3", Description: "Volume"},
	{Name: "area", Unit: "mm^2", Description: "Surface area"},
	{Name: "mass", Unit: "kg", Description: "Volume times density"},
	{Name: "com_x", Unit: "mm", Description: "Centre of mass (also com_y, com_z)"},
	{Name: "ixx", Unit: "kg*mm^2", Description: "Inertia about the centre of mass (also iyy, izz, ixy, ixz, iyz as matrix elements)"},
}

var holeMetrics = []op.MetricDoc{
	{Name: "holes", Description: "Full round holes found on the finished solid"},
	{Name: "hole_diameter_min", Unit: "mm", Description: "Smallest hole diameter, measured (also hole_diameter_max)"},
	{Name: "hole_pitch_min", Unit: "mm", Description: "Smallest distance between parallel hole axes"},
	{Name: "fillet_radius_min", Unit: "mm", Description: "Smallest inside radius, measured"},
	{Name: "valid", Description: "1 when the kernel's topology check passes"},
}

func docs(more ...op.MetricDoc) []op.MetricDoc {
	return append(append([]op.MetricDoc{}, sizeMetrics...), more...)
}

const maxLength = 1e6 // mm

func length(title string) *schema.Schema { return schema.Qty(title, "mm").Pos().Range(1e-3, maxLength) }

// Vec is a schema for x, y, z.
func Vec(title, unit string) *schema.Schema {
	s := schema.ArrayOf(title, schema.Qty("", unit).Range(-maxLength, maxLength))
	s.MaxItems = 3
	return s
}

func density() *schema.Schema {
	return schema.Qty("Density", "kg/m^3").With(7850.0).Pos().Doc("Uniform. 7850 is plain steel; aluminium 6061 is about 2700.")
}

func tolerance() *schema.Schema {
	return schema.Qty("Mesh tolerance", "mm").With(0.1).Range(1e-3, 100).Doc("Largest distance between the exported triangles and the true surface.").Adv()
}

// BracketFields are the parameters of the mounting bracket, shared with the
// bracket stress study.
func BracketFields() []schema.Field {
	return []schema.Field{
		schema.F("base_length", length("Base length").With(60.0).Doc("Along x, from the outer face of the wall.")),
		schema.F("width", length("Width").With(50.0).Doc("Along y.")),
		schema.F("wall_height", length("Wall height").With(50.0).Doc("Along z, from the bottom of the base.")),
		schema.F("thickness", length("Thickness").With(5.0)),
		schema.F("fillet_radius", schema.Qty("Inside fillet radius", "mm").With(6.0).Range(0, maxLength)),
		schema.F("base_holes", schema.Int("Base holes").With(2.0).Range(0, 20)),
		schema.F("base_hole_diameter", length("Base hole diameter").With(6.6).Doc("6.6 mm is the medium clearance hole for M6 (ISO 273).")),
		schema.F("base_hole_offset", length("Base hole offset").With(40.0).Doc("From the outer face of the wall to the hole centres.")),
		schema.F("base_hole_pitch", length("Base hole pitch").With(25.0).Doc("Between hole centres, across the width.")),
		schema.F("wall_holes", schema.Int("Wall holes").With(2.0).Range(0, 20)),
		schema.F("wall_hole_diameter", length("Wall hole diameter").With(6.6)),
		schema.F("wall_hole_height", length("Wall hole height").With(35.0).Doc("From the bottom of the base to the hole centres.")),
		schema.F("wall_hole_pitch", length("Wall hole pitch").With(25.0)),
	}
}

// Bracket is a validated mounting bracket.
type Bracket struct {
	BaseLength, Width, WallHeight, Thickness, Fillet float64
	BaseDiameter, WallDiameter                       float64
	BaseCenters                                      [][2]float64 // x, y
	WallCenters                                      [][2]float64 // y, z
}

// NewBracket checks that the holes and the fillet fit.
func NewBracket(p map[string]any) (*Bracket, error) {
	f := func(k string) float64 { v, _ := p[k].(float64); return v }
	b := &Bracket{BaseLength: f("base_length"), Width: f("width"), WallHeight: f("wall_height"), Thickness: f("thickness"), Fillet: f("fillet_radius"),
		BaseDiameter: f("base_hole_diameter"), WallDiameter: f("wall_hole_diameter")}
	if b.BaseLength <= b.Thickness+b.Fillet {
		return nil, fmt.Errorf("base_length must be more than the thickness plus the fillet radius (%g mm)", b.Thickness+b.Fillet)
	}
	if b.WallHeight <= b.Thickness+b.Fillet {
		return nil, fmt.Errorf("wall_height must be more than the thickness plus the fillet radius (%g mm)", b.Thickness+b.Fillet)
	}
	row := func(name string, n int, d, along, end, pitch float64) ([]float64, error) {
		if n == 0 {
			return nil, nil
		}
		if along-d/2 <= b.Thickness+b.Fillet {
			return nil, fmt.Errorf("the %s holes cut into the corner: put them more than %g mm out", name, b.Thickness+b.Fillet+d/2)
		}
		if along+d/2 >= end {
			return nil, fmt.Errorf("the %s holes break through the end of the %s", name, name)
		}
		if n > 1 && pitch <= d {
			return nil, fmt.Errorf("%s_hole_pitch must be more than the hole diameter", name)
		}
		var ys []float64
		for i := range n {
			ys = append(ys, b.Width/2+(float64(i)-float64(n-1)/2)*pitch)
		}
		if ys[0]-d/2 <= 0 {
			return nil, fmt.Errorf("%d %s holes at a pitch of %g mm do not fit in a width of %g mm", n, name, pitch, b.Width)
		}
		return ys, nil
	}
	ys, err := row("base", int(f("base_holes")), b.BaseDiameter, f("base_hole_offset"), b.BaseLength, f("base_hole_pitch"))
	if err != nil {
		return nil, err
	}
	for _, y := range ys {
		b.BaseCenters = append(b.BaseCenters, [2]float64{f("base_hole_offset"), y})
	}
	if ys, err = row("wall", int(f("wall_holes")), b.WallDiameter, f("wall_hole_height"), b.WallHeight, f("wall_hole_pitch")); err != nil {
		return nil, err
	}
	for _, y := range ys {
		b.WallCenters = append(b.WallCenters, [2]float64{y, f("wall_hole_height")})
	}
	return b, nil
}

// Volume is the exact volume from the dimensions, used as an independent
// check on the solid.
func (b *Bracket) Volume() float64 {
	area := b.BaseLength*b.Thickness + (b.WallHeight-b.Thickness)*b.Thickness + b.Fillet*b.Fillet*(1-math.Pi/4)
	holes := float64(len(b.BaseCenters))*b.BaseDiameter*b.BaseDiameter + float64(len(b.WallCenters))*b.WallDiameter*b.WallDiameter
	return area*b.Width - holes*math.Pi/4*b.Thickness
}

// Build makes the bracket and writes bracket.step, .stl and .glb into the
// working folder.
func (b *Bracket) Build(ctx context.Context, env *op.Env, density, tolerance float64) (*op.Result, error) {
	res, err := RunFreeCAD(ctx, env, "bracket", map[string]any{
		"base_length": b.BaseLength, "width": b.Width, "wall_height": b.WallHeight, "thickness": b.Thickness, "fillet_radius": b.Fillet,
		"base_hole_diameter": b.BaseDiameter, "wall_hole_diameter": b.WallDiameter,
		"base_centers": nonNil(b.BaseCenters), "wall_centers": nonNil(b.WallCenters), "density": density, "tolerance": tolerance,
	})
	if err != nil {
		return nil, err
	}
	want := b.Volume()
	diff := math.Abs(float64(res.Metrics["volume"].Value)-want) / want
	res.Set("volume_error", op.M(diff, "", "relative difference between the solid's volume and the volume worked out from the dimensions"))
	if diff > 1e-6 {
		return res, fmt.Errorf("the solid's volume differs from the one worked out from the dimensions by %.2g %%", diff*100)
	}
	return res, nil
}

func nonNil(v [][2]float64) [][2]float64 {
	if v == nil {
		return [][2]float64{}
	}
	return v
}

func shapeFields() []schema.Field {
	return []schema.Field{
		schema.F("kind", schema.Pick("Kind", "box", "cylinder", "tube", "sphere", "cone", "step")),
		schema.F("width", length("Width (x)")),
		schema.F("depth", length("Depth (y)")),
		schema.F("height", length("Height (z)")),
		schema.F("diameter", length("Diameter")),
		schema.F("inner_diameter", length("Inner diameter").Doc("For a tube.")),
		schema.F("top_diameter", schema.Qty("Top diameter", "mm").Range(0, maxLength).Doc("For a cone; 0 is a point.")),
		schema.F("file", schema.FilePath("STEP file", ".step", ".stp")),
		schema.F("anchor", schema.Pick("Anchor", "center", "base", "corner").Doc("The point of the primitive that goes to its position: its centre, the middle of its bottom, or its lowest x, y, z corner. A STEP part keeps its own origin.")),
		schema.F("position", Vec("Position x, y, z", "mm")),
		schema.F("rotation", Vec("Rotation about x, y, z", "deg").Doc("Turned about the fixed x, then y, then z axis, around the anchor.")),
	}
}

func object(s *schema.Schema, title string) *schema.Schema { s.Title = title; return s }

var nameRe = regexp.MustCompile(`^[\pL\pN][\pL\pN ._()/+-]{0,79}$`)

// shapes checks a list of primitives and fills in what the script expects.
func shapes(env *op.Env, param string) ([]map[string]any, error) {
	list, _ := env.Params[param].([]any)
	if len(list) == 0 {
		return nil, fmt.Errorf("%s: add at least one", param)
	}
	need := map[string][]string{"box": {"width", "depth", "height"}, "cylinder": {"diameter", "height"}, "tube": {"diameter", "inner_diameter", "height"},
		"sphere": {"diameter"}, "cone": {"diameter", "height"}, "step": {"file"}}
	out := make([]map[string]any, 0, len(list))
	for i, x := range list {
		src, _ := x.(map[string]any)
		p := map[string]any{}
		for k, v := range src {
			p[k] = v
		}
		at := fmt.Sprintf("%s[%d]", param, i)
		kind, _ := p["kind"].(string)
		for _, k := range need[kind] {
			if p[k] == nil || p[k] == "" {
				return nil, fmt.Errorf("%s: a %s needs %s", at, kind, k)
			}
		}
		if kind == "tube" && p["inner_diameter"].(float64) >= p["diameter"].(float64) {
			return nil, fmt.Errorf("%s: the inner diameter must be smaller than the diameter", at)
		}
		if top, ok := p["top_diameter"].(float64); kind == "cone" && ok && top == p["diameter"].(float64) {
			return nil, fmt.Errorf("%s: a cone with equal diameters is a cylinder; use kind cylinder", at)
		}
		if kind == "step" {
			path, err := CheckInput(env, p["file"].(string), ".step", ".stp")
			if err != nil {
				return nil, fmt.Errorf("%s: %w", at, err)
			}
			p["file"] = path
		}
		for _, k := range []string{"position", "rotation"} {
			v, _ := p[k].([]any)
			if len(v) == 0 {
				v = []any{0.0, 0.0, 0.0}
			}
			if len(v) != 3 {
				return nil, fmt.Errorf("%s: %s needs x, y and z", at, k)
			}
			p[k] = v
		}
		out = append(out, p)
	}
	return out, nil
}

func init() {
	op.Register(op.Func{S: op.Spec{
		ID: "cad.bracket", Domain: domain, Title: "Mounting bracket", Timeout: 10 * time.Minute,
		Summary: "An L-shaped bracket with a filleted corner and rows of holes, built from its dimensions, measured and exported as STEP, STL and glTF.",
		Needs:   []string{"freecad"},
		Params:  schema.Obj(append(BracketFields(), schema.F("density", density()), schema.F("tolerance", tolerance()))...),
		Metrics: docs(append(append([]op.MetricDoc{}, holeMetrics...),
			op.MetricDoc{Name: "base_hole_diameter", Unit: "mm", Description: "Base hole diameter measured on the solid (also wall_hole_diameter)"},
			op.MetricDoc{Name: "edge_distance_ratio", Description: "Smallest hole-centre-to-edge distance over the hole diameter"},
			op.MetricDoc{Name: "volume_error", Description: "Relative difference from the volume worked out by hand from the dimensions"})...),
		Assumptions: []string{"Uniform density.", "Sharp outside corners; no bend allowance or draft."},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		b, err := NewBracket(env.Params)
		if err != nil {
			return nil, err
		}
		return b.Build(ctx, env, env.Float("density"), env.Float("tolerance"))
	}})

	feature := schema.Obj(append([]schema.Field{schema.F("operation", schema.Pick("Operation", "add", "cut", "intersect").Doc("How it changes the part so far. The first feature starts the part."))}, shapeFields()...)...)
	features := schema.ArrayOf("Features", object(feature, "Feature")).Doc("Applied in order.").With([]any{
		map[string]any{"kind": "box", "width": 40.0, "depth": 30.0, "height": 10.0},
		map[string]any{"operation": "cut", "kind": "cylinder", "diameter": 12.0, "height": 20.0},
	})
	features.MaxItems = 200
	op.Register(op.Func{S: op.Spec{
		ID: "cad.part", Domain: domain, Title: "Part from primitives", Timeout: 10 * time.Minute,
		Summary: "One part made by adding, cutting and intersecting boxes, cylinders, tubes, spheres, cones and STEP files, with an optional edge fillet.",
		Needs:   []string{"freecad"},
		Params: schema.Obj(
			schema.R("features", features),
			schema.F("fillet_radius", schema.Qty("Fillet radius", "mm").With(0.0).Range(0, maxLength)),
			schema.F("fillet_edges", schema.Pick("Fillet edges", "vertical", "all").Doc("Vertical edges run along z.")),
			schema.F("density", density()), schema.F("tolerance", tolerance()),
		),
		Metrics:     docs(holeMetrics...),
		Assumptions: []string{"Uniform density."},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		fs, err := shapes(env, "features")
		if err != nil {
			return nil, err
		}
		return RunFreeCAD(ctx, env, "part", map[string]any{"features": fs, "fillet_radius": env.Float("fillet_radius"), "fillet_edges": env.Str("fillet_edges"),
			"density": env.Float("density"), "tolerance": env.Float("tolerance")})
	}})

	part := schema.Obj(append(append([]schema.Field{schema.F("name", schema.Str("Name"))}, shapeFields()...), schema.F("density", density()))...)
	parts := schema.ArrayOf("Parts", object(part, "Part")).With([]any{
		map[string]any{"name": "Plate", "kind": "box", "width": 60.0, "depth": 40.0, "height": 5.0, "anchor": "base"},
		map[string]any{"name": "Post", "kind": "cylinder", "diameter": 12.0, "height": 30.0, "anchor": "base", "position": []any{0.0, 0.0, 5.0}},
	})
	parts.MaxItems = 100
	op.Register(op.Func{S: op.Spec{
		ID: "cad.assembly", Domain: domain, Title: "Assembly", Timeout: 20 * time.Minute,
		Summary: "Parts placed by position and rotation: total mass, centre of mass and inertia, and an interference and clearance check of every pair.",
		Needs:   []string{"freecad"},
		Params: schema.Obj(
			schema.R("parts", parts),
			schema.F("interference_tolerance", schema.Qty("Ignore overlaps below", "mm^3").With(0.001).AtLeast(0).Adv()),
			schema.F("tolerance", tolerance()),
		),
		Metrics: docs(op.MetricDoc{Name: "interferences", Description: "Pairs of parts that overlap"},
			op.MetricDoc{Name: "interference_volume", Unit: "mm^3", Description: "Summed overlap volume"},
			op.MetricDoc{Name: "clearance_min", Unit: "mm", Description: "Smallest gap between any two parts"}),
		Assumptions: []string{"Rigid parts at fixed positions; no mates or motion.", "Overlapping volume counts in the mass of both parts."},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		ps, err := shapes(env, "parts")
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for i, p := range ps {
			name, _ := p["name"].(string)
			if name == "" {
				name = fmt.Sprintf("Part %d", i+1)
			}
			if !nameRe.MatchString(name) {
				return nil, fmt.Errorf("parts[%d]: name %q: use up to 80 letters, digits, spaces and . _ ( ) / + -", i, name)
			}
			if seen[name] {
				return nil, fmt.Errorf("two parts are called %q", name)
			}
			seen[name], p["name"] = true, name
		}
		return RunFreeCAD(ctx, env, "assembly", map[string]any{"parts": ps, "interference_tolerance": env.Float("interference_tolerance"), "tolerance": env.Float("tolerance")})
	}})

	op.Register(op.Func{S: op.Spec{
		ID: "cad.measure", Domain: domain, Title: "Measure a STEP file", Timeout: 20 * time.Minute,
		Summary: "Bounding box, volume, area, mass, inertia, holes and fillets of a STEP file, with optional conversion to STL and glTF.",
		Needs:   []string{"freecad"},
		Params: schema.Obj(
			schema.R("file", schema.FilePath("STEP file", ".step", ".stp")),
			schema.F("density", density()),
			schema.F("convert", schema.Bool("Convert to STL and glTF").With(true)),
			schema.F("tolerance", tolerance()),
		),
		Metrics:     docs(holeMetrics...),
		Assumptions: []string{"Lengths are read in the file's own unit and shown in mm.", "Uniform density."},
	}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		file, err := CheckInput(env, env.Str("file"), ".step", ".stp")
		if err != nil {
			return nil, err
		}
		return RunFreeCAD(ctx, env, "measure", map[string]any{"file": file, "density": env.Float("density"), "convert": env.Bool("convert"), "tolerance": env.Float("tolerance")})
	}})

	op.Register(op.Func{S: op.Spec{
		ID: "cad.measure_mesh", Domain: domain, Title: "Measure an STL file", Timeout: 10 * time.Minute,
		Summary: "Bounding box, volume, area, mass, inertia and watertightness of an STL mesh. Needs no external program.",
		Params: schema.Obj(
			schema.R("file", schema.FilePath("STL file", ".stl")),
			schema.F("unit", schema.Pick("Unit of the file", "mm", "cm", "m", "in").Doc("STL files do not say which unit they use.")),
			schema.F("density", density()),
		),
		Metrics:     docs(meshMetrics...),
		Assumptions: []string{"Flat triangles: a curved surface measures slightly small.", "Uniform density."},
	}, F: measureMesh})

	op.Register(op.Func{S: op.Spec{
		ID: "cad.openscad", Domain: domain, Title: "Render an OpenSCAD program", Risk: op.Code, Timeout: 20 * time.Minute,
		Summary: "Runs a .scad program, exports STL and measures the mesh. The program is code: it can read files and use unlimited computing.",
		Needs:   []string{"openscad"},
		Params: schema.Obj(
			schema.R("file", schema.FilePath("OpenSCAD file", ".scad")),
			schema.F("variables", (&schema.Schema{Type: schema.Object, Title: "Variables"}).OpenObj().Doc("Numbers, true/false or text that replace top-level variables of the program.")),
			schema.F("density", density()),
		),
		Metrics:     docs(meshMetrics...),
		Assumptions: []string{"OpenSCAD numbers are taken as mm.", "Curved surfaces are polygons set by $fn, $fa and $fs."},
	}, F: openSCAD})
}
