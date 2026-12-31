package fem

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/schema"
)

// Selector picks faces of the part by where they are, so a study keeps
// working when the mesh or the CAD kernel's numbering changes.
type Selector struct {
	On       string // side, hole, box, face, point
	Side     string
	Diameter float64
	Region   bool
	From, To vec
	Point    vec
}

func selectorFields() []schema.Field {
	return []schema.Field{
		schema.F("on", schema.Pick("Where", "side", "hole", "box", "face", "point").Doc("side: flat faces at one end of the bounding box. hole: round holes, by diameter. box: every face that lies wholly between two corners. face: the face at a point. point: the nearest mesh node.")),
		schema.F("side", schema.Pick("Side", "x_min", "x_max", "y_min", "y_max", "z_min", "z_max")),
		schema.F("diameter", schema.Qty("Hole diameter", "mm").Range(1e-3, 1e6).Doc("Within 1 %. Leave empty for every hole.")),
		schema.F("from", vec3("Corner x, y, z", "mm").Doc("For a box, or to limit which holes count.")),
		schema.F("to", vec3("Opposite corner x, y, z", "mm")),
		schema.F("point", vec3("Point x, y, z", "mm")),
	}
}

func parseSelector(p map[string]any, at string) (Selector, error) {
	s := Selector{Diameter: num(p, "diameter")}
	s.On, _ = p["on"].(string)
	s.Side, _ = p["side"].(string)
	var err error
	from, _ := p["from"].([]any)
	to, _ := p["to"].([]any)
	if s.Region = len(from) > 0 || len(to) > 0; s.Region || s.On == "box" {
		if s.From, err = vecOf(p["from"], at+".from", true); err != nil {
			return s, err
		}
		if s.To, err = vecOf(p["to"], at+".to", true); err != nil {
			return s, err
		}
		for k := range 3 {
			s.From[k], s.To[k] = min(s.From[k], s.To[k]), max(s.From[k], s.To[k])
		}
	}
	if s.On == "face" || s.On == "point" {
		s.Point, err = vecOf(p["point"], at+".point", true)
	}
	return s, err
}

func (s Selector) String() string {
	v := func(p vec) string { return fmt.Sprintf("(%g, %g, %g)", p[0], p[1], p[2]) }
	switch s.On {
	case "side":
		return strings.Replace(s.Side, "_", " ", 1) + " side"
	case "hole":
		t := "holes"
		if s.Diameter > 0 {
			t = fmt.Sprintf("%g mm holes", s.Diameter)
		}
		if s.Region {
			t += " between " + v(s.From) + " and " + v(s.To)
		}
		return t
	case "box":
		return "faces between " + v(s.From) + " and " + v(s.To)
	case "face":
		return "face at " + v(s.Point)
	}
	return "node nearest " + v(s.Point)
}

func (m *Mesh) tolerance() float64 { return 1e-5 * norm(sub(m.Max, m.Min)) }

func within(lo, hi, a, b vec, tol float64) bool {
	for k := range 3 {
		if lo[k] < a[k]-tol || hi[k] > b[k]+tol {
			return false
		}
	}
	return true
}

