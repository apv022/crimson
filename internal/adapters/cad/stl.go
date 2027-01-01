package cad

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
)

const (
	maxSTLBytes      = 256 << 20
	maxViewTriangles = 150_000
)

var meshMetrics = []op.MetricDoc{
	{Name: "triangles", Description: "Triangles in the mesh"},
	{Name: "watertight", Description: "1 when every edge joins exactly two triangles in opposite directions"},
	{Name: "open_edges", Description: "Edges that break that rule"},
	{Name: "shells", Description: "Connected pieces"},
}

type vec = [3]float64

// Mesh is a triangle surface with shared vertices.
type Mesh struct {
	Points []vec
	Tris   [][3]int
}

// ReadSTL parses binary or ASCII STL, joining vertices with equal
// coordinates. Triangles that collapse to a line are dropped.
func ReadSTL(data []byte) (*Mesh, error) {
	m := &Mesh{}
	index := map[vec]int{}
	add := func(t [3]vec) error {
		var ids [3]int
		for i, v := range t {
			for k := range v {
				if math.IsNaN(v[k]) || math.IsInf(v[k], 0) {
					return errors.New("the STL file has a coordinate that is not finite")
				}
				v[k] += 0 // -0 becomes 0
			}
			id, ok := index[v]
			if !ok {
				id = len(m.Points)
				index[v] = id
				m.Points = append(m.Points, v)
			}
			ids[i] = id
		}
		if ids[0] != ids[1] && ids[1] != ids[2] && ids[0] != ids[2] {
			m.Tris = append(m.Tris, ids)
		}
		return nil
	}
	// A binary file states its triangle count, which fixes its length. Some
	// writers start the binary header with "solid", so length decides.
	if len(data) >= 84 {
		n := int64(binary.LittleEndian.Uint32(data[80:]))
		if 84+50*n == int64(len(data)) {
			for i := range int(n) {
				rec := data[84+50*i+12:]
				var t [3]vec
				for j := range 9 {
					t[j/3][j%3] = float64(math.Float32frombits(binary.LittleEndian.Uint32(rec[4*j:])))
				}
				if err := add(t); err != nil {
					return nil, err
				}
			}
			return m, m.check()
		}
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data[:min(len(data), 512)]), []byte("solid")) {
		return nil, errors.New("not an STL file: neither a whole binary file nor ASCII starting with \"solid\"")
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var t [3]vec
	n, line := 0, 0
	for sc.Scan() {
		line++
		f := bytes.Fields(sc.Bytes())
		if len(f) == 0 {
			continue
		}
		switch string(f[0]) {
		case "vertex":
			if len(f) != 4 || n == 3 {
				return nil, fmt.Errorf("STL line %d: bad vertex", line)
			}
			for k := range 3 {
				v, err := strconv.ParseFloat(string(f[k+1]), 64)
				if err != nil {
					return nil, fmt.Errorf("STL line %d: bad number", line)
				}
				t[n][k] = v
			}
			n++
		case "endloop":
			if n != 3 {
				return nil, fmt.Errorf("STL line %d: a facet needs three vertices", line)
			}
			if err := add(t); err != nil {
				return nil, err
			}
			n = 0
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("STL: %w", err)
	}
	if n != 0 {
		return nil, errors.New("the STL file is cut short")
	}
	return m, m.check()
}

func (m *Mesh) check() error {
	if len(m.Tris) == 0 {
		return errors.New("the mesh has no triangles")
	}
	return nil
}

// Props are the measurements of a mesh. Volume, centroid and inertia use the
// divergence theorem and mean something only for a closed mesh.
type Props struct {
	Min, Max, Centroid vec
	Area, Volume       float64
	Inertia            [3][3]float64 // about the centroid, density 1
	OpenEdges, Shells  int
}

// Measure integrates over the triangles.
func (m *Mesh) Measure() Props {
	p := Props{Min: vec{math.Inf(1), math.Inf(1), math.Inf(1)}, Max: vec{math.Inf(-1), math.Inf(-1), math.Inf(-1)}}
	for _, v := range m.Points {
		for k := range 3 {
			p.Min[k], p.Max[k] = min(p.Min[k], v[k]), max(p.Max[k], v[k])
		}
	}
	o := p.Min // integrate near the part to keep rounding small
	var first vec
	var second [3][3]float64
	parent := make([]int, len(m.Points))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	edges := map[[2]int]int{}
	for _, t := range m.Tris {
		var q [3]vec
		for i := range 3 {
			for k := range 3 {
				q[i][k] = m.Points[t[i]][k] - o[k]
			}
		}
		n := cross(sub(q[1], q[0]), sub(q[2], q[0]))
		p.Area += math.Sqrt(dot(n, n)) / 2
		v := dot(q[0], cross(q[1], q[2])) / 6 // tetrahedron to the origin
		p.Volume += v
		var s vec
		for k := range 3 {
			s[k] = q[0][k] + q[1][k] + q[2][k]
			first[k] += v * s[k] / 4
		}
		for a := range 3 {
			for b := range 3 {
				second[a][b] += v / 20 * (s[a]*s[b] + q[0][a]*q[0][b] + q[1][a]*q[1][b] + q[2][a]*q[2][b])
			}
		}
		for i := range 3 {
			a, b := t[i], t[(i+1)%3]
			if a < b {
				edges[[2]int{a, b}] += 1
			} else {
				edges[[2]int{b, a}] += 1 << 32
			}
			parent[find(a)] = find(b)
		}
	}
	for _, c := range edges {
		if c != 1<<32+1 {
			p.OpenEdges++
		}
	}
	roots := map[int]bool{}
	for _, t := range m.Tris {
		roots[find(t[0])] = true
	}
	p.Shells = len(roots)
	if p.Volume != 0 {
		var c vec
		for k := range 3 {
			c[k] = first[k] / p.Volume
			p.Centroid[k] = c[k] + o[k]
		}
		for a := range 3 {
			for b := range 3 {
				p.Inertia[a][b] = -(second[a][b] - p.Volume*c[a]*c[b])
			}
		}
		tr := -(p.Inertia[0][0] + p.Inertia[1][1] + p.Inertia[2][2])
		for a := range 3 {
			p.Inertia[a][a] += tr
		}
	}
	return p
}

// Report turns the measurements into metrics and a view.
func (m *Mesh) Report(title string, density float64) *op.Result {
	p := m.Measure()
	r := &op.Result{}
	for k, a := range []string{"x", "y", "z"} {
		r.Set("size_"+a, op.M(p.Max[k]-p.Min[k], "mm", "bounding box along "+a))
		r.Set("min_"+a, op.M(p.Min[k], "mm", "lowest "+a))
	}
	r.Set("area", op.M(p.Area, "mm^2", "surface area"))
	r.Set("triangles", op.M(float64(len(m.Tris)), "", "triangles in the mesh"))
	r.Set("open_edges", op.M(float64(p.OpenEdges), "", "edges that do not join exactly two triangles in opposite directions"))
	r.Set("shells", op.M(float64(p.Shells), "", "connected pieces"))
	tight := 0.0
	if p.OpenEdges == 0 {
		tight = 1
	}
	r.Set("watertight", op.M(tight, "", "1 when the mesh is closed and consistently oriented"))
	if tight == 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("The mesh is not closed (%d bad edges), so volume and mass are not reported.", p.OpenEdges))
	} else {
		sign := 1.0
		if p.Volume < 0 {
			sign = -1
			r.Warnings = append(r.Warnings, "The triangles face inwards; the volume is reported as positive.")
		}
		rho := density * 1e-9 * sign // kg/mm^3
		r.Set("volume", op.M(p.Volume*sign, "mm^3", "enclosed volume"))
		r.Set("mass", op.M(p.Volume*rho, "kg", "volume times density"))
		for k, a := range []string{"x", "y", "z"} {
			r.Set("com_"+a, op.M(p.Centroid[k], "mm", "centre of mass "+a))
		}
		for _, e := range []struct {
			n    string
			a, b int
		}{{"ixx", 0, 0}, {"iyy", 1, 1}, {"izz", 2, 2}, {"ixy", 0, 1}, {"ixz", 0, 2}, {"iyz", 1, 2}} {
			r.Set(e.n, op.M(p.Inertia[e.a][e.b]*rho, "kg*mm^2", "inertia matrix element about the centre of mass"))
		}
	}
	if len(m.Tris) > maxViewTriangles {
		r.Warnings = append(r.Warnings, "The mesh has too many triangles to draw.")
		return r
	}
	v := &op.Mesh{Unit: "mm"}
	for _, q := range m.Points {
		v.Positions = append(v.Positions, q[0], q[1], q[2])
	}
	for _, t := range m.Tris {
		v.Triangles = append(v.Triangles, t[0], t[1], t[2])
	}
	r.Add(op.View{Type: op.ViewMesh, Title: title, Mesh: v})
	return r
}

func measureMesh(_ context.Context, env *op.Env) (*op.Result, error) {
	p, err := CheckInput(env, env.Str("file"), ".stl")
	if err != nil {
		return nil, err
	}
	data, err := safepath.ReadRegular(p, maxSTLBytes)
	if err != nil {
		return nil, err
	}
	m, err := ReadSTL(data)
	if err != nil {
		return nil, err
	}
	scale := map[string]float64{"mm": 1, "cm": 10, "m": 1000, "in": 25.4}[env.Str("unit")]
	for i := range m.Points {
		for k := range 3 {
			m.Points[i][k] *= scale
		}
	}
	return m.Report("Imported mesh", env.Float("density")), nil
}

func sub(a, b vec) vec     { return vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func dot(a, b vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func cross(a, b vec) vec {
	return vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
