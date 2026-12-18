// Package spring is the 1D mass-spring-damper scene: a chain of masses
// joined by linear springs and dampers, optionally tied to walls and driven
// by a sinusoidal force. A built-in RK4 integrator ships with Crimson; SciPy
// (solve_ivp, DOP853) is an optional, replaceable solver process.
package spring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/runs"
	"github.com/apv022/crimson/internal/solver"
)

// Mass is one body. X0 is its initial displacement from equilibrium.
type Mass struct {
	Name string  `json:"name"`
	Mass float64 `json:"mass"`
	X0   float64 `json:"x0"`
	V0   float64 `json:"v0"`
}

// Spring links A to B ("wall" or a mass name) with stiffness K and damping C.
type Spring struct {
	A string  `json:"a"`
	B string  `json:"b"`
	K float64 `json:"k"`
	C float64 `json:"c"`
}

// Drive is an optional force F(t) = Amplitude*sin(2*pi*Frequency*t) on Target.
type Drive struct {
	Target    string  `json:"target"`
	Amplitude float64 `json:"amplitude"`
	Frequency float64 `json:"frequency"`
}

// Sweep describes a parameter sweep stored with the scene.
type Sweep struct {
	Param string  `json:"param"`
	Start float64 `json:"start"`
	Stop  float64 `json:"stop"`
	Count int     `json:"count"`
}

// Scene is the .scene.json document.
type Scene struct {
	Format   string   `json:"format"`
	Type     string   `json:"type"`
	Title    string   `json:"title,omitempty"`
	Duration float64  `json:"duration"`
	DT       float64  `json:"dt"`
	Solver   string   `json:"solver,omitempty"` // "builtin" (default) or "scipy"
	Masses   []Mass   `json:"masses"`
	Springs  []Spring `json:"springs"`
	Drive    *Drive   `json:"drive,omitempty"`
	Sweep    *Sweep   `json:"sweep,omitempty"`
}

// Parse decodes and validates a scene.
func Parse(text string) (Scene, error) {
	var s Scene
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		return s, fmt.Errorf("scene JSON: %w", err)
	}
	return s, s.Validate()
}

