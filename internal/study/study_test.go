package study

import (
	"reflect"
	"strings"
	"testing"
)

func TestSweepExpand(t *testing.T) {
	got, err := (&Sweep{Param: "r", From: "10 ohm", To: "1 kohm", Steps: 3, Log: true}).Expand()
	if err != nil {
		t.Fatal(err)
	}
	want := []any{"10 ohm", "100 ohm", "1000 ohm"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	got, _ = (&Sweep{Param: "n", From: 1.0, To: 2.0, Steps: 3}).Expand()
	if !reflect.DeepEqual(got, []any{1.0, 1.5, 2.0}) {
		t.Fatalf("got %v", got)
	}
	if _, err := (&Sweep{Param: "n", From: "1 m", To: "2 s", Steps: 3}).Expand(); err == nil {
		t.Fatal("mixed units accepted")
	}
}

func TestSetPath(t *testing.T) {
	in := map[string]any{"components": []any{map[string]any{"ref": "R1", "value": 1.0}}, "a": map[string]any{"b": 1.0}}
	out, err := Set(in, "components[R1].value", "2 kohm")
	if err != nil {
		t.Fatal(err)
	}
	if out["components"].([]any)[0].(map[string]any)["value"] != "2 kohm" || in["components"].([]any)[0].(map[string]any)["value"] != 1.0 {
		t.Fatalf("%v %v", out, in)
	}
	if out, err = Set(in, "a.b", 3.0); err != nil || out["a"].(map[string]any)["b"] != 3.0 {
		t.Fatal(out, err)
	}
	if _, err := Set(in, "components[R9].value", 1); err == nil {
		t.Fatal("missing item accepted")
	}
}

// A bare number is in the parameter's own unit, which a neighbour's unit must
// not silently change.
func TestSweepRefusesHalfUnits(t *testing.T) {
	for _, w := range []Sweep{
		{From: 1.0, To: "5 mm", Steps: 3}, {From: "1 mm", To: 5.0, Steps: 3}, {From: 0.0, To: "50 degC", Steps: 3},
		{Values: []any{"10 mm", 5.0}},
	} {
		w.Param = "x"
		if got, err := w.Expand(); err == nil {
			t.Errorf("%+v became %v", w, got)
		}
	}
	for _, c := range []struct {
		w    Sweep
		want []any
	}{
		{Sweep{From: 0.0, To: "5 mm", Steps: 2}, []any{"0 mm", "5 mm"}},
		{Sweep{From: "0 degC", To: "300 K", Steps: 2}, []any{"0 degC", "26.85 degC"}},
		{Sweep{Values: []any{"1 cm", "5 mm"}}, []any{"1 cm", "5 mm"}},
		{Sweep{Values: []any{"upwind", "linear"}}, []any{"upwind", "linear"}},
	} {
		c.w.Param = "x"
		if got, err := c.w.Expand(); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: %v, %v", c.w, got, err)
		}
	}
}

// The path of an override holds dots of its own.
func TestDottedItemNames(t *testing.T) {
	params := map[string]any{"overrides": []any{map[string]any{"name": "control.kp", "value": 1.0}, map[string]any{"name": "actuators.shoulder.gear", "value": 100.0}}}
	got, err := Set(params, "overrides[actuators.shoulder.gear].value", 80.0)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := Lookup(got, "overrides[actuators.shoulder.gear].value"); err != nil || v != 80.0 {
		t.Fatal(v, err)
	}
	if v, _ := Lookup(got, "overrides[control.kp].value"); v != 1.0 {
		t.Fatal("the wrong item changed", got)
	}
	if v, _ := Lookup(params, "overrides[actuators.shoulder.gear].value"); v != 100.0 {
		t.Fatal("the original changed")
	}
	if _, err := Set(params, "overrides[control.ki].value", 1.0); err == nil || !strings.Contains(err.Error(), "control.kp") {
		t.Fatalf("the message should name what is there: %v", err)
	}
	for _, bad := range []string{"", "a..b", "a.", ".a", "a[", "a[x]b", "a[]"} {
		if _, err := Set(params, bad, 1.0); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
