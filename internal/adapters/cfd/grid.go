package cfd

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strconv"

	"github.com/apv022/crimson/internal/op"
)

// grid is a solution on a uniform nx by ny block of cells, one cell deep.
// Cell (i, j) has index i + nx*j, the order blockMesh gives a single block;
// load checks that.
type grid struct {
	nx, ny     int
	dx, dy, dz float64
	u, v, p    []float64
	psi        []float64 // streamfunction at the (nx+1)*(ny+1) cell corners
	imbalance  float64   // largest net volume flow out of a cell, m^3/s
}

func (g *grid) cell(i, j int) int { return i + g.nx*j }
func (g *grid) x(i int) float64   { return (float64(i) + 0.5) * g.dx }
func (g *grid) y(j int) float64   { return (float64(j) + 0.5) * g.dy }

// load reads the newest solution of a generated case.
func (g *grid) load(env *op.Env, dir string, m *polyMesh, time string) error {
	n := g.nx * g.ny
	if m.cells != n {
		return fmt.Errorf("the mesh has %d cells, expected %d", m.cells, n)
	}
	vel, err := readField(env, path.Join(dir, time, "U"), 3, n)
	if err != nil {
		return err
	}
	if g.p, err = readField(env, path.Join(dir, time, "p"), 1, n); err != nil {
		return err
	}
	phi, err := readField(env, path.Join(dir, time, "phi"), 1, len(m.neigh))
	if err != nil {
		return err
	}
	g.u, g.v = make([]float64, n), make([]float64, n)
	for c := range n {
		g.u[c], g.v[c] = vel[3*c], vel[3*c+1]
		if !finite(g.u[c]) || !finite(g.v[c]) || !finite(g.p[c]) {
			return errors.New("the solution contains values that are not finite numbers")
		}
	}
	boundary := make([]float64, len(m.faces)-len(m.neigh))
	for _, p := range m.patches {
		if p.kind == "empty" || p.count == 0 {
			continue
		}
		v, err := patchValues(env, path.Join(dir, time, "phi"), p.name, p.count)
		if err != nil {
			return err
		}
		copy(boundary[p.start-len(m.neigh):], v)
	}
	g.imbalance = m.divergence(phi, boundary)

	// Streamfunction with u = dpsi/dy: add up the flow through the vertical
	// faces from the bottom wall (psi = 0). Face fluxes conserve mass to the
	// solver's tolerance, so this needs no numerical integration.
	flow := make([]float64, (g.nx+1)*g.ny) // through the face left of column i
	for f := range m.neigh {
		a, b := m.owner[f], m.neigh[f]
		switch {
		case b == a+1 && b%g.nx != 0:
			flow[b%g.nx+(g.nx+1)*(b/g.nx)] = phi[f]
		case b != a+g.nx:
			return errors.New("the cells are not in the expected order")
		}
	}
	for f := len(m.neigh); f < len(m.faces); f++ {
		c := m.owner[f]
		v := boundary[f-len(m.neigh)]
		if v == 0 {
			continue
		}
		switch c % g.nx {
		case 0:
			flow[(g.nx+1)*(c/g.nx)] = -v
		case g.nx - 1:
			flow[g.nx+(g.nx+1)*(c/g.nx)] = v
		}
	}
	g.psi = make([]float64, (g.nx+1)*(g.ny+1))
	for i := 0; i <= g.nx; i++ {
		for j := 0; j < g.ny; j++ {
			g.psi[i+(g.nx+1)*(j+1)] = g.psi[i+(g.nx+1)*j] + flow[i+(g.nx+1)*j]/g.dz
		}
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// lagrange interpolates y(x) with the cubic through the four points nearest
// to at. xs must rise.
func lagrange(xs, ys []float64, at float64) float64 {
	k, _ := slices.BinarySearch(xs, at)
	lo := min(max(0, k-2), max(0, len(xs)-4))
	hi := min(len(xs), lo+4)
	sum := 0.0
	for a := lo; a < hi; a++ {
		w := ys[a]
		for b := lo; b < hi; b++ {
			if b != a {
				w *= (at - xs[b]) / (xs[a] - xs[b])
			}
		}
		sum += w
	}
	return sum
}

// column returns u along the vertical line x = at, with the wall values at
// both ends.
func (g *grid) column(at, bottom, top float64) (y, u []float64) {
	xs := make([]float64, g.nx)
	row := make([]float64, g.nx)
	for i := range xs {
		xs[i] = g.x(i)
	}
	y, u = []float64{0}, []float64{bottom}
	for j := range g.ny {
		copy(row, g.u[g.cell(0, j):g.cell(0, j)+g.nx])
		y, u = append(y, g.y(j)), append(u, lagrange(xs, row, at))
	}
	return append(y, float64(g.ny)*g.dy), append(u, top)
}

// row returns v along the horizontal line y = at between two walls.
func (g *grid) row(at float64) (x, v []float64) {
	ys := make([]float64, g.ny)
	col := make([]float64, g.ny)
	for j := range ys {
		ys[j] = g.y(j)
	}
	x, v = []float64{0}, []float64{0}
	for i := range g.nx {
		for j := range g.ny {
			col[j] = g.v[g.cell(i, j)]
		}
		x, v = append(x, g.x(i)), append(v, lagrange(ys, col, at))
	}
	return append(x, float64(g.nx)*g.dx), append(v, 0)
}

// extreme finds the smallest value (sign 1) or largest (sign -1) of a curve
// and refines it with the parabola through its neighbours.
func extreme(xs, ys []float64, sign float64) (x, y float64) {
	k := 0
	for i := range ys {
		if sign*ys[i] < sign*ys[k] {
			k = i
		}
	}
	if k == 0 || k == len(ys)-1 {
		return xs[k], ys[k]
	}
	a, b := xs[k-1]-xs[k], xs[k+1]-xs[k]
	fa, fb := ys[k-1]-ys[k], ys[k+1]-ys[k]
	c2 := (fa/a - fb/b) / (a - b)
	c1 := fa/a - c2*a
	if c2 == 0 {
		return xs[k], ys[k]
	}
	d := -c1 / (2 * c2)
	return xs[k] + d, ys[k] + c1*d + c2*d*d
}

// field makes a view of cell values; psi is drawn at cell corners.
func (g *grid) field(title, name, unit string, values []float64, vectors bool) op.View {
	f := &op.Field{Nx: g.nx, Ny: g.ny, X0: g.dx / 2, Y0: g.dy / 2, Dx: g.dx, Dy: g.dy, Name: name, Unit: unit, XUnit: "m", Values: short(values)}
	if len(values) == (g.nx+1)*(g.ny+1) {
		f.Nx, f.Ny, f.X0, f.Y0 = g.nx+1, g.ny+1, 0, 0
	}
	if vectors {
		f.U, f.V = short(g.u), short(g.v)
	}
	return op.View{Type: op.ViewField, Title: title, Field: f}
}

func (g *grid) speed() []float64 {
	s := make([]float64, len(g.u))
	for i := range s {
		s[i] = math.Hypot(g.u[i], g.v[i])
	}
	return s
}

// short keeps seven digits, enough to draw, so that views stay small.
func short(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i], _ = strconv.ParseFloat(strconv.FormatFloat(x, 'g', 7, 64), 64)
	}
	return out
}

func scaled(v []float64, k float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = x * k
	}
	return out
}

func sortTimes(names []string) {
	slices.SortFunc(names, func(a, b string) int {
		x, _ := strconv.ParseFloat(a, 64)
		y, _ := strconv.ParseFloat(b, 64)
		return cmp.Compare(x, y)
	})
}
