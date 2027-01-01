package physics

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

// Scene is a set of masses on a line joined by springs and dampers.
// Displacements are measured from equilibrium; "wall" is fixed.
type Scene struct {
	Duration float64  `json:"duration"`
	DT       float64  `json:"dt"`
	Solver   string   `json:"solver"`
	Masses   []Mass   `json:"masses"`
	Springs  []Spring `json:"springs"`
	Drive    Drive    `json:"drive"`
}

// Mass is one body with its initial displacement and velocity.
type Mass struct {
	Name string  `json:"name"`
	Mass float64 `json:"mass"`
	X0   float64 `json:"x0"`
	V0   float64 `json:"v0"`
}

// Spring links A to B with stiffness K and damping C.
type Spring struct {
	Name string  `json:"name,omitempty"`
	A    string  `json:"a"`
	B    string  `json:"b"`
	K    float64 `json:"k"`
	C    float64 `json:"c"`
}

// Drive is the force Amplitude*sin(2*pi*Frequency*t) on Target.
type Drive struct {
	Target    string  `json:"target"`
	Amplitude float64 `json:"amplitude"`
	Frequency float64 `json:"frequency"`
}

const maxSamples = 100_000

func init() {
	op.Register(op.Func{S: op.Spec{
		ID: "physics.mass-spring", Domain: domain, Title: "Masses, springs and dampers",
		Summary: "Free or sinusoidally driven motion of masses on a line, with natural frequencies.",
		Params: fields([]schema.Field{
			schema.R("masses", list("Masses", 64, schema.Obj(
				schema.R("name", schema.Str("Name")),
				schema.R("mass", schema.Qty("Mass", "kg").Pos()),
				schema.F("x0", schema.Qty("Start displacement", "m").With(0.0)),
				schema.F("v0", schema.Qty("Start velocity", "m/s").With(0.0)),
			))),
			schema.F("springs", list("Springs and dampers", 256, schema.Obj(
				schema.F("name", schema.Str("Name")),
				schema.R("a", schema.Str("From").Doc(`A mass name, or "wall".`)),
				schema.R("b", schema.Str("To").Doc(`A mass name, or "wall".`)),
				schema.F("k", schema.Qty("Stiffness", "N/m").AtLeast(0).With(0.0)),
				schema.F("c", schema.Qty("Damping", "N*s/m").AtLeast(0).With(0.0)),
			)).With([]any{})),
			schema.F("drive", schema.Obj(
				schema.F("target", schema.Str("Driven mass")),
				schema.F("amplitude", schema.Qty("Force amplitude", "N").With(0.0)),
				schema.F("frequency", schema.Qty("Frequency", "Hz").AtLeast(0).With(0.0)),
			)),
			schema.F("solver", schema.Pick("Solver", "builtin", "scipy").Doc("builtin is a fixed-step RK4 that needs nothing installed; scipy is an independent DOP853 run.")),
		}, span("10 s", "0.005 s")...),
		Metrics: []op.MetricDoc{
			{Name: "peak_<mass>", Unit: "m", Description: "largest displacement"}, {Name: "final_<mass>", Unit: "m", Description: "displacement at the end"},
			{Name: "amplitude_<mass>", Unit: "m", Description: "amplitude at the drive frequency, fitted over the last whole drive period (driven only)"},
			{Name: "frequency_1", Unit: "Hz", Description: "lowest undamped natural frequency; up to frequency_6"},
			{Name: "damping_ratio", Description: "c / (2 sqrt(k m)), single mass only"}, {Name: "closed_form_error", Description: "largest difference from the exact solution over the peak, single mass without drive only"},
			{Name: "energy_balance_error", Description: "mismatch between energy, dissipation and drive work"},
		},
		Assumptions: []string{"Linear springs and viscous dampers, motion along one line, masses never collide."},
	}, F: massSpring})
}

func massSpring(ctx context.Context, env *op.Env) (*op.Result, error) {
	var s Scene
	if err := decode(env, &s); err != nil {
		return nil, err
	}
	md, err := compile(&s)
	if err != nil {
		return nil, err
	}
	var t []float64
	var states [][]float64 // one column per state variable
	if s.Solver == "scipy" {
		r, err := solve(ctx, env, "mass-spring")
		if err != nil {
			return nil, err
		}
		if len(r.Views) != 1 || r.Views[0].Plot == nil || len(r.Views[0].Plot.Series) != 2*md.n+1 {
			return nil, errors.New("the SciPy solver returned an incomplete result")
		}
		for _, series := range r.Views[0].Plot.Series {
			t = series.X
			states = append(states, series.Y)
		}
	} else if t, states, err = md.solve(ctx, &s, env.Report); err != nil {
		return nil, err
	}
	return md.results(&s, t, states), writeStates(env, &s, t, states)
}