// Select returns the matching faces, and an error when there are none.
func (m *Mesh) Select(s Selector) ([]*Face, error) {
	tol := m.tolerance()
	var out []*Face
	switch s.On {
	case "side":
		k := strings.IndexByte("xyz", s.Side[0])
		at := m.Min[k]
		if strings.HasSuffix(s.Side, "max") {
			at = m.Max[k]
		}
		for _, f := range m.Faces {
			if math.Abs(f.Min[k]-at) < tol && math.Abs(f.Max[k]-at) < tol {
				out = append(out, f)
			}
		}
	case "box":
		for _, f := range m.Faces {
			if within(f.Min, f.Max, s.From, s.To, tol) {
				out = append(out, f)
			}
		}
	case "hole":
		for _, f := range m.Faces {
			if s.Region && !within(f.Min, f.Max, s.From, s.To, tol) {
				continue
			}
			c := m.cylinder(f)
			if c == nil || !c.concave {
				continue
			}
			if s.Diameter > 0 && math.Abs(2*c.r-s.Diameter) > 0.01*s.Diameter {
				continue
			}
			if s.Diameter == 0 && !m.fullTurn(c) {
				continue // a fillet, not a hole
			}
			out = append(out, f)
		}
	case "face":
		best, second := math.Inf(1), math.Inf(1)
		var hit *Face
		for _, f := range m.Faces {
			d := math.Inf(1)
			for _, t := range f.Tris {
				d = min(d, distance(s.Point, m.Nodes[t.Nodes[0]], m.Nodes[t.Nodes[1]], m.Nodes[t.Nodes[2]]))
			}
			if d < best {
				best, second, hit = d, best, f
			} else {
				second = min(second, d)
			}
		}
		if second-best < tol {
			return nil, fmt.Errorf("%s: the point lies on the edge of two faces; move it inside one", s)
		}
		if best > max(tol, 0.5*m.Size) {
			return nil, fmt.Errorf("%s: the nearest face is %.3g mm away", s, best)
		}
		out = append(out, hit)
	default:
		return nil, fmt.Errorf("%s: this needs a face, not a point", s)
	}
	if len(out) == 0 {
		var known []string
		if s.On == "hole" {
			for _, f := range m.Faces {
				if c := m.cylinder(f); c != nil && c.concave {
					d := fmt.Sprintf("%.4g mm", 2*c.r)
					if !slices.Contains(known, d) && len(known) < 10 {
						known = append(known, d)
					}
				}
			}
		}
		msg := s.String() + ": no face matches"
		if len(known) > 0 {
			msg += " (inside round faces on this part: " + strings.Join(known, ", ") + ")"
		}
		return nil, errors.New(msg)
	}
	return out, nil
}

// NodesOf lists the nodes of a selection, each once, in rising order.
func (m *Mesh) NodesOf(s Selector) ([]int, error) {
	if s.On == "point" {
		best, hit := math.Inf(1), 0
		for i, p := range m.Nodes {
			if d := norm(sub(p, s.Point)); d < best {
				best, hit = d, i
			}
		}
		if best > max(m.Size, 100*m.tolerance()) {
			return nil, fmt.Errorf("%s: the nearest node is %.3g mm away", s, best)
		}
		return []int{hit}, nil
	}
	faces, err := m.Select(s)
	if err != nil {
		return nil, err
	}
	return nodesOfFaces(faces), nil
}

