package report

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"

	"github.com/apv022/crimson/internal/op"
)

// A still of a 3-D scene, drawn in Go: shapes are cut into triangles and
// filled through a depth buffer, seen from the front right and above without
// perspective, like the mesh drawings.

const (
	stillW, stillH = 820, 480
	// Drawn at twice the size and averaged, which smooths the edges.
	stillScale     = 2
	maxStillFaces  = 400000
	maxStillTrails = 24
)

type vec [3]float64

func (a vec) add(b vec) vec { return vec{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }

// turn rotates v by a quaternion w, x, y, z.
func turn(q [4]float64, v vec) vec {
	w, x, y, z := q[0], q[1], q[2], q[3]
	tx, ty, tz := 2*(y*v[2]-z*v[1]), 2*(z*v[0]-x*v[2]), 2*(x*v[1]-y*v[0])
	return vec{v[0] + w*tx + y*tz - z*ty, v[1] + w*ty + z*tx - x*tz, v[2] + w*tz + x*ty - y*tx}
}

// at reads frame k of a flat list of n numbers per frame; a list with one
// frame never changes.
func at(list []float64, n, k int) []float64 {
	if len(list) < n {
		return nil
	}
	if k = min(k, len(list)/n-1); k < 0 {
		k = 0
	}
	return list[k*n : k*n+n]
}

func vecOf(list []float64) vec {
	if len(list) < 3 {
		return vec{}
	}
	return vec{list[0], list[1], list[2]}
}

func quatOf(list []float64) [4]float64 {
	if len(list) < 4 {
		return [4]float64{1}
	}
	n := math.Sqrt(list[0]*list[0] + list[1]*list[1] + list[2]*list[2] + list[3]*list[3])
	if !(n > 0) || math.IsInf(n, 0) {
		return [4]float64{1}
	}
	return [4]float64{list[0] / n, list[1] / n, list[2] / n, list[3] / n}
}

// Frames counts the times of a scene.
func Frames(s *op.Scene) int { return max(1, len(s.Time)) }

func size(g op.SceneGeom, i int) float64 {
	if i < len(g.Size) {
		return math.Abs(g.Size[i])
	}
	if len(g.Size) > 0 {
		return math.Abs(g.Size[0])
	}
	return 0
}

// faces returns the triangles of a shape in its own frame, nothing for a plane.
func faces(g op.SceneGeom) [][3]vec {
	var out [][3]vec
	quad := func(a, b, c, d vec) { out = append(out, [3]vec{a, b, c}, [3]vec{a, c, d}) }
	const seg, rings = 20, 8
	// surface sweeps a profile of (radius, z) pairs about the z axis.
	surface := func(profile [][2]float64, sx, sy float64) {
		for i := range seg {
			a0, a1 := 2*math.Pi*float64(i)/seg, 2*math.Pi*float64(i+1)/seg
			p := func(r, z, a float64) vec { return vec{r * math.Cos(a) * sx, r * math.Sin(a) * sy, z} }
			for j := 0; j+1 < len(profile); j++ {
				lo, hi := profile[j], profile[j+1]
				quad(p(lo[0], lo[1], a0), p(lo[0], lo[1], a1), p(hi[0], hi[1], a1), p(hi[0], hi[1], a0))
			}
		}
	}
	ball := func(r, rz, off float64, from, to int) [][2]float64 {
		var prof [][2]float64
		for j := from; j <= to; j++ {
			a := math.Pi * (float64(j)/rings - 0.5)
			prof = append(prof, [2]float64{r * math.Cos(a), off + rz*math.Sin(a)})
		}
		return prof
	}
	switch g.Type {
	case "box":
		x, y, z := size(g, 0), size(g, 1), size(g, 2)
		v := func(i int) vec {
			s := func(bit int, d float64) float64 {
				if i>>bit&1 == 1 {
					return d
				}
				return -d
			}
			return vec{s(0, x), s(1, y), s(2, z)}
		}
		for _, f := range [][4]int{{0, 2, 3, 1}, {4, 5, 7, 6}, {0, 1, 5, 4}, {2, 6, 7, 3}, {0, 4, 6, 2}, {1, 3, 7, 5}} {
			quad(v(f[0]), v(f[1]), v(f[2]), v(f[3]))
		}
	case "sphere":
		surface(ball(size(g, 0), size(g, 0), 0, 0, rings), 1, 1)
	case "ellipsoid":
		surface(ball(1, size(g, 2), 0, 0, rings), size(g, 0), size(g, 1))
	case "cylinder":
		r, h := size(g, 0), size(g, 1)
		surface([][2]float64{{0, -h}, {r, -h}, {r, h}, {0, h}}, 1, 1)
	case "capsule":
		r, h := size(g, 0), size(g, 1)
		surface(append(ball(r, r, -h, 0, rings/2), ball(r, r, h, rings/2, rings)...), 1, 1)
	case "mesh":
		if g.Mesh == nil {
			return nil
		}
		p, n := g.Mesh.Positions, len(g.Mesh.Positions)/3
		for i := 0; i+2 < len(g.Mesh.Triangles); i += 3 {
			var t [3]vec
			ok := true
			for j := range 3 {
				k := g.Mesh.Triangles[i+j]
				if k < 0 || k >= n {
					ok = false
					break
				}
				t[j] = vec{p[3*k], p[3*k+1], p[3*k+2]}
			}
			if ok {
				out = append(out, t)
			}
		}
	}
	return out
}

// shown picks the shapes of a body to draw: what it looks like, or its
// collision shapes when it has no other.
func shown(b op.SceneBody) []op.SceneGeom {
	var look, hit []op.SceneGeom
	for _, g := range b.Geoms {
		if len(g.RGBA) >= 4 && g.RGBA[3] < 0.05 {
			continue
		}
		if g.Role == "collision" {
			hit = append(hit, g)
		} else {
			look = append(look, g)
		}
	}
	if len(look) > 0 {
		return look
	}
	return hit
}

func paint(rgba []float64, light float64) color.NRGBA {
	c := [3]float64{0.62, 0.66, 0.72}
	if len(rgba) >= 3 {
		c = [3]float64{rgba[0], rgba[1], rgba[2]}
	}
	b := func(v float64) uint8 {
		if !(v > 0) {
			return 0
		}
		return uint8(math.Min(255, v*light*255+0.5))
	}
	return color.NRGBA{b(c[0]), b(c[1]), b(c[2]), 255}
}

type canvas struct {
	img   *image.NRGBA
	depth []float64
	w, h  int
	k     float64
	cu    float64
	cv    float64
}

// view turns a world point into right, up and towards the viewer.
func view(p vec) vec {
	const az, el = -math.Pi / 4, math.Pi / 7
	u := -p[0]*math.Sin(az) + p[1]*math.Cos(az)
	f := p[0]*math.Cos(az) + p[1]*math.Sin(az)
	return vec{u, p[2]*math.Cos(el) - f*math.Sin(el), f*math.Cos(el) + p[2]*math.Sin(el)}
}

func (c *canvas) at(p vec) vec {
	v := view(p)
	return vec{float64(c.w)/2 + (v[0]-c.cu)*c.k, float64(c.h)/2 - (v[1]-c.cv)*c.k, v[2]}
}

func (c *canvas) put(x, y int, z float64, col color.NRGBA) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || z <= c.depth[y*c.w+x] {
		return
	}
	c.depth[y*c.w+x] = z
	c.img.SetNRGBA(x, y, col)
}

