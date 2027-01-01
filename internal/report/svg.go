// Package report turns recorded runs into Markdown and HTML reports with
// plots drawn as plain SVG, so a report needs no scripts and no network.
package report

import (
	"encoding/base64"
	"fmt"
	"html"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
)

// colors are distinguishable on white and in grayscale order.
var colors = []string{"#b4232c", "#1f5fa8", "#1d7a4f", "#9a5b00", "#6b3fa0", "#0f7c86", "#a2356d", "#4d5b66"}

const (
	width, height            = 720.0, 380.0
	left, right, top, bottom = 68.0, 64.0, 28.0, 46.0
)

func esc(s string) string { return html.EscapeString(s) }

// short formats a number compactly.
func short(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "–"
	}
	return strconv.FormatFloat(v, 'g', 5, 64)
}

type scale struct {
	lo, hi   float64
	from, to float64
	log      bool
}

func (s scale) at(v float64) float64 {
	if s.log {
		v = math.Log10(v)
	}
	return s.from + (v-s.lo)/(s.hi-s.lo)*(s.to-s.from)
}

func newScale(lo, hi, from, to float64, log bool) scale {
	if log {
		lo, hi = math.Log10(lo), math.Log10(hi)
	}
	if !(hi > lo) {
		pad := math.Max(math.Abs(lo)*0.05, 0.5)
		lo, hi = lo-pad, hi+pad
	}
	return scale{lo: lo, hi: hi, from: from, to: to, log: log}
}

func (s scale) ticks(n int) []float64 {
	var out []float64
	if s.log {
		for e := math.Ceil(s.lo - 1e-9); e <= s.hi+1e-9 && len(out) < 20; e++ {
			out = append(out, math.Pow(10, e))
		}
		if len(out) >= 2 {
			return out
		}
		return []float64{math.Pow(10, s.lo), math.Pow(10, s.hi)}
	}
	step := math.Pow(10, math.Floor(math.Log10((s.hi-s.lo)/float64(n))))
	for _, m := range []float64{1, 2, 2.5, 5, 10, 20} {
		if (s.hi-s.lo)/(step*m) <= float64(n) {
			step *= m
			break
		}
	}
	for v := math.Ceil(s.lo/step) * step; v <= s.hi+step*1e-6 && len(out) < 20; v += step {
		if math.Abs(v) < step*1e-9 {
			v = 0
		}
		out = append(out, v)
	}
	return out
}

func extent(series []op.Series, y2, logX, logY bool) (x0, x1, y0, y1 float64, ok bool) {
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	for _, s := range series {
		for i := range min(len(s.X), len(s.Y)) {
			x, y := s.X[i], s.Y[i]
			if math.IsNaN(x) || math.IsInf(x, 0) || (logX && x <= 0) {
				continue
			}
			x0, x1 = math.Min(x0, x), math.Max(x1, x)
			if (s.Axis == "y2") != y2 || math.IsNaN(y) || math.IsInf(y, 0) || (logY && y <= 0) {
				continue
			}
			y0, y1 = math.Min(y0, y), math.Max(y1, y)
		}
	}
	return x0, x1, y0, y1, !math.IsInf(x0, 0) && !math.IsInf(y0, 0)
}

func axisLabel(a op.Axis) string {
	if a.Unit == "" {
		return a.Label
	}
	return a.Label + " [" + a.Unit + "]"
}