// Validate checks the scene before solving.
func (s *Scene) Validate() error {
	if s.Type != "" && s.Type != "mass-spring" {
		return fmt.Errorf("scene type %q is not supported yet (only mass-spring)", s.Type)
	}
	if !(s.Duration > 0) || !(s.DT > 0) || s.Duration/s.DT > 200000 || math.IsInf(s.Duration, 0) {
		return errors.New("duration and output step must be positive, with at most 200,000 samples")
	}
	if len(s.Masses) == 0 || len(s.Masses) > 64 {
		return errors.New("a scene needs 1 to 64 masses")
	}
	names := map[string]bool{"wall": true}
	for i, m := range s.Masses {
		n := strings.TrimSpace(m.Name)
		if n == "" {
			return fmt.Errorf("mass %d needs a name", i+1)
		}
		if names[n] {
			return fmt.Errorf("mass name %q is used twice (or is the reserved name wall)", n)
		}
		names[n] = true
		if !(m.Mass > 0) || math.IsInf(m.Mass, 0) {
			return fmt.Errorf("%s: mass must be positive", n)
		}
		if !finite(m.X0) || !finite(m.V0) {
			return fmt.Errorf("%s: initial state must be finite", n)
		}
	}
	for i, sp := range s.Springs {
		if !names[sp.A] || !names[sp.B] {
			return fmt.Errorf("spring %d connects unknown ends %q and %q", i+1, sp.A, sp.B)
		}
		if sp.A == sp.B {
			return fmt.Errorf("spring %d connects %s to itself", i+1, sp.A)
		}
		if sp.K < 0 || sp.C < 0 || !finite(sp.K) || !finite(sp.C) {
			return fmt.Errorf("spring %d: stiffness and damping must be non-negative", i+1)
		}
	}
	if s.Drive != nil && s.Drive.Amplitude != 0 {
		if !names[s.Drive.Target] || s.Drive.Target == "wall" {
			return fmt.Errorf("drive target %q is not a mass", s.Drive.Target)
		}
		if !finite(s.Drive.Frequency) || s.Drive.Frequency < 0 {
			return errors.New("drive frequency must be non-negative")
		}
	}
	if s.Solver != "" && s.Solver != "builtin" && s.Solver != "scipy" {
		return fmt.Errorf("unknown solver %q (use builtin or scipy)", s.Solver)
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

type model struct {
	n     int
	m     []float64
	links []link
	drive int
	amp   float64
	omega float64
	f     []float64
}

type link struct {
	a, b int // -1 is wall
	k, c float64
}

func compile(s Scene) model {
	idx := map[string]int{"wall": -1}
	md := model{n: len(s.Masses), drive: -1, f: make([]float64, len(s.Masses))}
	for i, m := range s.Masses {
		idx[m.Name] = i
		md.m = append(md.m, m.Mass)
	}
	for _, sp := range s.Springs {
		md.links = append(md.links, link{idx[sp.A], idx[sp.B], sp.K, sp.C})
	}
	if s.Drive != nil && s.Drive.Amplitude != 0 {
		md.drive = idx[s.Drive.Target]
		md.amp = s.Drive.Amplitude
		md.omega = 2 * math.Pi * s.Drive.Frequency
	}
	return md
}

// deriv fills dy for state y = [x0..xn-1, v0..vn-1].
func (md *model) deriv(t float64, y, dy []float64) {
	n := md.n
	f := md.f
	for i := range f {
		f[i] = 0
	}
	pos := func(i int) float64 {
		if i < 0 {
			return 0
		}
		return y[i]
	}
	vel := func(i int) float64 {
		if i < 0 {
			return 0
		}
		return y[n+i]
	}
	for _, l := range md.links {
		// Force on b from the link; equal and opposite on a.
		fb := -l.k*(pos(l.b)-pos(l.a)) - l.c*(vel(l.b)-vel(l.a))
		if l.b >= 0 {
			f[l.b] += fb
		}
		if l.a >= 0 {
			f[l.a] -= fb
		}
	}
	if md.drive >= 0 {
		f[md.drive] += md.amp * math.Sin(md.omega*t)
	}
	for i := 0; i < n; i++ {
		dy[i] = y[n+i]
		dy[n+i] = f[i] / md.m[i]
	}
}

func (md *model) energy(y []float64) float64 {
	n := md.n
	e := 0.0
	for i := 0; i < n; i++ {
		e += 0.5 * md.m[i] * y[n+i] * y[n+i]
	}
	for _, l := range md.links {
		var xa, xb float64
		if l.a >= 0 {
			xa = y[l.a]
		}
		if l.b >= 0 {
			xb = y[l.b]
		}
		e += 0.5 * l.k * (xb - xa) * (xb - xa)
	}
	return e
}

// substep picks an internal RK4 step well inside the stability limit.
func (md *model) substep(dt float64) int {
	stiff := make([]float64, md.n)
	damp := make([]float64, md.n)
	for _, l := range md.links {
		for _, i := range []int{l.a, l.b} {
			if i >= 0 {
				stiff[i] += l.k
				damp[i] += l.c
			}
		}
	}
	rate := 0.0
	for i := 0; i < md.n; i++ {
		w := math.Sqrt(stiff[i] / md.m[i])
		rate = math.Max(rate, math.Max(2*w, damp[i]/md.m[i]))
	}
	rate = math.Max(rate, md.omega)
	h := dt
	if rate > 0 {
		h = math.Min(dt, 0.05/rate)
	}
	return int(math.Ceil(dt/h - 1e-9))
}

// SolveBuiltin integrates with classic RK4 and fixed substeps per output.
func SolveBuiltin(ctx context.Context, s Scene) ([]runs.Signal, error) {
	md := compile(s)
	n := md.n
	steps := int(math.Round(s.Duration / s.DT))
	if steps < 1 {
		steps = 1
	}
	sub := md.substep(s.DT)
	h := s.DT / float64(sub)
	y := make([]float64, 2*n)
	for i, m := range s.Masses {
		y[i], y[n+i] = m.X0, m.V0
	}
	t := []float64{0}
	pos := make([][]float64, n)
	vel := make([][]float64, n)
	energy := []float64{md.energy(y)}
	for i := 0; i < n; i++ {
		pos[i] = []float64{y[i]}
		vel[i] = []float64{y[n+i]}
	}
	k1, k2, k3, k4, tmp := make([]float64, 2*n), make([]float64, 2*n), make([]float64, 2*n), make([]float64, 2*n), make([]float64, 2*n)
	now := 0.0
	for step := 1; step <= steps; step++ {
		if step%256 == 0 && ctx.Err() != nil {
			return nil, solver.ErrCanceled
		}
		for k := 0; k < sub; k++ {
			md.deriv(now, y, k1)
			for i := range y {
				tmp[i] = y[i] + 0.5*h*k1[i]
			}
			md.deriv(now+0.5*h, tmp, k2)
			for i := range y {
				tmp[i] = y[i] + 0.5*h*k2[i]
			}
			md.deriv(now+0.5*h, tmp, k3)
			for i := range y {
				tmp[i] = y[i] + h*k3[i]
			}
			md.deriv(now+h, tmp, k4)
			for i := range y {
				y[i] += h / 6 * (k1[i] + 2*k2[i] + 2*k3[i] + k4[i])
			}
			now += h
		}
		now = float64(step) * s.DT
		for i := range y {
			if !finite(y[i]) {
				return nil, errors.New("the solution blew up (non-finite state); check stiffness and step")
			}
		}
		t = append(t, now)
		for i := 0; i < n; i++ {
			pos[i] = append(pos[i], y[i])
			vel[i] = append(vel[i], y[n+i])
		}
		energy = append(energy, md.energy(y))
	}
	return signals(s, t, pos, vel, energy), nil
}

func signals(s Scene, t []float64, pos, vel [][]float64, energy []float64) []runs.Signal {
	var out []runs.Signal
	for i, m := range s.Masses {
		out = append(out, runs.Signal{Label: m.Name + " position", Unit: "m", XLabel: "time", XUnit: "s", Time: t, Values: pos[i]})
	}
	for i, m := range s.Masses {
		out = append(out, runs.Signal{Label: m.Name + " velocity", Unit: "m/s", XLabel: "time", XUnit: "s", Time: t, Values: vel[i]})
	}
	if energy != nil {
		out = append(out, runs.Signal{Label: "spring + kinetic energy", Unit: "J", XLabel: "time", XUnit: "s", Time: t, Values: energy})
	}
	return out
}

// SolveSciPy runs the embedded scipy solver script in a separate process.
func SolveSciPy(ctx context.Context, s Scene, script, projectRoot string, log io.Writer) ([]runs.Signal, error) {
	py, src, err := solver.Python(projectRoot)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(log, "$ %s (%s) spring_scipy.py\n", py, src)
	in, _ := json.Marshal(s)
	// sys.path[0] is the solvers directory, not the project, so the
	// project cannot shadow numpy/scipy; user-site packages stay visible.
	cmd := exec.Command(py, script)
	cmd.Dir = projectRoot
	res, err := solver.Run(ctx, cmd, in, log, false, 5*time.Minute)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, &solver.ErrMissing{Name: "Python 3", Hint: "Install python3 or set CRIMSON_PYTHON."}
		}
		return nil, err
	}
	var out struct {
		OK      bool        `json:"ok"`
		Missing bool        `json:"missing"`
		Error   string      `json:"error"`
		T       []float64   `json:"t"`
		Pos     [][]float64 `json:"pos"`
		Vel     [][]float64 `json:"vel"`
	}
	if jerr := json.Unmarshal(res.Stdout, &out); jerr != nil {
		return nil, fmt.Errorf("SciPy solver returned no result (exit %d)", res.ExitCode)
	}
	if out.Missing {
		return nil, &solver.ErrMissing{Name: "SciPy", Hint: fmt.Sprintf("Install it for %s (pip install scipy), switch the scene's solver to built-in, or set CRIMSON_PYTHON.", py)}
	}
	if !out.OK {
		return nil, errors.New(out.Error)
	}
	md := compile(s)
	energy := make([]float64, len(out.T))
	y := make([]float64, 2*md.n)
	for k := range out.T {
		for i := 0; i < md.n; i++ {
			y[i], y[md.n+i] = out.Pos[i][k], out.Vel[i][k]
		}
		energy[k] = md.energy(y)
	}
	return signals(s, out.T, out.Pos, out.Vel, energy), nil
}