func decode(env *op.Env, s *Scene) error {
	for name, dst := range map[string]any{"masses": &s.Masses, "springs": &s.Springs, "drive": &s.Drive} {
		if err := env.Decode(name, dst); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	s.Duration, s.DT, s.Solver = env.Float("duration"), env.Float("dt"), env.Str("solver")
	return nil
}

type link struct {
	a, b int // -1 is the wall
	k, c float64
}

type model struct {
	n          int
	names      []string // metric suffixes
	m          []float64
	links      []link
	drive      int
	amp, omega float64
	f          []float64
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	return strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "_"), "_")
}

func compile(s *Scene) (*model, error) {
	if len(s.Masses) == 0 {
		return nil, errors.New("at least one mass is needed")
	}
	if s.Duration/s.DT > maxSamples {
		return nil, fmt.Errorf("duration / output step is over the limit of %d samples", maxSamples)
	}
	md := &model{n: len(s.Masses), drive: -1, f: make([]float64, len(s.Masses))}
	idx := map[string]int{"wall": -1}
	seen := map[string]bool{}
	for i, m := range s.Masses {
		name := slug(m.Name)
		if name == "" || name == "wall" || seen[name] {
			return nil, fmt.Errorf("mass %d: the name %q is empty, reserved or used twice", i+1, m.Name)
		}
		seen[name] = true
		idx[m.Name] = i
		md.names = append(md.names, name)
		md.m = append(md.m, m.Mass)
	}
	for i, sp := range s.Springs {
		a, okA := idx[sp.A]
		b, okB := idx[sp.B]
		if !okA || !okB || a == b {
			return nil, fmt.Errorf("spring %d must join two different ends that exist, not %q and %q", i+1, sp.A, sp.B)
		}
		md.links = append(md.links, link{a, b, sp.K, sp.C})
	}
	if s.Drive.Amplitude != 0 {
		i, ok := idx[s.Drive.Target]
		if !ok || i < 0 {
			return nil, fmt.Errorf("the drive target %q is not a mass", s.Drive.Target)
		}
		md.drive, md.amp, md.omega = i, s.Drive.Amplitude, 2*math.Pi*s.Drive.Frequency
	}
	return md, nil
}

func at(y []float64, i int) float64 {
	if i < 0 {
		return 0
	}
	return y[i]
}

// deriv fills dy for the state y = [x..., v..., work], where work is what the
// drive put in minus what the dampers took out.
func (md *model) deriv(t float64, y, dy []float64) {
	n := md.n
	clear(md.f)
	x, v := y[:n], y[n:2*n]
	power := 0.0
	for _, l := range md.links {
		dv := at(v, l.b) - at(v, l.a)
		power -= l.c * dv * dv
		fb := -l.k*(at(x, l.b)-at(x, l.a)) - l.c*dv
		if l.b >= 0 {
			md.f[l.b] += fb
		}
		if l.a >= 0 {
			md.f[l.a] -= fb
		}
	}
	if md.drive >= 0 {
		f := md.amp * math.Sin(md.omega*t)
		md.f[md.drive] += f
		power += f * v[md.drive]
	}
	for i := range n {
		dy[i] = v[i]
		dy[n+i] = md.f[i] / md.m[i]
	}
	dy[2*n] = power
}

// energy is the kinetic plus spring energy.
func (md *model) energy(x, v []float64) (energy float64) {
	for i := range md.n {
		energy += 0.5 * md.m[i] * v[i] * v[i]
	}
	for _, l := range md.links {
		dx := at(x, l.b) - at(x, l.a)
		energy += 0.5 * l.k * dx * dx
	}
	return energy
}