func (c *canvas) triangle(t [3]vec, rgba []float64) {
	a, b, d := view(t[0]), view(t[1]), view(t[2])
	e, f := vec{b[0] - a[0], b[1] - a[1], b[2] - a[2]}, vec{d[0] - a[0], d[1] - a[1], d[2] - a[2]}
	n := vec{e[1]*f[2] - e[2]*f[1], e[2]*f[0] - e[0]*f[2], e[0]*f[1] - e[1]*f[0]}
	l := math.Sqrt(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])
	if !(l > 0) || math.IsInf(l, 0) {
		return
	}
	// Imported meshes turn their faces either way, so both sides are lit.
	if n[2] < 0 {
		l = -l
	}
	light := 0.45 + 0.6*math.Max(0, (0.35*n[0]+0.6*n[1]+0.72*n[2])/l)
	c.fill([3]vec{c.at(t[0]), c.at(t[1]), c.at(t[2])}, paint(rgba, light))
}

// fill draws a triangle given in pixels; a larger third value is nearer.
func (c *canvas) fill(p [3]vec, col color.NRGBA) {
	x0 := max(0, int(math.Floor(min(p[0][0], p[1][0], p[2][0]))))
	x1 := min(c.w-1, int(math.Ceil(max(p[0][0], p[1][0], p[2][0]))))
	y0 := max(0, int(math.Floor(min(p[0][1], p[1][1], p[2][1]))))
	y1 := min(c.h-1, int(math.Ceil(max(p[0][1], p[1][1], p[2][1]))))
	area := (p[1][0]-p[0][0])*(p[2][1]-p[0][1]) - (p[2][0]-p[0][0])*(p[1][1]-p[0][1])
	if area == 0 {
		return
	}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			w1 := ((fx-p[0][0])*(p[2][1]-p[0][1]) - (p[2][0]-p[0][0])*(fy-p[0][1])) / area
			w2 := ((p[1][0]-p[0][0])*(fy-p[0][1]) - (fx-p[0][0])*(p[1][1]-p[0][1])) / area
			if w1 < 0 || w2 < 0 || w1+w2 > 1 {
				continue
			}
			c.put(x, y, p[0][2]+w1*(p[1][2]-p[0][2])+w2*(p[2][2]-p[0][2]), col)
		}
	}
}

