package study

import (
	"reflect"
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