// PlotSVG draws an x/y chart.
func PlotSVG(title string, p *op.Plot) string {
	logY2 := p.Y2 != nil && p.Y2.Log
	x0, x1, y0, y1, ok := extent(p.Series, false, p.X.Log, p.Y.Log)
	_, _, z0, z1, ok2 := extent(p.Series, true, p.X.Log, logY2)
	if !ok && !ok2 {
		return "<p>No finite data to plot.</p>"
	}
	if !ok {
		x0, x1, _, _, _ = extent(p.Series, true, p.X.Log, logY2)
		y0, y1 = 0, 1
	}
	pad := func(lo, hi float64, log bool) (float64, float64) {
		if log {
			return lo, hi
		}
		d := (hi - lo) * 0.04
		return lo - d, hi + d
	}
	y0, y1 = pad(y0, y1, p.Y.Log)
	w, h := width, height
	xs := newScale(x0, x1, left, w-right, p.X.Log)
	ys := newScale(y0, y1, h-bottom, top, p.Y.Log)
	var zs scale
	if ok2 {
		z0, z1 = pad(z0, z1, logY2)
		zs = newScale(z0, z1, h-bottom, top, logY2)
	}
	if p.Equal && !p.X.Log && !p.Y.Log {
		ux, uy := (xs.hi-xs.lo)/(xs.to-xs.from), (ys.hi-ys.lo)/(ys.from-ys.to)
		if ux > uy {
			mid, half := (ys.lo+ys.hi)/2, ux*(ys.from-ys.to)/2
			ys.lo, ys.hi = mid-half, mid+half
		} else {
			mid, half := (xs.lo+xs.hi)/2, uy*(xs.to-xs.from)/2
			xs.lo, xs.hi = mid-half, mid+half
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g" width="100%%" role="img" aria-label="%s" font-family="sans-serif" font-size="11" fill="#222">`, w, h, esc(title))
	fmt.Fprintf(&b, `<rect width="%g" height="%g" fill="#fff"/>`, w, h)
	for _, v := range xs.ticks(8) {
		x := xs.at(v)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%g" x2="%.1f" y2="%g" stroke="#e3e3e3"/><text x="%.1f" y="%g" text-anchor="middle">%s</text>`, x, top, x, h-bottom, x, h-bottom+15, short(v))
	}
	for _, v := range ys.ticks(6) {
		y := ys.at(v)
		fmt.Fprintf(&b, `<line x1="%g" y1="%.1f" x2="%g" y2="%.1f" stroke="#e3e3e3"/><text x="%g" y="%.1f" text-anchor="end">%s</text>`, left, y, w-right, y, left-6, y+4, short(v))
	}
	if ok2 {
		for _, v := range zs.ticks(6) {
			fmt.Fprintf(&b, `<text x="%g" y="%.1f">%s</text>`, w-right+6, zs.at(v)+4, short(v))
		}
		fmt.Fprintf(&b, `<text transform="translate(%g %g) rotate(90)" text-anchor="middle">%s</text>`, w-8, (top+h-bottom)/2, esc(axisLabel(*p.Y2)))
	}
	fmt.Fprintf(&b, `<rect x="%g" y="%g" width="%g" height="%g" fill="none" stroke="#888"/>`, left, top, w-left-right, h-top-bottom)
	fmt.Fprintf(&b, `<text x="%g" y="%g" text-anchor="middle">%s</text>`, (left+w-right)/2, h-8, esc(axisLabel(p.X)))
	fmt.Fprintf(&b, `<text transform="translate(14 %g) rotate(-90)" text-anchor="middle">%s</text>`, (top+h-bottom)/2, esc(axisLabel(p.Y)))
	for i, s := range p.Series {
		color := colors[i%len(colors)]
		sy := ys
		if s.Axis == "y2" {
			if !ok2 {
				continue
			}
			sy = zs
		}
		if s.Style == "points" {
			for j := range min(len(s.X), len(s.Y)) {
				if x, y := xs.at(s.X[j]), sy.at(s.Y[j]); !math.IsNaN(x+y) && !math.IsInf(x+y, 0) {
					fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="3" fill="%s"/>`, x, y, color)
				}
			}
			continue
		}
		var path strings.Builder
		pen := "M"
		for j := range min(len(s.X), len(s.Y)) {
			x, y := xs.at(s.X[j]), sy.at(s.Y[j])
			if math.IsNaN(x+y) || math.IsInf(x+y, 0) {
				pen = "M"
				continue
			}
			fmt.Fprintf(&path, "%s%.1f %.1f", pen, x, y)
			pen = "L"
		}
		dash := ""
		if s.Style == "dashed" {
			dash = ` stroke-dasharray="6 4"`
		}
		fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-width="1.6"%s/>`, path.String(), color, dash)
	}
	x := left + 4
	for i, s := range p.Series {
		if i >= 6 {
			fmt.Fprintf(&b, `<text x="%g" y="18">+%d more</text>`, x, len(p.Series)-i)
			break
		}
		name := s.Name
		if len([]rune(name)) > 28 {
			name = string([]rune(name)[:27]) + "…"
		}
		fmt.Fprintf(&b, `<rect x="%g" y="10" width="14" height="3" fill="%s"/><text x="%g" y="15">%s</text>`, x, colors[i%len(colors)], x+18, esc(name))
		x += 30 + float64(len([]rune(name)))*6
	}
	b.WriteString("</svg>")
	return b.String()
}

// viridis interpolates the color map for t in [0,1].
func viridis(t float64) string {
	stops := [][3]float64{{68, 1, 84}, {71, 44, 122}, {59, 81, 139}, {44, 113, 142}, {33, 144, 141}, {39, 173, 129}, {92, 200, 99}, {170, 220, 50}, {253, 231, 37}}
	if math.IsNaN(t) {
		return "#999999"
	}
	t = math.Min(1, math.Max(0, t)) * float64(len(stops)-1)
	i := min(int(t), len(stops)-2)
	f := t - float64(i)
	c := func(k int) int { return int(stops[i][k] + f*(stops[i+1][k]-stops[i][k])) }
	return fmt.Sprintf("#%02x%02x%02x", c(0), c(1), c(2))
}

func finiteRange(v []float64) (float64, float64) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, x := range v {
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			lo, hi = math.Min(lo, x), math.Max(hi, x)
		}
	}
	if math.IsInf(lo, 0) {
		return 0, 1
	}
	if hi == lo {
		hi = lo + 1
	}
	return lo, hi
}

func colorbar(b *strings.Builder, x, y, h, lo, hi float64, label string) {
	const n = 40
	for i := range n {
		fmt.Fprintf(b, `<rect x="%g" y="%.1f" width="14" height="%.1f" fill="%s"/>`, x, y+h-float64(i+1)*h/n, h/n+0.6, viridis(float64(i)/(n-1)))
	}
	fmt.Fprintf(b, `<text x="%g" y="%g">%s</text><text x="%g" y="%g">%s</text><text x="%g" y="%g">%s</text>`,
		x+18, y+9, short(hi), x+18, y+h, short(lo), x, y-6, esc(label))
}

// FieldSVG draws a regular grid as colored cells.
func FieldSVG(title string, f *op.Field) string {
	if f.Nx <= 0 || f.Ny <= 0 || f.Nx > len(f.Values)/f.Ny { // a product could overflow
		return "<p>No field data.</p>"
	}
	lo, hi := finiteRange(f.Values)
	step := max(1, (max(f.Nx, f.Ny)+119)/120)
	nx, ny := (f.Nx+step-1)/step, (f.Ny+step-1)/step
	dx, dy := math.Abs(f.Dx), math.Abs(f.Dy)
	if dx == 0 {
		dx = 1
	}
	if dy == 0 {
		dy = 1
	}
	aspect := float64(f.Ny) * dy / (float64(f.Nx) * dx)
	pw := 520.0
	ph := pw * aspect
	if ph > 420 {
		ph, pw = 420, 420/aspect
	}
	if ph < 60 {
		ph = 60
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g" width="100%%" role="img" aria-label="%s" font-family="sans-serif" font-size="11" fill="#222" shape-rendering="crispEdges">`, pw+110, ph+40, esc(title))
	fmt.Fprintf(&b, `<rect width="%g" height="%g" fill="#fff"/>`, pw+110, ph+40)
	cw, ch := pw/float64(nx), ph/float64(ny)
	for j := range ny {
		for i := range nx {
			v := f.Values[min(j*step, f.Ny-1)*f.Nx+min(i*step, f.Nx-1)]
			fmt.Fprintf(&b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="%s"/>`, 10+float64(i)*cw, 20+ph-float64(j+1)*ch, cw+0.3, ch+0.3, viridis((v-lo)/(hi-lo)))
		}
	}
	label := f.Name
	if f.Unit != "" {
		label += " [" + f.Unit + "]"
	}
	colorbar(&b, pw+24, 26, math.Min(ph-12, 200), lo, hi, label)
	fmt.Fprintf(&b, `<text x="10" y="%g">x %s to %s, y %s to %s %s</text>`, ph+34, short(f.X0), short(f.X0+float64(f.Nx)*f.Dx), short(f.Y0), short(f.Y0+float64(f.Ny)*f.Dy), esc(f.XUnit))
	b.WriteString("</svg>")
	return b.String()
}

// MeshSVG draws an isometric view with the back faces painted first.
func MeshSVG(title string, m *op.Mesh) string {
	n := len(m.Positions) / 3
	if n == 0 || len(m.Triangles) < 3 {
		return "<p>No mesh data.</p>"
	}
	if len(m.Triangles)/3 > 2_000_000 {
		return fmt.Sprintf("<p>Mesh with %d triangles; open the run in Crimson to view it.</p>", len(m.Triangles)/3)
	}
	// View from (1,-1,0.8) with z up.
	c30, s30 := math.Cos(math.Pi/4), math.Sin(math.Pi/4)
	ce, se := math.Cos(math.Pi/6), math.Sin(math.Pi/6)
	px, py, pz := make([]float64, n), make([]float64, n), make([]float64, n)
	for i := range n {
		x, y, z := m.Positions[3*i], m.Positions[3*i+1], m.Positions[3*i+2]
		u := x*c30 + y*s30
		v := -x*s30 + y*c30
		px[i], py[i], pz[i] = u, z*ce+v*se, v*ce-z*se
	}
	x0, x1 := finiteRange(px)
	y0, y1 := finiteRange(py)
	k := math.Min(520/(x1-x0), 360/(y1-y0))
	var scalars []float64
	var lo, hi float64
	label := ""
	if len(m.Scalars) > 0 && len(m.Scalars[0].Values) >= n {
		scalars = m.Scalars[0].Values
		lo, hi = finiteRange(scalars)
		label = m.Scalars[0].Name
		if u := m.Scalars[0].Unit; u != "" {
			label += " [" + u + "]"
		}
	}
	type tri struct {
		i     int
		depth float64
	}
	var tris []tri
	for t := 0; t+2 < len(m.Triangles); t += 3 {
		a, b, c := m.Triangles[t], m.Triangles[t+1], m.Triangles[t+2]
		if a < 0 || b < 0 || c < 0 || a >= n || b >= n || c >= n {
			continue
		}
		tris = append(tris, tri{t, pz[a] + pz[b] + pz[c]})
	}
	sort.Slice(tris, func(i, j int) bool { return tris[i].depth > tris[j].depth })
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 400" width="100%%" role="img" aria-label="%s" font-family="sans-serif" font-size="11" fill="#222"><rect width="640" height="400" fill="#fff"/>`, esc(title))
	sx := func(i int) float64 { return 10 + (px[i]-x0)*k }
	sy := func(i int) float64 { return 380 - (py[i]-y0)*k }
	// As paths, a fine mesh takes megabytes.
	var pic *canvas
	if len(tris) > 2000 {
		pic = newCanvas(640, 400)
	}
	for _, t := range tris {
		a, bb, c := m.Triangles[t.i], m.Triangles[t.i+1], m.Triangles[t.i+2]
		fill := ""
		if scalars != nil {
			fill = viridis(((scalars[a]+scalars[bb]+scalars[c])/3 - lo) / (hi - lo))
		} else {
			// Shade by the projected normal.
			ux, uy, uz := px[bb]-px[a], py[bb]-py[a], pz[bb]-pz[a]
			vx, vy, vz := px[c]-px[a], py[c]-py[a], pz[c]-pz[a]
			nx, ny, nz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
			l := math.Sqrt(nx*nx + ny*ny + nz*nz)
			shade := 0.55
			if l > 0 {
				shade = 0.45 + 0.45*math.Abs(nz/l)
			}
			g := int(shade * 235)
			fill = fmt.Sprintf("#%02x%02x%02x", g, g, min(255, g+8))
		}
		if pic != nil {
			var col color.NRGBA
			_, _ = fmt.Sscanf(fill, "#%02x%02x%02x", &col.R, &col.G, &col.B)
			col.A = 255
			pic.fill([3]vec{{stillScale * sx(a), stillScale * sy(a), -pz[a]}, {stillScale * sx(bb), stillScale * sy(bb), -pz[bb]}, {stillScale * sx(c), stillScale * sy(c), -pz[c]}}, col)
			continue
		}
		fmt.Fprintf(&b, `<path d="M%.1f %.1fL%.1f %.1fL%.1f %.1fZ" fill="%s" stroke="%s" stroke-width="0.4"/>`, sx(a), sy(a), sx(bb), sy(bb), sx(c), sy(c), fill, fill)
	}
	if pic != nil {
		fmt.Fprintf(&b, `<image width="640" height="400" href="data:image/png;base64,%s"/>`, base64.StdEncoding.EncodeToString(pic.png()))
	}
	if scalars != nil {
		colorbar(&b, 560, 60, 220, lo, hi, label)
	}
	b.WriteString("</svg>")
	return b.String()
}

// AnimSVG draws the paths travelled and the final positions.
func AnimSVG(title string, a *op.Anim) string {
	var xs, ys []float64
	point := func(s op.Shape, f []float64) {
		if s.Kind == "segment" || s.Kind == "polyline" {
			for i := 0; i+1 < len(f); i += 2 {
				xs, ys = append(xs, f[i]), append(ys, f[i+1])
			}
			return
		}
		if len(f) >= 2 {
			r := math.Max(s.R, math.Max(s.W, s.H)/2)
			xs, ys = append(xs, f[0]-r, f[0]+r), append(ys, f[1]-r, f[1]+r)
		}
	}
	for _, s := range a.Shapes {
		for _, f := range s.Frames {
			point(s, f)
		}
	}
	if len(xs) == 0 {
		return "<p>No animation data.</p>"
	}
	x0, x1 := finiteRange(xs)
	y0, y1 := finiteRange(ys)
	k := math.Min(620/(x1-x0), 340/(y1-y0))
	sx := func(x float64) float64 { return 20 + (x-x0)*k }
	sy := func(y float64) float64 { return 360 - (y-y0)*k }
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 660 380" width="100%%" role="img" aria-label="%s" font-family="sans-serif" font-size="11" fill="#222"><rect width="660" height="380" fill="#fff"/>`, esc(title))
	for i, s := range a.Shapes {
		if len(s.Frames) == 0 {
			continue
		}
		color := colors[i%len(colors)]
		if s.Trail {
			var path strings.Builder
			pen := "M"
			step := max(1, len(s.Frames)/600)
			for j := 0; j < len(s.Frames); j += step {
				if f := s.Frames[j]; len(f) >= 2 {
					fmt.Fprintf(&path, "%s%.1f %.1f", pen, sx(f[0]), sy(f[1]))
					pen = "L"
				}
			}
			fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-dasharray="4 3"/>`, path.String(), color)
		}
		f := s.Frames[len(s.Frames)-1]
		switch {
		case s.Kind == "circle" && len(f) >= 2:
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="%.1f" fill="none" stroke="%s" stroke-width="2"/>`, sx(f[0]), sy(f[1]), math.Max(2, s.R*k), color)
		case s.Kind == "rect" && len(f) >= 3:
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" transform="rotate(%.2f %.1f %.1f)" fill="none" stroke="%s" stroke-width="2"/>`,
				sx(f[0])-s.W*k/2, sy(f[1])-s.H*k/2, s.W*k, s.H*k, -f[2]*180/math.Pi, sx(f[0]), sy(f[1]), color)
		case (s.Kind == "segment" || s.Kind == "polyline") && len(f) >= 4:
			var path strings.Builder
			pen := "M"
			for j := 0; j+1 < len(f); j += 2 {
				fmt.Fprintf(&path, "%s%.1f %.1f", pen, sx(f[j]), sy(f[j+1]))
				pen = "L"
			}
			fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-width="2"/>`, path.String(), color)
		case len(f) >= 2:
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="4" fill="%s"/>`, sx(f[0]), sy(f[1]), color)
		}
	}
	b.WriteString("</svg>")
	return b.String()
}