func nodesOfFaces(faces []*Face) []int {
	set := map[int]bool{}
	for _, f := range faces {
		for _, t := range f.Tris {
			for _, n := range t.Nodes {
				set[n] = true
			}
		}
	}
	out := make([]int, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// distance from p to a flat triangle.
func distance(p, a, b, c vec) float64 {
	ab, ac, ap := sub(b, a), sub(c, a), sub(p, a)
	n := cross(ab, ac)
	nn := dot(n, n)
	v, w := dot(cross(ap, ac), n)/nn, dot(cross(ab, ap), n)/nn
	if v >= 0 && w >= 0 && v+w <= 1 {
		return math.Abs(dot(ap, n)) / math.Sqrt(nn)
	}
	seg := func(a, b vec) float64 {
		d := sub(b, a)
		t := max(0, min(1, dot(sub(p, a), d)/dot(d, d)))
		return norm(sub(p, add(a, scale(d, t))))
	}
	return min(seg(a, b), seg(b, c), seg(c, a))
}

// cylinder is a round face found by fitting its nodes, which lie on the true
// surface.
type cylinder struct {
	axis, center vec
	r            float64
	concave      bool
}

func (m *Mesh) cylinder(f *Face) *cylinder {
	if f.cylTested {
		return f.cyl
	}
	f.cylTested = true
	// Normals of a cylinder are all perpendicular to its axis, so the axis is
	// the direction they spread least in.
	var G [][]float64
	for range 3 {
		G = append(G, make([]float64, 3))
	}
	area := 0.0
	for _, t := range f.Tris {
		m.integrate(t, func(_ []float64, _, n vec, w float64) {
			l := norm(n)
			area += l * w
			for a := range 3 {
				for b := range 3 {
					G[a][b] += w * n[a] * n[b] / l
				}
			}
		})
	}
	val, vecs := eigen(G)
	if val[1] < 1e-6*area || val[0] > 0.05*area {
		return nil // flat, or curved both ways
	}
	axis := vec{vecs[0][0], vecs[1][0], vecs[2][0]}
	nodes := nodesOfFaces([]*Face{f})
	c := f.Centroid
	// Gauss-Newton on two tilts, two shifts and the radius.
	basis := func(z vec) (vec, vec) {
		h := vec{1, 0, 0}
		if math.Abs(z[0]) > 0.7 {
			h = vec{0, 1, 0}
		}
		x := cross(z, h)
		x = scale(x, 1/norm(x))
		return x, cross(z, x)
	}
	r := 0.0
	{ // Start from a linear circle fit in the plane across the axis.
		x, y := basis(axis)
		A := make([][]float64, 3)
		for i := range A {
			A[i] = make([]float64, 4)
		}
		for _, n := range nodes {
			d := sub(m.Nodes[n], c)
			u, v := dot(d, x), dot(d, y)
			row := []float64{u, v, 1, u*u + v*v}
			for i := range 3 {
				for j := range 4 {
					A[i][j] += row[i] * row[j]
				}
			}
		}
		s, ok := solve(A)
		if !ok {
			return nil
		}
		c = add(c, add(scale(x, s[0]/2), scale(y, s[1]/2)))
		r = math.Sqrt(math.Max(0, s[2]+(s[0]*s[0]+s[1]*s[1])/4))
	}
	if !(r > 0) {
		return nil
	}
	for range 30 {
		x, y := basis(axis)
		A := make([][]float64, 5)
		for i := range A {
			A[i] = make([]float64, 6)
		}
		for _, n := range nodes {
			d := sub(m.Nodes[n], c)
			u, v, z := dot(d, x), dot(d, y), dot(d, axis)
			rho := math.Hypot(u, v)
			if rho == 0 {
				return nil
			}
			row := []float64{-u / rho, -v / rho, -u * z / rho, -v * z / rho, -r, -(rho - r)}
			for i := range 5 {
				for j := range 6 {
					A[i][j] += row[i] * row[j]
				}
			}
		}
		s, ok := solve(A)
		if !ok {
			return nil
		}
		c = add(c, add(scale(x, s[0]), scale(y, s[1])))
		axis = add(axis, add(scale(x, s[2]), scale(y, s[3])))
		axis = scale(axis, 1/norm(axis))
		r += s[4] * r
		if math.Abs(s[0])+math.Abs(s[1])+math.Abs(s[4]*r) < 1e-10*r {
			break
		}
	}
	for _, n := range nodes {
		d := sub(m.Nodes[n], c)
		if math.Abs(norm(sub(d, scale(axis, dot(d, axis))))-r) > 2e-3*r {
			return nil
		}
	}
	toward := 0.0
	for _, t := range f.Tris {
		m.integrate(t, func(_ []float64, p, n vec, w float64) {
			d := sub(p, c)
			toward += w * dot(n, sub(d, scale(axis, dot(d, axis))))
		})
	}
	f.cyl = &cylinder{axis: axis, center: c, r: r, concave: toward < 0}
	return f.cyl
}

// fullTurn reports whether the faces on the same cylinder go all the way
// round. A kernel may split a hole into two halves.
func (m *Mesh) fullTurn(c *cylinder) bool {
	x := cross(c.axis, vec{1, 0, 0})
	if norm(x) < 0.5 {
		x = cross(c.axis, vec{0, 1, 0})
	}
	x = scale(x, 1/norm(x))
	y := cross(c.axis, x)
	var angles []float64
	for _, f := range m.Faces {
		o := m.cylinder(f)
		if o == nil || o.concave != c.concave || math.Abs(o.r-c.r) > 0.01*c.r || norm(cross(o.axis, c.axis)) > 0.01 {
			continue
		}
		d := sub(o.center, c.center)
		if norm(sub(d, scale(c.axis, dot(d, c.axis)))) > 0.01*c.r {
			continue
		}
		for _, n := range nodesOfFaces([]*Face{f}) {
			d := sub(m.Nodes[n], c.center)
			angles = append(angles, math.Atan2(dot(d, y), dot(d, x)))
		}
	}
	slices.Sort(angles)
	gap := 0.0
	for i := range angles {
		if i == 0 {
			gap = angles[0] + 2*math.Pi - angles[len(angles)-1]
		} else {
			gap = max(gap, angles[i]-angles[i-1])
		}
	}
	return gap < math.Pi*0.7
}

// solve does Gaussian elimination on an augmented matrix.
func solve(A [][]float64) ([]float64, bool) {
	n := len(A)
	for c := range n {
		p := c
		for r := c + 1; r < n; r++ {
			if math.Abs(A[r][c]) > math.Abs(A[p][c]) {
				p = r
			}
		}
		A[c], A[p] = A[p], A[c]
		if math.Abs(A[c][c]) < 1e-300 || math.IsNaN(A[c][c]) {
			return nil, false
		}
		for r := range n {
			if r == c {
				continue
			}
			f := A[r][c] / A[c][c]
			for k := c; k <= n; k++ {
				A[r][k] -= f * A[c][k]
			}
		}
	}
	x := make([]float64, n)
	for i := range n {
		x[i] = A[i][n] / A[i][i]
	}
	return x, true
}

// eigen diagonalizes a small symmetric matrix by Jacobi rotations. Values
// rise; column i of the vectors belongs to value i.
func eigen(S [][]float64) ([]float64, [][]float64) {
	n := len(S)
	A, V := make([][]float64, n), make([][]float64, n)
	for i := range n {
		A[i], V[i] = slices.Clone(S[i]), make([]float64, n)
		V[i][i] = 1
	}
	for range 60 {
		off := 0.0
		for p := range n {
			for q := p + 1; q < n; q++ {
				off += A[p][q] * A[p][q]
				if A[p][q] == 0 {
					continue
				}
				th := (A[q][q] - A[p][p]) / (2 * A[p][q])
				t := 1 / (math.Abs(th) + math.Sqrt(th*th+1))
				if th < 0 {
					t = -t
				}
				c := 1 / math.Sqrt(t*t+1)
				s := t * c
				for k := range n {
					A[k][p], A[k][q] = c*A[k][p]-s*A[k][q], s*A[k][p]+c*A[k][q]
				}
				for k := range n {
					A[p][k], A[q][k] = c*A[p][k]-s*A[q][k], s*A[p][k]+c*A[q][k]
				}
				for k := range n {
					V[k][p], V[k][q] = c*V[k][p]-s*V[k][q], s*V[k][p]+c*V[k][q]
				}
			}
		}
		if off < 1e-300 {
			break
		}
	}
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	slices.SortFunc(idx, func(a, b int) int {
		if A[a][a] < A[b][b] {
			return -1
		}
		return 1
	})
	val, vecs := make([]float64, n), make([][]float64, n)
	for i := range n {
		vecs[i] = make([]float64, n)
	}
	for j, i := range idx {
		val[j] = A[i][i]
		for k := range n {
			vecs[k][j] = V[k][i]
		}
	}
	return val, vecs
}
