package op

import "github.com/apv022/crimson/internal/jsonx"

// Result is what an operation produced. Views are what the workbench draws;
// Metrics are what checks, sweeps and comparisons use; files left in the work
// folder become downloadable artifacts.
type Result struct {
	Metrics     map[string]Metric `json:"metrics,omitempty"`
	Views       []View            `json:"views,omitempty"`
	Warnings    []string          `json:"warnings,omitempty"`
	Assumptions []string          `json:"assumptions,omitempty"`
	Diagnostics []Diagnostic      `json:"diagnostics,omitempty"`
}

// Metric is one named scalar (or short text) with its unit.
type Metric struct {
	Value       jsonx.Float `json:"value"`
	Unit        string      `json:"unit,omitempty"`
	Text        string      `json:"text,omitempty"`
	Description string      `json:"description,omitempty"`
}

// Diagnostic points at a problem, ideally in a file.
type Diagnostic struct {
	Severity string `json:"severity"` // error, warning, info
	Message  string `json:"message"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
}

// View kinds.
const (
	ViewPlot  = "plot"
	ViewTable = "table"
	ViewMesh  = "mesh"  // 3D triangles with optional per-vertex scalar fields
	ViewField = "field" // values on a regular 2D grid
	ViewAnim  = "anim"  // 2D shapes moving over time
	ViewImage = "image" // a file in the work folder
	ViewText  = "text"  // inline text, or a file in the work folder
	ViewScene = "scene" // 3D bodies moving over time (docs/LAB.md)
)

// View is one thing to look at. Exactly the member named by Type is set.
type View struct {
	Type  string `json:"type"`
	Title string `json:"title"`
	Plot  *Plot  `json:"plot,omitempty"`
	Table *Table `json:"table,omitempty"`
	Mesh  *Mesh  `json:"mesh,omitempty"`
	Field *Field `json:"field,omitempty"`
	Anim  *Anim  `json:"anim,omitempty"`
	File  string `json:"file,omitempty"`
	Text  string `json:"text,omitempty"`
	Scene *Scene `json:"scene,omitempty"`
}

// Axis describes one plot axis.
type Axis struct {
	Label string `json:"label,omitempty"`
	Unit  string `json:"unit,omitempty"`
	Log   bool   `json:"log,omitempty"`
}

// Series is one curve.
type Series struct {
	Name  string       `json:"name"`
	X     jsonx.Floats `json:"x"`
	Y     jsonx.Floats `json:"y"`
	Unit  string       `json:"unit,omitempty"`  // overrides the y-axis unit
	Style string       `json:"style,omitempty"` // "line" (default), "points", "dashed"
	Axis  string       `json:"axis,omitempty"`  // "y2" for a right-hand axis
}

// Plot is an x/y chart.
type Plot struct {
	X      Axis     `json:"x"`
	Y      Axis     `json:"y"`
	Y2     *Axis    `json:"y2,omitempty"`
	Series []Series `json:"series"`
	Equal  bool     `json:"equal,omitempty"` // same scale on both axes (trajectories)
}

// Column names a table column.
type Column struct {
	Name string `json:"name"`
	Unit string `json:"unit,omitempty"`
}

// Table is rows of numbers and text.
type Table struct {
	Columns []Column `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

// Scalar is one value per mesh vertex.
type Scalar struct {
	Name   string       `json:"name"`
	Unit   string       `json:"unit,omitempty"`
	Values jsonx.Floats `json:"values"`
}

// Mesh is a triangle surface. Positions are x,y,z triples in Unit.
type Mesh struct {
	Positions    jsonx.Floats `json:"positions"`
	Triangles    []int        `json:"triangles"`
	Scalars      []Scalar     `json:"scalars,omitempty"`
	Displacement jsonx.Floats `json:"displacement,omitempty"` // x,y,z per vertex
	Edges        []int        `json:"edges,omitempty"`        // vertex pairs to draw as lines
	Unit         string       `json:"unit,omitempty"`
}

// Field is a grid of Nx by Ny values, row by row from the bottom (lowest y).
type Field struct {
	Nx     int          `json:"nx"`
	Ny     int          `json:"ny"`
	X0     float64      `json:"x0"`
	Y0     float64      `json:"y0"`
	Dx     float64      `json:"dx"`
	Dy     float64      `json:"dy"`
	Values jsonx.Floats `json:"values"`
	Name   string       `json:"name"`
	Unit   string       `json:"unit,omitempty"`
	XUnit  string       `json:"xunit,omitempty"`
	U      jsonx.Floats `json:"u,omitempty"` // optional vector field for arrows
	V      jsonx.Floats `json:"v,omitempty"`
}

// Shape is one animated 2D body. Kind is circle, rect, segment, polyline or
// point. Frames holds, per time sample, the shape's numbers:
//
//	circle: x, y        (radius in R)
//	rect:   x, y, angle (size in W, H)
//	segment: x1, y1, x2, y2
//	polyline: x1, y1, x2, y2, ...
//	point:  x, y
type Shape struct {
	Name   string         `json:"name"`
	Kind   string         `json:"kind"`
	R      float64        `json:"r,omitempty"`
	W      float64        `json:"w,omitempty"`
	H      float64        `json:"h,omitempty"`
	Frames []jsonx.Floats `json:"frames"`
	Trail  bool           `json:"trail,omitempty"`
}

// Anim is a 2D playback.
type Anim struct {
	Time   jsonx.Floats `json:"time"`
	Shapes []Shape      `json:"shapes"`
	Unit   string       `json:"unit,omitempty"` // length unit
}

// PlotView is a helper for the common case.
func PlotView(title, xLabel, xUnit, yLabel, yUnit string, series ...Series) View {
	return View{Type: ViewPlot, Title: title, Plot: &Plot{X: Axis{Label: xLabel, Unit: xUnit}, Y: Axis{Label: yLabel, Unit: yUnit}, Series: series}}
}

// Line is a helper to build a series.
func Line(name string, x, y []float64) Series {
	return Series{Name: name, X: x, Y: y}
}

// TableView is a helper for tables.
func TableView(title string, columns []Column, rows [][]any) View {
	return View{Type: ViewTable, Title: title, Table: &Table{Columns: columns, Rows: rows}}
}

// M builds a numeric metric.
func M(value float64, unit, description string) Metric {
	return Metric{Value: jsonx.Float(value), Unit: unit, Description: description}
}

// Set adds a metric, creating the map when needed.
func (r *Result) Set(name string, m Metric) {
	if r.Metrics == nil {
		r.Metrics = map[string]Metric{}
	}
	r.Metrics[name] = m
}

// Add appends views.
func (r *Result) Add(v ...View) { r.Views = append(r.Views, v...) }

// Scene is a 3D playback of rigid bodies in metres, z up. docs/LAB.md is the
// contract with the page that draws it. Flat number lists hold the frames one
// after another.
type Scene struct {
	Unit     string         `json:"unit"`
	Time     jsonx.Floats   `json:"time"`
	Bodies   []SceneBody    `json:"bodies"`
	Joints   []SceneJoint   `json:"joints,omitempty"`
	Contacts *SceneContacts `json:"contacts,omitempty"`
	Rays     []SceneRays    `json:"rays,omitempty"`
	Markers  []SceneMarker  `json:"markers,omitempty"`
	Paths    []ScenePath    `json:"paths,omitempty"`
	Images   []SceneImages  `json:"images,omitempty"`
}

// SceneBody is one rigid body with its shapes and world poses.
type SceneBody struct {
	Name    string            `json:"name"`
	Parent  string            `json:"parent,omitempty"`
	Mass    jsonx.Float       `json:"mass,omitempty"`
	Inertia jsonx.Floats      `json:"inertia,omitempty"`
	COM     jsonx.Floats      `json:"com,omitempty"`
	Info    map[string]string `json:"info,omitempty"`
	Pos     jsonx.Floats      `json:"pos"`  // x,y,z per frame, or once if it never moves
	Quat    jsonx.Floats      `json:"quat"` // w,x,y,z per frame, or once
	Geoms   []SceneGeom       `json:"geoms,omitempty"`
}

// SceneGeom is a shape fixed to a body. Size follows MuJoCo's half sizes.
type SceneGeom struct {
	Type string       `json:"type"` // box, sphere, capsule, cylinder, ellipsoid, plane, mesh
	Size jsonx.Floats `json:"size,omitempty"`
	Pos  jsonx.Floats `json:"pos,omitempty"`
	Quat jsonx.Floats `json:"quat,omitempty"`
	RGBA jsonx.Floats `json:"rgba,omitempty"`
	Role string       `json:"role,omitempty"` // visual, collision, both
	Mesh *Mesh        `json:"mesh,omitempty"`
}

// SceneJoint connects a body to its parent.
type SceneJoint struct {
	Name   string       `json:"name"`
	Type   string       `json:"type"` // hinge, slide, ball, free
	Body   string       `json:"body"`
	Anchor jsonx.Floats `json:"anchor,omitempty"` // in the body's frame
	Axis   jsonx.Floats `json:"axis,omitempty"`   // in the body's frame
	Range  jsonx.Floats `json:"range,omitempty"`  // absent when unlimited
	Q      jsonx.Floats `json:"q,omitempty"`      // position per frame
	Force  jsonx.Floats `json:"force,omitempty"`  // actuator force or torque per frame
	Limit  jsonx.Float  `json:"limit,omitempty"`  // effort limit
}

// SceneContacts holds contact points and forces: frame k uses entries
// Index[k] to Index[k+1] of Points, six numbers each.
type SceneContacts struct {
	Index  []int        `json:"index"`
	Points jsonx.Floats `json:"points"`
}

// SceneRays holds a sensor's rays the same way, as segments.
type SceneRays struct {
	Name     string       `json:"name"`
	Index    []int        `json:"index"`
	Segments jsonx.Floats `json:"segments"`
	Hit      []int        `json:"hit,omitempty"`
}

// SceneMarker is a fixed point of interest, such as a waypoint.
type SceneMarker struct {
	Name   string       `json:"name"`
	Pos    jsonx.Floats `json:"pos"`
	Radius jsonx.Float  `json:"radius,omitempty"`
	RGBA   jsonx.Floats `json:"rgba,omitempty"`
}

// ScenePath is a fixed polyline, such as a reference trajectory.
type ScenePath struct {
	Name   string       `json:"name"`
	Points jsonx.Floats `json:"points"`
	RGBA   jsonx.Floats `json:"rgba,omitempty"`
}

// SceneImages are grey-scale camera frames over time.
type SceneImages struct {
	Name   string       `json:"name"`
	Width  int          `json:"width"`
	Height int          `json:"height"`
	Times  jsonx.Floats `json:"times"`
	Data   [][]int      `json:"data"` // 0..255, row by row from the top
	Min    jsonx.Float  `json:"min"`
	Max    jsonx.Float  `json:"max"`
	Unit   string       `json:"unit,omitempty"`
}