// substeps keeps the internal step well inside the RK4 stability limit.
func (md *model) substeps(dt float64) float64 {
	stiff, damp := make([]float64, md.n), make([]float64, md.n)
	for _, l := range md.links {
		for _, i := range []int{l.a, l.b} {
			if i >= 0 {
				stiff[i] += l.k
				damp[i] += l.c
			}
		}
	}
	rate := md.omega
	for i, m := range md.m {
		rate = max(rate, 2*math.Sqrt(stiff[i]/m), 2*damp[i]/m)
	}
	return math.Max(1, math.Ceil(dt*rate/0.05-1e-9))
}

func times(duration, dt float64) []float64 {
	n := int(math.Ceil(duration/dt - 1e-9))
	t := make([]float64, max(n, 1)+1)
	for i := range t {
		t[i] = float64(i) * dt
	}
	t[len(t)-1] = duration
	return t
}

// solve integrates with the classic fourth-order Runge-Kutta method.
func (md *model) solve(ctx context.Context, s *Scene, report func(float64, string)) ([]float64, [][]float64, error) {
	t := times(s.Duration, s.DT)
	sub := md.substeps(s.DT)
	if sub*float64(len(t)) > 2e9/float64(md.n+len(md.links)) {
		return nil, nil, errors.New("the system is too stiff for the built-in solver over this duration; shorten it or raise the smallest mass")
	}
	n := 2*md.n + 1
	y := make([]float64, n)
	for i, m := range s.Masses {
		y[i], y[md.n+i] = m.X0, m.V0
	}
	states := make([][]float64, n)
	for i := range states {
		states[i] = append(make([]float64, 0, len(t)), y[i])
	}
	k1, k2, k3, k4, tmp := make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n)
	stage := func(h float64, k []float64) []float64 {
		for i := range y {
			tmp[i] = y[i] + h*k[i]
		}
		return tmp
	}
	done := 0
	for step := 1; step < len(t); step++ {
		h := (t[step] - t[step-1]) / sub
		for j := range int(sub) {
			if done++; done%4096 == 0 && ctx.Err() != nil {
				return nil, nil, context.Cause(ctx)
			}
			now := t[step-1] + float64(j)*h
			md.deriv(now, y, k1)
			md.deriv(now+h/2, stage(h/2, k1), k2)
			md.deriv(now+h/2, stage(h/2, k2), k3)
			md.deriv(now+h, stage(h, k3), k4)
			for i := range y {
				y[i] += h / 6 * (k1[i] + 2*k2[i] + 2*k3[i] + k4[i])
			}
		}
		for i, v := range y {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, nil, errors.New("the solution grew without bound")
			}
			states[i] = append(states[i], v)
		}
		if step%(len(t)/20+1) == 0 {
			report(float64(step)/float64(len(t)), "integrating")
		}
	}
	return t, states, nil
}

