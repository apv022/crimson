package cfd

import (
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
)

// solverLog reads what OpenFOAM programs print: residuals, continuity errors,
// Courant numbers, convergence and fatal errors.
type solverLog struct {
	dir    string
	onTime func(l *solverLog) // called when a time step or iteration ends

	time      float64
	steps     int
	cur       map[string]float64 // first initial residual of each field in this step
	fields    []string
	hist      []sample
	newest    map[string]float64 // residuals of the last finished step
	stride    int
	cont      float64 // sum of local continuity errors, last seen
	courant   float64
	converged bool
	ended     bool
	sigfpe    bool
	bad       bool // a residual was not a finite number
	fatal     *op.Diagnostic
	inFatal   int
	warnings  int
}

type sample struct {
	time  float64
	step  int
	res   map[string]float64
	local float64
}

const maxSamples = 4000

var (
	timeRe    = regexp.MustCompile(`^Time = ([-+0-9.eE]+)s?$`)
	solveRe   = regexp.MustCompile(`Solving for (\S+), Initial residual = (\S+), Final residual = (\S+), No Iterations (\d+)`)
	contRe    = regexp.MustCompile(`continuity errors : sum local = ([^,\s]+)`)
	courantRe = regexp.MustCompile(`^Courant Number mean: \S+ max: (\S+)`)
	convRe    = regexp.MustCompile(`solution converged in (\d+) iterations`)
	fileRe    = regexp.MustCompile(`^file: (.+?) (?:at|from) line (\d+)`)
)

// Write implements io.Writer; the sandbox writes whole lines.
func (l *solverLog) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimSuffix(string(p), "\n"), "\n") {
		l.line(line)
	}
	return len(p), nil
}

func (l *solverLog) line(s string) {
	s = strings.TrimRight(s, " \r")
	if l.inFatal > 0 {
		l.fatalLine(s)
		return
	}
	switch {
	case strings.HasPrefix(s, "--> FOAM FATAL"):
		if l.fatal == nil {
			l.fatal = &op.Diagnostic{Severity: "error"}
			l.inFatal = 1
		}
	case strings.HasPrefix(s, "--> FOAM Warning"):
		l.warnings++
	case strings.HasPrefix(s, "Time = "):
		if m := timeRe.FindStringSubmatch(s); m != nil {
			l.flush()
			l.time, _ = strconv.ParseFloat(m[1], 64)
			l.steps++
			l.cur = map[string]float64{}
		}
	case s == "End" || strings.HasPrefix(s, "End:"):
		l.ended = true
		l.flush()
	case strings.Contains(s, "sigFpe") || strings.Contains(s, "Floating point exception (core"):
		l.sigfpe = true
	default:
		if m := solveRe.FindStringSubmatch(s); m != nil && l.cur != nil {
			v, err := strconv.ParseFloat(m[2], 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				l.bad = true
				return
			}
			if _, seen := l.cur[m[1]]; !seen {
				l.cur[m[1]] = v
				if !slices.Contains(l.fields, m[1]) && len(l.fields) < 24 {
					l.fields = append(l.fields, m[1])
				}
			}
		} else if m := contRe.FindStringSubmatch(s); m != nil {
			l.cont, _ = strconv.ParseFloat(m[1], 64)
		} else if m := courantRe.FindStringSubmatch(s); m != nil {
			l.courant, _ = strconv.ParseFloat(m[1], 64)
		} else if convRe.MatchString(s) {
			l.converged = true
			l.flush()
		}
	}
}

func (l *solverLog) fatalLine(s string) {
	l.inFatal++
	if m := fileRe.FindStringSubmatch(s); m != nil {
		l.fatal.File = l.relative(m[1])
		l.fatal.Line, _ = strconv.Atoi(m[2])
	} else if t := strings.TrimSpace(s); t == "FOAM exiting" || t == "FOAM aborting" || strings.HasPrefix(t, "/*") || l.inFatal > 40 {
		l.inFatal = 0
	} else if t != "" && !strings.HasPrefix(t, "From ") && !strings.HasPrefix(t, "in file ") && len(l.fatal.Message) < 600 {
		l.fatal.Message = strings.TrimSpace(l.fatal.Message + " " + t)
	}
}

// relative turns the absolute file name of an error into one inside the case.
func (l *solverLog) relative(f string) string {
	f = strings.TrimSuffix(f, ".")
	if i := strings.LastIndex(f, "/"+l.dir+"/"); l.dir != "" && i >= 0 {
		return f[i+1:]
	}
	if filepath.IsAbs(f) {
		return filepath.Base(f)
	}
	return filepath.ToSlash(filepath.Join(l.dir, f))
}

// flush ends the current step.
func (l *solverLog) flush() {
	if len(l.cur) == 0 {
		return
	}
	if l.stride == 0 {
		l.stride = 1
	}
	if l.steps%l.stride == 0 || l.converged || l.ended {
		l.hist = append(l.hist, sample{l.time, l.steps, l.cur, l.cont})
	}
	if len(l.hist) >= maxSamples { // keep every other sample of a long run
		kept := l.hist[:0]
		for i, s := range l.hist {
			if i%2 == 1 {
				kept = append(kept, s)
			}
		}
		l.hist, l.stride = kept, l.stride*2
	}
	if l.onTime != nil {
		l.onTime(l)
	}
	l.newest, l.cur = l.cur, nil
}

// residual is the largest initial residual of the newest finished step.
func (l *solverLog) residual() float64 {
	r := math.NaN()
	for _, v := range l.final() {
		if !(v <= r) {
			r = v
		}
	}
	return r
}

// final lists the initial residuals of the newest finished step.
func (l *solverLog) final() map[string]float64 {
	if len(l.cur) > 0 {
		return l.cur
	}
	return l.newest
}

// view plots the residual history.
func (l *solverLog) view(xLabel, xUnit string) op.View {
	v := op.PlotView("Residuals", xLabel, xUnit, "initial residual", "")
	v.Plot.Y.Log = true
	for _, f := range l.fields {
		var x, y []float64
		for _, s := range l.hist {
			if r, ok := s.res[f]; ok && r > 0 {
				at := s.time
				if xUnit == "" {
					at = float64(s.step)
				}
				x, y = append(x, at), append(y, r)
			}
		}
		if len(x) > 0 {
			v.Plot.Series = append(v.Plot.Series, op.Line(f, x, y))
		}
	}
	return v
}

// continuityView plots the mass error the solver reports each step.
func (l *solverLog) continuityView(xLabel, xUnit string) op.View {
	var x, y []float64
	for _, s := range l.hist {
		if s.local > 0 {
			at := s.time
			if xUnit == "" {
				at = float64(s.step)
			}
			x, y = append(x, at), append(y, s.local)
		}
	}
	v := op.PlotView("Continuity error", xLabel, xUnit, "sum of local errors", "", op.Line("sum local", x, y))
	v.Plot.Y.Log = true
	return v
}
