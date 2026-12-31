package electronics

import "math"

// interpX returns the x where the line from (x0,y0) to (x1,y1) reaches y.
func interpX(x0, y0, x1, y1, y float64) float64 {
	if y1 == y0 {
		return x0
	}
	return x0 + (x1-x0)*(y-y0)/(y1-y0)
}

// integrate applies the trapezoid rule to f(y).
func integrate(x, y []float64, f func(float64) float64) float64 {
	sum := 0.0
	for i := 1; i < len(x); i++ {
		sum += (x[i] - x[i-1]) * (f(y[i]) + f(y[i-1])) / 2
	}
	return sum
}

// vertex refines the extreme at i with a parabola through its neighbours.
func vertex(x, y []float64, i int) (float64, float64) {
	if i <= 0 || i >= len(x)-1 {
		return x[i], y[i]
	}
	d0, d1 := x[i-1]-x[i], x[i+1]-x[i]
	e0, e1 := y[i-1]-y[i], y[i+1]-y[i]
	den := d0 * d1 * (d0 - d1)
	if den == 0 {
		return x[i], y[i]
	}
	a := (e0*d1 - e1*d0) / den
	b := (e1*d0*d0 - e0*d1*d1) / den
	if a == 0 {
		return x[i], y[i]
	}
	d := -b / (2 * a)
	if d < d0 || d > d1 {
		return x[i], y[i]
	}
	return x[i] + d, y[i] + b*d + a*d*d
}

type step struct {
	Initial, Final           float64
	Overshoot                float64 // fraction of the step
	Rise, Settling           float64 // NaN when not reached
	RingFrequency, DampRatio float64 // NaN without at least two swings
	Settled                  bool
	Swings                   int
}

// measureStep describes a response that starts at t[0] and is driven by a
// step at t0.
func measureStep(t, y []float64, t0 float64) (step, bool) {
	n := len(t)
	s := step{Initial: y[0], Final: y[n-1], Rise: math.NaN(), Settling: math.NaN(), RingFrequency: math.NaN(), DampRatio: math.NaN()}
	span := s.Final - s.Initial
	big := 0.0
	for _, v := range y {
		big = math.Max(big, math.Abs(v-s.Initial))
	}
	if big == 0 || math.Abs(span) < 1e-3*big {
		return s, false
	}
	// Normalised: 0 at the start, 1 at the end.
	u := make([]float64, n)
	for i := range y {
		u[i] = (y[i] - s.Initial) / span
	}
	peak := 1.0
	x10, x90 := math.NaN(), math.NaN()
	last := t0
	for i := range u {
		if u[i] > peak {
			_, peak = vertex(t, u, i)
			peak = math.Max(peak, u[i])
		}
		if i == 0 {
			continue
		}
		if math.IsNaN(x10) && u[i] >= 0.1 {
			x10 = interpX(t[i-1], u[i-1], t[i], u[i], 0.1)
		}
		if math.IsNaN(x90) && u[i] >= 0.9 {
			x90 = interpX(t[i-1], u[i-1], t[i], u[i], 0.9)
		}
		if a, b := math.Abs(u[i-1]-1), math.Abs(u[i]-1); a > 0.02 && b <= 0.02 {
			last = interpX(t[i-1], a, t[i], b, 0.02)
		}
	}
	s.Overshoot = peak - 1
	s.Rise = x90 - x10
	s.Settling = last - t0
	s.Settled = true
	for i := range t {
		if t[i] >= t[n-1]-0.1*(t[n-1]-t0) && math.Abs(u[i]-1) > 0.005 {
			s.Settled = false
		}
	}
	s.ring(t, u)
	return s, true
}

// ring finds the frequency and damping of a decaying oscillation from its
// successive swings (peak to trough). Swings do not depend on the final
// value, so a small residual at the end of the run does not bias them. The
// numbers mean what their names say only for a second-order response.
func (s *step) ring(t, u []float64) {
	type ext struct{ x, y float64 }
	var e []ext
	best := -1
	for i := 1; i < len(u); i++ {
		if (u[i]-1)*(u[i-1]-1) < 0 {
			if best >= 0 && len(e) < 200 {
				x, y := vertex(t, u, best)
				e = append(e, ext{x, y})
			}
			best = i
		} else if best >= 0 && math.Abs(u[i]-1) > math.Abs(u[best]-1) {
			best = i
		}
	}
	if len(e) < 3 {
		return
	}
	first := math.Abs(e[0].y - e[1].y)
	if first < 1e-4 {
		return
	}
	k := 0
	last := first
	for i := 1; i+1 < len(e); i++ {
		w := math.Abs(e[i].y - e[i+1].y)
		if w < 0.02*first || w >= last {
			break
		}
		last, k = w, i
	}
	if k == 0 {
		return
	}
	delta := math.Log(first/last) / float64(k) // decay per half cycle
	s.Swings = k + 1
	s.DampRatio = delta / math.Hypot(math.Pi, delta)
	s.RingFrequency = float64(k) / (2 * (e[k].x - e[0].x))
}

type band struct {
	PeakF, PeakDB float64
	Interior      bool // the maximum is not at an end of the sweep
	RefDB         float64
	Low, High     float64 // -3 dB points, NaN when outside the sweep
	PointsInBand  int
}

// measureBand finds the maximum of a response and where it falls 3 dB (a
// factor of 1/sqrt 2) below the reference level.
func measureBand(f, db []float64, reference string) band {
	n := len(f)
	lf := make([]float64, n)
	for i := range f {
		lf[i] = math.Log(f[i])
	}
	top := 0
	for i := range db {
		if db[i] > db[top] {
			top = i
		}
	}
	x, y := vertex(lf, db, top)
	b := band{PeakF: math.Exp(x), PeakDB: y, Interior: top > 0 && top < n-1, RefDB: y, Low: math.NaN(), High: math.NaN()}
	switch reference {
	case "low end":
		b.RefDB = db[0]
	case "high end":
		b.RefDB = db[n-1]
	}
	level := b.RefDB - 10*math.Log10(2)
	b.PointsInBand = 0
	for i := top; i >= 0 && db[i] >= level; i-- {
		b.PointsInBand++
		if i > 0 && db[i-1] < level {
			b.Low = math.Exp(interpX(lf[i-1], db[i-1], lf[i], db[i], level))
		}
	}
	for i := top; i < n && db[i] >= level; i++ {
		b.PointsInBand++
		if i < n-1 && db[i+1] < level {
			b.High = math.Exp(interpX(lf[i], db[i], lf[i+1], db[i+1], level))
		}
	}
	return b
}

// unwrap turns phases in degrees into a continuous curve.
func unwrap(p []float64) {
	for i := 1; i < len(p); i++ {
		for p[i]-p[i-1] > 180 {
			p[i] -= 360
		}
		for p[i]-p[i-1] < -180 {
			p[i] += 360
		}
	}
}