func (md *model) results(s *Scene, t []float64, states [][]float64) *op.Result {
	n := md.n
	r := &op.Result{}
	var pos, vel []op.Series
	for i, m := range s.Masses {
		pos = append(pos, op.Line(m.Name, t, states[i]))
		vel = append(vel, op.Line(m.Name, t, states[n+i]))
	}
	r.Add(op.PlotView("Displacement", "time", "s", "displacement", "m", pos...), op.PlotView("Velocity", "time", "s", "velocity", "m/s", vel...))
	for i, name := range md.names {
		if i == 16 {
			r.Warnings = append(r.Warnings, "metrics cover the first 16 masses; the plots and states.csv hold all of them")
			break
		}
		peak := 0.0
		for _, x := range states[i] {
			peak = max(peak, math.Abs(x))
		}
		r.Set("peak_"+name, op.M(peak, "m", "largest displacement of "+s.Masses[i].Name))
		r.Set("final_"+name, op.M(states[i][len(t)-1], "m", "displacement of "+s.Masses[i].Name+" at the end"))
	}
	if md.drive >= 0 && md.omega > 0 {
		if period := 2 * math.Pi / md.omega; period <= s.Duration && period > 8*s.DT {
			from := sort.SearchFloat64s(t, s.Duration-period-s.DT/2)
			earlier := sort.SearchFloat64s(t, s.Duration/2-period-s.DT/2)
			half := sort.SearchFloat64s(t, s.Duration/2+s.DT/2)
			settled := s.Duration >= 2*period
			for i, name := range md.names[:min(n, 16)] {
				amp := harmonic(t[from:], states[i][from:], md.omega)
				r.Set("amplitude_"+name, op.M(amp, "m", "amplitude of "+s.Masses[i].Name+" at the drive frequency over the last period"))
				settled = settled && math.Abs(harmonic(t[earlier:half], states[i][earlier:half], md.omega)-amp) <= 0.01*amp
			}
			if !settled {
				r.Warnings = append(r.Warnings, "the amplitude is not steady yet: it changed by more than 1 % over the second half of the run; simulate longer to read the steady amplitude")
			}
		} else {
			r.Warnings = append(r.Warnings, "no amplitudes: record at least one whole drive period with 8 or more samples in it")
		}
	}
	for i, f := range md.frequencies() {
		if i == 6 {
			break
		}
		r.Set(fmt.Sprintf("frequency_%d", i+1), op.M(f, "Hz", "undamped natural frequency"))
	}
	energy := make([]float64, len(t))
	x, v := make([]float64, n), make([]float64, n)
	worst, scale := 0.0, 0.0
	for j := range t {
		for i := range n {
			x[i], v[i] = states[i][j], states[n+i][j]
		}
		energy[j] = md.energy(x, v)
		work := states[2*n][j]
		worst = max(worst, math.Abs(energy[j]-energy[0]-work))
		scale = max(scale, energy[j], math.Abs(work))
	}
	if scale > 0 {
		r.Set("energy_balance_error", op.M(worst/scale, "", "mismatch between stored energy, damper losses and drive work"))
	}
	r.Add(op.PlotView("Stored energy", "time", "s", "energy", "J", op.Line("kinetic + spring", t, energy)))
	if k, c := md.single(); n == 1 && k > 0 {
		m := md.m[0]
		zeta := c / (2 * math.Sqrt(k*m))
		r.Set("damping_ratio", op.M(zeta, "", "c / (2 sqrt(k m))"))
		if md.drive < 0 {
			exact := make([]float64, len(t))
			worst, peak := 0.0, 0.0
			for j := range t {
				exact[j] = closedForm(m, c, k, s.Masses[0].X0, s.Masses[0].V0, t[j])
				worst = max(worst, math.Abs(states[0][j]-exact[j]))
				peak = max(peak, math.Abs(exact[j]))
			}
			if peak > 0 {
				r.Set("closed_form_error", op.M(worst/peak, "", "largest difference from the exact solution over the peak"))
				line := op.Line("closed form", t, exact)
				line.Style = "dashed"
				r.Views[0].Plot.Series = append(r.Views[0].Plot.Series, line)
			}
		}
	}
	r.Add(md.animation(s, t, states))
	return r
}

// harmonic fits a*sin + b*cos + c at omega by least squares and returns the
// amplitude, which does not depend on where the samples fall.
func harmonic(t, y []float64, omega float64) float64 {
	var m [3][4]float64
	for i := range t {
		row := [4]float64{math.Sin(omega * t[i]), math.Cos(omega * t[i]), 1, y[i]}
		for a := range 3 {
			for b := range 4 {
				m[a][b] += row[a] * row[b]
			}
		}
	}
	for p := range 3 { // the normal matrix is positive definite, so no pivoting
		for r := range 3 {
			if r != p {
				f := m[r][p] / m[p][p]
				for c := range 4 {
					m[r][c] -= f * m[p][c]
				}
			}
		}
	}
	return math.Hypot(m[0][3]/m[0][0], m[1][3]/m[1][1])
}

// single returns the total stiffness and damping to the wall.
func (md *model) single() (k, c float64) {
	for _, l := range md.links {
		k, c = k+l.k, c+l.c
	}
	return k, c
}

// closedForm is the free response of m x” + c x' + k x = 0.
func closedForm(m, c, k, x0, v0, t float64) float64 {
	w0, g := math.Sqrt(k/m), c/(2*m)
	d := g*g - w0*w0
	switch {
	case math.Abs(d) <= 1e-12*w0*w0: // critical
		return math.Exp(-g*t) * (x0 + (v0+g*x0)*t)
	case d < 0:
		w := math.Sqrt(-d)
		return math.Exp(-g*t) * (x0*math.Cos(w*t) + (v0+g*x0)/w*math.Sin(w*t))
	}
	q := math.Sqrt(d)
	slow, fast := -w0*w0/(g+q), -(g + q)
	a := (v0 - fast*x0) / (slow - fast)
	return a*math.Exp(slow*t) + (x0-a)*math.Exp(fast*t)
}

