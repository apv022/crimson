package spring

import (
	"context"
	"math"
	"strconv"
	"testing"
)

func scene(c float64) Scene {
	s, err := Parse(`{"type":"mass-spring","duration":10,"dt":0.01,"masses":[{"name":"m","mass":1,"x0":0.1}],"springs":[{"a":"wall","b":"m","k":40,"c":` + ftoa(c) + `}]}`)
	if err != nil {
		panic(err)
	}
	return s
}

func ftoa(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func TestUndampedConservesEnergyAndPeriod(t *testing.T) {
	sig, err := SolveBuiltin(context.Background(), scene(0))
	if err != nil {
		t.Fatal(err)
	}
	e := sig[len(sig)-1].Values
	if d := math.Abs(e[len(e)-1]-e[0]) / e[0]; d > 1e-6 {
		t.Errorf("energy drift %.2g", d)
	}
	// x(t) = 0.1 cos(sqrt(40) t)
	x := sig[0]
	for i := 0; i < len(x.Time); i += 97 {
		want := 0.1 * math.Cos(math.Sqrt(40)*x.Time[i])
		if math.Abs(x.Values[i]-want) > 1e-5 {
			t.Fatalf("x(%g) = %g, want %g", x.Time[i], x.Values[i], want)
		}
	}
}

func TestDampingDecays(t *testing.T) {
	sig, err := SolveBuiltin(context.Background(), scene(2))
	if err != nil {
		t.Fatal(err)
	}
	e := sig[len(sig)-1].Values
	if e[len(e)-1] > e[0]*0.01 {
		t.Errorf("energy did not decay: %g -> %g", e[0], e[len(e)-1])
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SolveBuiltin(ctx, scene(0)); err == nil {
		t.Error("expected a cancelled solve to fail")
	}
}

func TestValidate(t *testing.T) {
	for _, bad := range []string{
		`{"duration":1,"dt":0.01,"masses":[{"name":"m","mass":0}],"springs":[]}`,
		`{"duration":1,"dt":0.01,"masses":[{"name":"m","mass":1}],"springs":[{"a":"wall","b":"ghost","k":1}]}`,
		`{"duration":-1,"dt":0.01,"masses":[{"name":"m","mass":1}],"springs":[]}`,
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("expected an error for %s", bad)
		}
	}
}