func (c *canvas) line(a, b vec, col color.NRGBA, width int, lift float64) {
	p, q := c.at(a), c.at(b)
	n := int(math.Ceil(max(math.Abs(q[0]-p[0]), math.Abs(q[1]-p[1]), 1)))
	if n > 20000 {
		return
	}
	for i := 0; i <= n; i++ {
		f := float64(i) / float64(n)
		x, y, z := p[0]+f*(q[0]-p[0]), p[1]+f*(q[1]-p[1]), p[2]+f*(q[2]-p[2])+lift
		for dx := range width {
			for dy := range width {
				c.put(int(x)+dx-width/2, int(y)+dy-width/2, z, col)
			}
		}
	}
}

func finite(v vec) bool {
	s := v[0] + v[1] + v[2]
	return !math.IsNaN(s) && !math.IsInf(s, 0)
}

// trail is where a body went, when it moved.
func trail(b op.SceneBody) []vec {
	n := len(b.Pos) / 3
	var out []vec
	far := 0.0
	step := max(1, n/600)
	for i := 0; i < n; i += step {
		p := vecOf(b.Pos[3*i:])
		if !finite(p) {
			continue
		}
		out = append(out, p)
		d := vec{p[0] - out[0][0], p[1] - out[0][1], p[2] - out[0][2]}
		far = math.Max(far, d[0]*d[0]+d[1]*d[1]+d[2]*d[2])
	}
	if far < 1e-8 {
		return nil
	}
	return out
}