// frequencies are the square roots of the eigenvalues of M^-1/2 K M^-1/2,
// found with cyclic Jacobi rotations.
func (md *model) frequencies() []float64 {
	n := md.n
	a := make([][]float64, n)
	for i := range a {
		a[i] = make([]float64, n)
	}
	for _, l := range md.links {
		if l.a >= 0 {
			a[l.a][l.a] += l.k / md.m[l.a]
		}
		if l.b >= 0 {
			a[l.b][l.b] += l.k / md.m[l.b]
		}
		if l.a >= 0 && l.b >= 0 {
			q := l.k / math.Sqrt(md.m[l.a]*md.m[l.b])
			a[l.a][l.b] -= q
			a[l.b][l.a] -= q
		}
	}
	for range 60 {
		off, diag := 0.0, 0.0
		for i := range n {
			diag += a[i][i] * a[i][i]
			for j := range i {
				off += a[i][j] * a[i][j]
			}
		}
		if off <= 1e-28*diag {
			break
		}
		for p := range n {
			for q := p + 1; q < n; q++ {
				if a[p][q] == 0 {
					continue
				}
				theta := (a[q][q] - a[p][p]) / (2 * a[p][q])
				t := math.Copysign(1, theta) / (math.Abs(theta) + math.Hypot(theta, 1))
				c := 1 / math.Hypot(t, 1)
				s := t * c
				for k := range n {
					a[k][p], a[k][q] = c*a[k][p]-s*a[k][q], s*a[k][p]+c*a[k][q]
				}
				for k := range n {
					a[p][k], a[q][k] = c*a[p][k]-s*a[q][k], s*a[p][k]+c*a[q][k]
				}
			}
		}
	}
	out := make([]float64, n)
	for i := range n {
		out[i] = math.Sqrt(max(a[i][i], 0)) / (2 * math.Pi)
	}
	sort.Float64s(out)
	return out
}

const animFrames = 300

// animation spreads the masses along the line; the spacing is for display.
func (md *model) animation(s *Scene, t []float64, states [][]float64) op.View {
	biggest := 0.0
	for i := range md.n {
		for _, x := range states[i] {
			biggest = max(biggest, math.Abs(x))
		}
	}
	gap := 4 * biggest
	if gap == 0 {
		gap = 1
	}
	stride := max(1, (len(t)+animFrames-1)/animFrames)
	var pick []int
	for j := 0; j < len(t); j += stride {
		pick = append(pick, j)
	}
	time := make(jsonx.Floats, len(pick))
	for f, j := range pick {
		time[f] = t[j]
	}
	place := func(i, j int) float64 { // the wall sits at 0
		if i < 0 {
			return 0
		}
		return gap*float64(i+1) + states[i][j]
	}
	var shapes []op.Shape
	for k, l := range md.links {
		sh := op.Shape{Name: fmt.Sprintf("%s-%s", s.Springs[k].A, s.Springs[k].B), Kind: "segment"}
		for _, j := range pick {
			sh.Frames = append(sh.Frames, jsonx.Floats{place(l.a, j), 0, place(l.b, j), 0})
		}
		shapes = append(shapes, sh)
	}
	for i, m := range s.Masses {
		sh := op.Shape{Name: m.Name, Kind: "rect", W: gap / 4, H: gap / 4}
		for _, j := range pick {
			sh.Frames = append(sh.Frames, jsonx.Floats{place(i, j), 0, 0})
		}
		shapes = append(shapes, sh)
	}
	return op.View{Type: op.ViewAnim, Title: "Motion (rest positions spread out for display)", Anim: &op.Anim{Time: time, Shapes: shapes, Unit: "m"}}
}

func writeStates(env *op.Env, s *Scene, t []float64, states [][]float64) error {
	path, err := env.Path("states.csv")
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	head := []string{"time_s"}
	for _, m := range s.Masses {
		head = append(head, m.Name+" x_m")
	}
	for _, m := range s.Masses {
		head = append(head, m.Name+" v_m_s")
	}
	head = append(head, "net work_J")
	_ = w.Write(head)
	row := make([]string, 1+len(states))
	for j := range t {
		row[0] = strconv.FormatFloat(t[j], 'g', -1, 64)
		for i := range states {
			row[1+i] = strconv.FormatFloat(states[i][j], 'g', -1, 64)
		}
		_ = w.Write(row)
	}
	w.Flush()
	return errors.Join(w.Error(), f.Close())
}
