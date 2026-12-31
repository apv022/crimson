package checks

import (
	"testing"

	"github.com/apv022/crimson/internal/op"
)

func TestEvaluate(t *testing.T) {
	m := map[string]op.Metric{
		"f0":   op.M(1591.5, "Hz", ""),
		"tip":  op.M(0.0019, "m", ""),
		"T":    op.M(300, "K", ""),
		"kind": {Text: "underdamped"},
	}
	for _, c := range []struct {
		c    Check
		want string
	}{
		{Check{Metric: "f0", Op: "within", Value: "1.59 kHz", Tolerance: "0.5 %"}, Pass},
		{Check{Metric: "f0", Op: "==", Value: "1.6 kHz", Tolerance: "1 Hz"}, Fail},
		{Check{Metric: "tip", Op: "<=", Value: "2 mm"}, Pass},
		{Check{Metric: "tip", Op: ">=", Value: "2 mm"}, Fail},
		{Check{Metric: "tip", Op: "between", Value: []any{"1 mm", "3 mm"}}, Pass},
		{Check{Metric: "T", Op: "==", Value: "26.85 degC"}, Pass},
		{Check{Metric: "f0", Op: "<=", Value: "5 V"}, Unknown},
		{Check{Metric: "nope", Op: "<=", Value: 1}, Unknown},
		{Check{Metric: "kind", Op: "==", Value: "Underdamped"}, Pass},
	} {
		if got := Evaluate(c.c, m); got.Status != c.want {
			t.Errorf("%+v: got %+v, want %s", c.c, got, c.want)
		}
	}
}
