package fem

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/apv022/crimson/internal/op"
)

type vec = [3]float64

func sub(a, b vec) vec           { return vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func add(a, b vec) vec           { return vec{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func scale(a vec, s float64) vec { return vec{a[0] * s, a[1] * s, a[2] * s} }
func dot(a, b vec) float64       { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func norm(a vec) float64         { return math.Sqrt(dot(a, a)) }
func cross(a, b vec) vec {
	return vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func triple(a, b, c, d vec) float64 { return dot(sub(b, a), cross(sub(c, a), sub(d, a))) }
func grow(lo, hi *vec, p vec) {
	for k := range 3 {
		lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
	}
}

// Mesh is a tetrahedral mesh with the triangles of its boundary faces.
// Indices are zero based. Tets have 4 or 10 nodes, triangles 3 or 6, in
// Gmsh's order.
type Mesh struct {
	Nodes  []vec
	Tets   [][]int
	Faces  []*Face
	Lines  [][]int // CAD edges, 2 or 3 nodes per element
	Others int     // elements of other kinds, only possible from a user's script
	Shell  [][]int // triangles or split quads that bound no tetrahedron

	Size, Volume, MinQuality, MeanQuality float64
	Min, Max                              vec
}

// Face is one CAD surface of the outside of the part.
type Face struct {
	Tag       int
	Tris      []Tri
	Area      float64
	Min, Max  vec
	Centroid  vec
	cyl       *cylinder
	cylTested bool
}

// Tri is a boundary triangle, turned so that its normal points outwards.
type Tri struct {
	Nodes []int
	Tet   int // index of the tetrahedron behind it
	Side  int // CalculiX face number, 1 to 4
}

const maxMeshBytes = 1 << 30

// CalculiX numbers the faces of a tetrahedron 1-2-3, 1-4-2, 2-4-3, 3-4-1.
var tetSides = [4][3]int{{0, 1, 2}, {0, 3, 1}, {1, 3, 2}, {2, 3, 0}}

func loadMesh(env *op.Env, rel string) (*Mesh, error) {
	data, err := env.Read(rel, maxMeshBytes)
	if err != nil {
		return nil, fmt.Errorf("Gmsh wrote no mesh: %w", err)
	}
	m, err := parseMSH(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	return m, nil
}

// Element types of the MSH format that Crimson uses, with their node counts.
var mshNodes = map[int]int{1: 2, 2: 3, 3: 4, 4: 4, 8: 3, 9: 6, 10: 9, 11: 10, 15: 1, 16: 8}

// parseMSH reads an ASCII MSH 2.2 file.
func parseMSH(data []byte) (*Mesh, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	next := func() ([][]byte, error) {
		for sc.Scan() {
			if f := bytes.Fields(sc.Bytes()); len(f) > 0 {
				return f, nil
			}
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("the mesh file is cut short")
	}
	atoi := func(b []byte) int {
		v, err := strconv.Atoi(string(b))
		if err != nil {
			return -1
		}
		return v
	}
	raw := map[int]vec{}
	type elem struct {
		kind, tag int
		nodes     []int
	}
	var elems []elem
	m := &Mesh{}
	seen := false
	for sc.Scan() {
		switch string(bytes.TrimSpace(sc.Bytes())) {
		case "$MeshFormat":
			f, err := next()
			if err != nil {
				return nil, err
			}
			if string(f[0]) != "2.2" || len(f) < 2 || string(f[1]) != "0" {
				return nil, errors.New("expected an ASCII MSH 2.2 file")
			}
			seen = true
		case "$Nodes":
			f, err := next()
			if err != nil {
				return nil, err
			}
			for range atoi(f[0]) {
				if f, err = next(); err != nil {
					return nil, err
				}
				if len(f) != 4 {
					return nil, errors.New("bad node line")
				}
				var p vec
				for k := range 3 {
					if p[k], err = strconv.ParseFloat(string(f[k+1]), 64); err != nil || math.IsNaN(p[k]) || math.IsInf(p[k], 0) {
						return nil, errors.New("bad node coordinate")
					}
				}
				raw[atoi(f[0])] = p
			}
		case "$Elements":
			f, err := next()
			if err != nil {
				return nil, err
			}
			for range atoi(f[0]) {
				if f, err = next(); err != nil {
					return nil, err
				}
				if len(f) < 3 {
					return nil, errors.New("bad element line")
				}
				kind, tags := atoi(f[1]), atoi(f[2])
				want, known := mshNodes[kind]
				if !known {
					m.Others++
					continue
				}
				if tags < 2 || len(f) != 3+tags+want {
					return nil, errors.New("bad element line")
				}
				e := elem{kind: kind, tag: atoi(f[4]), nodes: make([]int, want)}
				for i := range want {
					e.nodes[i] = atoi(f[3+tags+i])
					if _, ok := raw[e.nodes[i]]; !ok {
						return nil, errors.New("an element uses a node that does not exist")
					}
				}
				elems = append(elems, e)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if !seen {
		return nil, errors.New("not a Gmsh mesh file")
	}

	// Number only the nodes that elements use, in file order of the elements.
	index := map[int]int{}
	idx := func(ns []int) []int {
		out := make([]int, len(ns))
		for i, n := range ns {
			j, ok := index[n]
			if !ok {
				j = len(m.Nodes)
				index[n] = j
				m.Nodes = append(m.Nodes, raw[n])
			}
			out[i] = j
		}
		return out
	}
	for _, e := range elems {
		if e.kind == 4 || e.kind == 11 {
			m.Tets = append(m.Tets, idx(e.nodes))
		}
	}
	type owner struct{ tet, side, count int }
	owners := make(map[vec3i]owner, 2*len(m.Tets))
	for i, t := range m.Tets {
		if len(t) != len(m.Tets[0]) {
			return nil, errors.New("the mesh mixes element orders")
		}
		for s, c := range tetSides {
			k := key3(t[c[0]], t[c[1]], t[c[2]])
			o := owners[k]
			if o.count == 0 {
				o = owner{tet: i, side: s + 1}
			}
			o.count++
			owners[k] = o
		}
	}
	faces := map[int]*Face{}
	for _, e := range elems {
		switch e.kind {
		case 1, 8:
			m.Lines = append(m.Lines, idx(e.nodes))
		case 3, 10, 16:
			n := idx(e.nodes[:4])
			m.Shell = append(m.Shell, []int{n[0], n[1], n[2]}, []int{n[0], n[2], n[3]})
		case 2, 9:
			n := idx(e.nodes)
			o, ok := owners[key3(n[0], n[1], n[2])]
			if !ok {
				m.Shell = append(m.Shell, n)
				continue
			}
			if o.count != 1 {
				continue // the shared face of two bonded solids
			}
			t := m.Tets[o.tet]
			inside := t[0] + t[1] + t[2] + t[3] - n[0] - n[1] - n[2]
			if triple(m.Nodes[n[0]], m.Nodes[n[1]], m.Nodes[n[2]], m.Nodes[inside]) > 0 {
				// The normal points at the tetrahedron, so turn the triangle.
				n[1], n[2] = n[2], n[1]
				if len(n) == 6 {
					n[3], n[5] = n[5], n[3]
				}
			}
			f := faces[e.tag]
			if f == nil {
				f = &Face{Tag: e.tag}
				faces[e.tag] = f
				m.Faces = append(m.Faces, f)
			}
			f.Tris = append(f.Tris, Tri{Nodes: n, Tet: o.tet, Side: o.side})
		}
	}
	return m, m.measure()
}

type vec3i [3]int

func key3(a, b, c int) vec3i {
	k := vec3i{a, b, c}
	slices.Sort(k[:])
	return k
}

func (m *Mesh) measure() error {
	inf := math.Inf(1)
	m.Min, m.Max = vec{inf, inf, inf}, vec{-inf, -inf, -inf}
	for _, p := range m.Nodes {
		grow(&m.Min, &m.Max, p)
	}
	m.MinQuality = 1
	for _, t := range m.Tets {
		a, b, c, d := m.Nodes[t[0]], m.Nodes[t[1]], m.Nodes[t[2]], m.Nodes[t[3]]
		v := triple(a, b, c, d) / 6
		if !(v > 0) {
			return errors.New("the mesh has an inverted or flat element")
		}
		l2 := 0.0
		for _, e := range [][2]vec{{a, b}, {a, c}, {a, d}, {b, c}, {b, d}, {c, d}} {
			s := sub(e[0], e[1])
			l2 += dot(s, s)
		}
		q := 12 * math.Pow(3*v, 2.0/3) / l2 // mean ratio: 1 for a regular tetrahedron
		m.MinQuality = min(m.MinQuality, q)
		m.MeanQuality += q / float64(len(m.Tets))
		m.Volume += m.tetVolume(t)
	}
	for _, f := range m.Faces {
		f.Min, f.Max = vec{inf, inf, inf}, vec{-inf, -inf, -inf}
		for _, t := range f.Tris {
			for _, n := range t.Nodes {
				grow(&f.Min, &f.Max, m.Nodes[n])
			}
			m.integrate(t, func(_ []float64, p, n vec, w float64) {
				a := norm(n) * w
				f.Area += a
				f.Centroid = add(f.Centroid, scale(p, a))
			})
		}
		f.Centroid = scale(f.Centroid, 1/f.Area)
	}
	return nil
}

// tetVolume integrates the Jacobian, so curved elements count exactly.
func (m *Mesh) tetVolume(t []int) float64 {
	v := 0.0
	m.integrateTet(t, func(_ []float64, dv float64) { v += dv })
	return v
}

// integrateTet visits quadrature points with the shape functions and volume.
func (m *Mesh) integrateTet(t []int, fn func(N []float64, dv float64)) {
	if len(t) == 4 {
		fn([]float64{0.25, 0.25, 0.25, 0.25}, triple(m.Nodes[t[0]], m.Nodes[t[1]], m.Nodes[t[2]], m.Nodes[t[3]])/6)
		return
	}
	// Keast's five-point rule, exact to degree 3.
	for i := range 5 {
		L := [4]float64{0.25, 0.25, 0.25, 0.25}
		w := -4.0 / 5
		if i > 0 {
			L = [4]float64{1.0 / 6, 1.0 / 6, 1.0 / 6, 1.0 / 6}
			L[i-1], w = 0.5, 9.0/20
		}
		var J [3]vec
		g := tet10Grad(L)
		for n, node := range t {
			for k := range 3 {
				J[k] = add(J[k], scale(m.Nodes[node], g[n][k]))
			}
		}
		fn(tetShape(L, 10), w/6*dot(J[0], cross(J[1], J[2])))
	}
}

// spread shares a unit body load (1 per mm^3) between the nodes.
func (m *Mesh) spread() []float64 {
	out := make([]float64, len(m.Nodes))
	for _, t := range m.Tets {
		m.integrateTet(t, func(N []float64, dv float64) {
			for i, n := range t {
				out[n] += N[i] * dv
			}
		})
	}
	return out
}

// Gmsh's edge order of a 10-node tetrahedron.
var tetEdges = [6][2]int{{0, 1}, {1, 2}, {0, 2}, {0, 3}, {2, 3}, {1, 3}}

func tetShape(L [4]float64, nodes int) []float64 {
	if nodes == 4 {
		return L[:]
	}
	N := make([]float64, 10)
	for i := range 4 {
		N[i] = L[i] * (2*L[i] - 1)
	}
	for i, e := range tetEdges {
		N[4+i] = 4 * L[e[0]] * L[e[1]]
	}
	return N
}

// tet10Grad is dN/d(L1, L2, L3) with L0 = 1 - L1 - L2 - L3.
func tet10Grad(L [4]float64) [10]vec {
	var g [10]vec
	d := func(i, k int) float64 { // dL_i / d xi_k
		if i == 0 {
			return -1
		}
		if i == k+1 {
			return 1
		}
		return 0
	}
	for k := range 3 {
		for i := range 4 {
			g[i][k] = (4*L[i] - 1) * d(i, k)
		}
		for i, e := range tetEdges {
			g[4+i][k] = 4 * (L[e[0]]*d(e[1], k) + L[e[1]]*d(e[0], k))
		}
	}
	return g
}

// Dunavant's seven-point rule on the triangle, exact to degree 5.
var triRule = func() (r [][4]float64) {
	r = append(r, [4]float64{1.0 / 3, 1.0 / 3, 1.0 / 3, 0.225})
	for _, c := range [][2]float64{{0.059715871789770, 0.132394152788506}, {0.797426985353087, 0.125939180544827}} {
		o := (1 - c[0]) / 2
		r = append(r, [4]float64{c[0], o, o, c[1]}, [4]float64{o, c[0], o, c[1]}, [4]float64{o, o, c[0], c[1]})
	}
	return
}()

// integrate visits quadrature points of a boundary triangle with the shape
// functions, position, outward normal (its length is the area scale) and weight.
func (m *Mesh) integrate(t Tri, fn func(N []float64, p, n vec, w float64)) {
	for _, q := range triRule {
		L := [3]float64{q[0], q[1], q[2]}
		N := make([]float64, len(t.Nodes))
		var du, dv, p vec
		if len(t.Nodes) == 3 {
			copy(N, L[:])
			a := m.Nodes[t.Nodes[0]]
			du, dv = sub(m.Nodes[t.Nodes[1]], a), sub(m.Nodes[t.Nodes[2]], a)
		} else {
			gu := []float64{-(4*L[0] - 1), 4*L[1] - 1, 0, 4 * (L[0] - L[1]), 4 * L[2], -4 * L[2]}
			gv := []float64{-(4*L[0] - 1), 0, 4*L[2] - 1, -4 * L[1], 4 * L[1], 4 * (L[0] - L[2])}
			for i := range 3 {
				N[i] = L[i] * (2*L[i] - 1)
				N[3+i] = 4 * L[i] * L[(i+1)%3]
			}
			for i, n := range t.Nodes {
				du, dv = add(du, scale(m.Nodes[n], gu[i])), add(dv, scale(m.Nodes[n], gv[i]))
			}
		}
		for i, n := range t.Nodes {
			p = add(p, scale(m.Nodes[n], N[i]))
		}
		fn(N, p, scale(cross(du, dv), 0.5), q[3])
	}
}

// Locate finds the element around a point and its shape function values.
func (m *Mesh) Locate(p vec) ([]int, []float64, error) {
	best, bestL, worst := -1, [4]float64{}, math.Inf(-1)
	for i, t := range m.Tets {
		a, b, c, d := m.Nodes[t[0]], m.Nodes[t[1]], m.Nodes[t[2]], m.Nodes[t[3]]
		v := triple(a, b, c, d)
		L := [4]float64{triple(p, b, c, d) / v, triple(a, p, c, d) / v, triple(a, b, p, d) / v, triple(a, b, c, p) / v}
		if lo := min(L[0], L[1], L[2], L[3]); lo > worst {
			best, bestL, worst = i, L, lo
		}
	}
	// Straight sides are assumed, so a point on a curved face can be slightly outside.
	if best < 0 || worst < -0.1 {
		return nil, nil, fmt.Errorf("the point (%g, %g, %g) mm is outside the part", p[0], p[1], p[2])
	}
	sum := 0.0
	for i := range bestL {
		bestL[i] = max(0, bestL[i])
		sum += bestL[i]
	}
	for i := range bestL {
		bestL[i] /= sum
	}
	t := m.Tets[best]
	return t, tetShape(bestL, len(t)), nil
}

const maxViewTriangles = 150_000

// view draws the outside of the mesh with node values.
func (m *Mesh) view(title string, disp []vec, scalars ...op.Scalar) op.View {
	var tris [][]int
	n := 0
	for _, f := range m.Faces {
		n += len(f.Tris)
	}
	fine := 4*n <= maxViewTriangles
	split := func(t []int) {
		if len(t) == 6 && fine {
			tris = append(tris, []int{t[0], t[3], t[5]}, []int{t[3], t[1], t[4]}, []int{t[5], t[4], t[2]}, []int{t[3], t[4], t[5]})
			return
		}
		tris = append(tris, t[:3])
	}
	for _, f := range m.Faces {
		for _, t := range f.Tris {
			split(t.Nodes)
		}
	}
	if len(tris) == 0 {
		for _, t := range m.Shell {
			split(t)
		}
	}
	v := &op.Mesh{Unit: "mm"}
	index := map[int]int{}
	var order []int
	id := func(n int) int {
		j, ok := index[n]
		if !ok {
			j = len(order)
			index[n] = j
			order = append(order, n)
		}
		return j
	}
	for _, t := range tris {
		v.Triangles = append(v.Triangles, id(t[0]), id(t[1]), id(t[2]))
	}
	for _, l := range m.Lines {
		if len(l) == 3 && fine {
			v.Edges = append(v.Edges, id(l[0]), id(l[2]), id(l[2]), id(l[1]))
		} else {
			v.Edges = append(v.Edges, id(l[0]), id(l[1]))
		}
	}
	for _, n := range order {
		p := m.Nodes[n]
		v.Positions = append(v.Positions, p[0], p[1], p[2])
		if disp != nil {
			v.Displacement = append(v.Displacement, disp[n][0], disp[n][1], disp[n][2])
		}
	}
	for _, s := range scalars {
		out := op.Scalar{Name: s.Name, Unit: s.Unit}
		for _, n := range order {
			out.Values = append(out.Values, s.Values[n])
		}
		v.Scalars = append(v.Scalars, out)
	}
	return op.View{Type: op.ViewMesh, Title: title, Mesh: v}
}

func (m *Mesh) metrics(r *op.Result) {
	r.Set("nodes", op.M(float64(len(m.Nodes)), "", "mesh nodes"))
	r.Set("elements", op.M(float64(len(m.Tets)), "", "tetrahedra"))
	r.Set("element_size", op.M(m.Size, "mm", "requested element size"))
	r.Set("mesh_volume", op.M(m.Volume, "mm^3", "volume of the elements"))
	r.Set("quality_min", op.M(m.MinQuality, "", "worst element shape, 1 is a regular tetrahedron"))
	r.Set("quality_mean", op.M(m.MeanQuality, "", "average element shape"))
}
