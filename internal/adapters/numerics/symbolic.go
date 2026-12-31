package numerics

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"math"
	"math/cmplx"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/adapters/pylib"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
)

//go:embed symbolic.py
var symbolicPy string

func runSymbolic(ctx context.Context, env *op.Env) (*op.Result, error) {
	v, err := pylib.Constants(env, "values")
	if err != nil {
		return nil, err
	}
	res, err := pylib.Job{Name: "symbolic", Source: symbolicPy, Needs: []string{"mpmath", "numpy", "scipy", "sympy"}, Extra: map[string]any{"values": v}}.Run(ctx, env)
	if err != nil || !env.Bool("cross_check") {
		return res, err
	}
	return res, crossCheck(ctx, env, res)
}

// crossCheck runs the Maxima job that symbolic.py generated from the checked
// syntax tree and compares its numbers with SymPy's.
func crossCheck(ctx context.Context, env *op.Env, res *op.Result) error {
	mx, err := env.Tool("maxima")
	if err != nil {
		return err
	}
	work, err := env.Path(".crimson/crosscheck.json")
	if err != nil {
		return err
	}
	var want struct {
		Values    [][2]float64 `json:"values"`
		Solutions [][2]float64 `json:"solutions"`
	}
	if err := jsonx.ReadFile(work, &want); err != nil {
		return err
	}
	var out bytes.Buffer
	if _, err := env.Exec(ctx, mx, sandbox.Cmd{Args: []string{"--very-quiet", "--batch=crosscheck.mac"}, Stdin: strings.NewReader(""), Stdout: &out}); err != nil {
		if ctx.Err() != nil {
			return err
		}
		res.Warnings = append(res.Warnings, "the Maxima cross-check did not finish: "+firstLine(err))
		return nil
	}
	got := map[int]complex128{}
	var solutions []complex128
	ended := false
	for _, line := range strings.Split(out.String(), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "@@v":
			if len(f) == 4 {
				i, err := strconv.Atoi(f[1])
				if z, ok := number(f[2], f[3]); ok && err == nil {
					got[i] = z
				}
			}
		case "@@s":
			if len(f) == 3 {
				if z, ok := number(f[1], f[2]); ok {
					solutions = append(solutions, z)
				}
			}
		case "@@end":
			ended = true
		}
	}
	worst, compared := 0.0, 0
	for i, w := range want.Values {
		if z, ok := got[i]; ok {
			worst = math.Max(worst, relative(z, complex(w[0], w[1])))
			compared++
		}
	}
	for _, w := range want.Solutions {
		best := math.Inf(1)
		for _, z := range solutions {
			best = math.Min(best, relative(z, complex(w[0], w[1])))
		}
		if len(solutions) > 0 {
			worst = math.Max(worst, best)
			compared++
		}
	}
	if len(solutions) > 0 && len(solutions) != len(want.Solutions) {
		res.Warnings = append(res.Warnings, "Maxima listed "+strconv.Itoa(len(solutions))+" solutions and SymPy "+strconv.Itoa(len(want.Solutions))+" (repeated or complex solutions may be counted differently)")
	}
	if !ended || compared == 0 {
		res.Warnings = append(res.Warnings, "Maxima gave no result that could be compared")
		return nil
	}
	res.Set("maxima_difference", op.M(worst, "", "largest relative difference between Maxima and SymPy"))
	res.Set("maxima_points", op.M(float64(compared), "", "values compared with Maxima"))
	if worst > 1e-8 {
		res.Warnings = append(res.Warnings, "Maxima and SymPy disagree; check the assumptions and the range")
	}
	return nil
}

func firstLine(err error) string {
	s := err.Error()
	var x *op.ExitError
	if errors.As(err, &x) && x.Tail != "" {
		s = x.Tail
	}
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func number(re, im string) (complex128, bool) {
	a, err1 := strconv.ParseFloat(re, 64)
	b, err2 := strconv.ParseFloat(im, 64)
	return complex(a, b), err1 == nil && err2 == nil
}

func relative(a, b complex128) float64 {
	d := cmplx.Abs(a - b)
	return d / math.Max(math.Max(cmplx.Abs(a), cmplx.Abs(b)), 1e-9)
}