// SceneStill draws frame k of a scene as a PNG, with the way each outermost
// body went. It returns nothing when the scene holds no shape to draw.
func SceneStill(s *op.Scene, k int) []byte {
	type face struct {
		t    [3]vec
		rgba []float64
	}
	var all []face
	var points []vec
	ground := false
	parent := map[string]bool{}
	for _, b := range s.Bodies {
		parent[b.Parent] = true
	}
	var trails [][]vec
	for _, b := range s.Bodies {
		pos, q := vecOf(at(b.Pos, 3, k)), quatOf(at(b.Quat, 4, k))
		if !finite(pos) {
			continue
		}
		for _, g := range shown(b) {
			if g.Type == "plane" {
				ground = true
				continue
			}
			gp, gq := vecOf(g.Pos), quatOf(g.Quat)
			for _, t := range faces(g) {
				ok := true
				for i := range t {
					t[i] = turn(q, turn(gq, t[i]).add(gp)).add(pos)
					ok = ok && finite(t[i])
				}
				if ok && len(all) < maxStillFaces {
					all = append(all, face{t, g.RGBA})
					points = append(points, t[:]...)
				}
			}
		}
		if t := trail(b); t != nil && !parent[b.Name] && len(trails) < maxStillTrails {
			trails = append(trails, t)
			points = append(points, t...)
		}
	}
	if len(all) == 0 {
		return nil
	}
	for _, p := range s.Paths {
		for i := 0; i+2 < len(p.Points); i += 3 {
			if v := vecOf(p.Points[i:]); finite(v) {
				points = append(points, v)
			}
		}
	}
	lo, hi := vec{math.Inf(1), math.Inf(1), math.Inf(1)}, vec{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	wide := func(p vec, lo, hi *vec) {
		for i := range 3 {
			lo[i], hi[i] = math.Min(lo[i], p[i]), math.Max(hi[i], p[i])
		}
	}
	for _, p := range points {
		wide(p, &lo, &hi)
	}
	span := math.Max(math.Max(hi[0]-lo[0], hi[1]-lo[1]), hi[2]-lo[2])
	if !(span > 0) || math.IsInf(span, 0) {
		return nil
	}
	if ground {
		m := 0.08 * span
		for _, x := range []float64{lo[0] - m, hi[0] + m} {
			for _, y := range []float64{lo[1] - m, hi[1] + m} {
				points = append(points, vec{x, y, 0})
			}
		}
	}
	u0, u1 := vec{math.Inf(1), math.Inf(1)}, vec{math.Inf(-1), math.Inf(-1)}
	for _, p := range points {
		wide(view(p), &u0, &u1)
	}
	c := newCanvas(stillW, stillH)
	c.k = 0.94 * math.Min(float64(c.w)/math.Max(u1[0]-u0[0], 1e-9), float64(c.h)/math.Max(u1[1]-u0[1], 1e-9))
	c.cu, c.cv = (u0[0]+u1[0])/2, (u0[1]+u1[1])/2
	lift := span * 1e-3
	if ground {
		m := 0.08 * span
		x0, x1, y0, y1 := lo[0]-m, hi[0]+m, lo[1]-m, hi[1]+m
		// A little lower, so that what stands on the ground is not hidden by it.
		z := -lift
		g := []float64{0.93, 0.94, 0.95}
		c.triangle([3]vec{{x0, y0, z}, {x1, y0, z}, {x1, y1, z}}, g)
		c.triangle([3]vec{{x0, y0, z}, {x1, y1, z}, {x0, y1, z}}, g)
		step := math.Pow(10, math.Floor(math.Log10(span)))
		if span/step < 3 {
			step /= 5
		}
		grid := color.NRGBA{205, 209, 214, 255}
		for i := range 100 {
			if x := (math.Ceil(x0/step) + float64(i)) * step; x <= x1 {
				c.line(vec{x, y0, z}, vec{x, y1, z}, grid, 1, lift/2)
			}
			if y := (math.Ceil(y0/step) + float64(i)) * step; y <= y1 {
				c.line(vec{x0, y, z}, vec{x1, y, z}, grid, 1, lift/2)
			}
		}
	}
	for _, f := range all {
		c.triangle(f.t, f.rgba)
	}
	for _, p := range s.Paths {
		for i := 0; i+5 < len(p.Points); i += 3 {
			if a, b := vecOf(p.Points[i:]), vecOf(p.Points[i+3:]); finite(a) && finite(b) {
				c.line(a, b, paint(p.RGBA, 1), 2, lift)
			}
		}
	}
	for _, t := range trails {
		for i := 0; i+1 < len(t); i++ {
			c.line(t[i], t[i+1], color.NRGBA{31, 99, 184, 255}, 3, lift)
		}
	}
	for _, m := range s.Markers {
		r := float64(m.Radius)
		if !(r > 0) || r > span {
			r = span / 80
		}
		for _, t := range faces(op.SceneGeom{Type: "sphere", Size: []float64{r}}) {
			for i := range t {
				t[i] = t[i].add(vecOf(m.Pos))
			}
			if finite(t[0]) {
				c.triangle(t, m.RGBA)
			}
		}
	}
	return c.png()
}

// newCanvas is white paper for a picture of w by h pixels.
func newCanvas(w, h int) *canvas {
	w, h = w*stillScale, h*stillScale
	c := &canvas{img: image.NewNRGBA(image.Rect(0, 0, w, h)), depth: make([]float64, w*h), w: w, h: h}
	for i := range c.depth {
		c.depth[i] = math.Inf(-1)
	}
	for i := range c.img.Pix {
		c.img.Pix[i] = 255
	}
	return c
}

// png averages the drawing down to its final size.
func (c *canvas) png() []byte {
	w, h := c.w/stillScale, c.h/stillScale
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	const n = stillScale * stillScale
	for y := range h {
		for x := range w {
			var sum [3]int
			for dy := range stillScale {
				for dx := range stillScale {
					o := c.img.PixOffset(x*stillScale+dx, y*stillScale+dy)
					for i := range 3 {
						sum[i] += int(c.img.Pix[o+i])
					}
				}
			}
			// Two low bits less compresses much better and cannot be seen.
			q := func(v int) uint8 {
				if v == 255*n {
					return 255
				}
				return uint8(min(255, (v/n+2)&^3))
			}
			out.SetNRGBA(x, y, color.NRGBA{q(sum[0]), q(sum[1]), q(sum[2]), 255})
		}
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, out); err != nil {
		return nil
	}
	return buf.Bytes()
}

// ScenePoses lists where every body is at the first and at the last time.
func ScenePoses(s *op.Scene) *op.Table {
	last := Frames(s) - 1
	t := &op.Table{Columns: []op.Column{{Name: "body"}, {Name: "mass", Unit: "kg"}}}
	when := []int{0}
	if last > 0 {
		when = append(when, last)
	}
	for _, k := range when {
		label := "position"
		if last > 0 {
			label = "position at start"
			if k > 0 {
				label = fmt.Sprintf("position at %s s", short(s.Time[len(s.Time)-1]))
			}
		}
		t.Columns = append(t.Columns, op.Column{Name: label, Unit: "m"}, op.Column{Name: "roll, pitch, yaw", Unit: "deg"})
	}
	for _, b := range s.Bodies {
		if b.Mass == 0 && len(b.Geoms) == 0 {
			continue
		}
		row := []any{b.Name, short(float64(b.Mass))}
		for _, k := range when {
			p, r := vecOf(at(b.Pos, 3, k)), rpy(quatOf(at(b.Quat, 4, k)))
			row = append(row, three(p, "%.4f"), three(r, "%.2f"))
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

func three(v vec, format string) string {
	parts := make([]string, 3)
	for i := range 3 {
		parts[i] = fmt.Sprintf(format, v[i])
		// "-0.00" reads as a sign of something.
		if strings.Trim(parts[i], "-0.") == "" {
			parts[i] = strings.TrimPrefix(parts[i], "-")
		}
	}
	return strings.Join(parts, ", ")
}

// rpy gives the fixed-axis angles of a quaternion in degrees.
func rpy(q [4]float64) vec {
	w, x, y, z := q[0], q[1], q[2], q[3]
	d := 180 / math.Pi
	return vec{math.Atan2(2*(w*x+y*z), 1-2*(x*x+y*y)) * d,
		math.Asin(math.Max(-1, math.Min(1, 2*(w*y-z*x)))) * d,
		math.Atan2(2*(w*z+x*y), 1-2*(y*y+z*z)) * d}
}
