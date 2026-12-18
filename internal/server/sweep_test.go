package server

import (
	"encoding/json"
	"testing"
)

func TestSetParam(t *testing.T) {
	doc := []byte(`{"masses":[{"name":"wheel","mass":40}],"springs":[{"k":1,"c":2},{"k":3,"c":4}],"components":[{"ref":"R1","value":1000}]}`)
	cases := []struct {
		path string
		get  func(m map[string]any) any
	}{
		{"springs[1].c", func(m map[string]any) any { return m["springs"].([]any)[1].(map[string]any)["c"] }},
		{"masses[wheel].mass", func(m map[string]any) any { return m["masses"].([]any)[0].(map[string]any)["mass"] }},
		{"components[R1].value", func(m map[string]any) any { return m["components"].([]any)[0].(map[string]any)["value"] }},
	}
	for _, c := range cases {
		out, err := setParam(doc, c.path, 7.5)
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		var m map[string]any
		_ = json.Unmarshal(out, &m)
		if c.get(m) != 7.5 {
			t.Errorf("%s not set: %s", c.path, out)
		}
	}
	for _, bad := range []string{"springs[9].c", "masses[nobody].mass", "duration.x", ""} {
		if _, err := setParam(doc, bad, 1); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestSweepValues(t *testing.T) {
	v, err := sweepValues(0, 1, 5)
	if err != nil || len(v) != 5 || v[4] != 1 || v[2] != 0.5 {
		t.Fatalf("got %v %v", v, err)
	}
	if _, err := sweepValues(0, 1, 1); err == nil {
		t.Error("count 1 should be rejected")
	}
	if _, err := sweepValues(0, 1, 500); err == nil {
		t.Error("count 500 should be rejected")
	}
}

func TestShortParam(t *testing.T) {
	for in, want := range map[string]string{"components[R1].value": "R1", "masses[body].mass": "body.mass", "springs[1].c": "springs[1].c", "duration": "duration"} {
		if got := shortParam(in); got != want {
			t.Errorf("shortParam(%q) = %q, want %q", in, got, want)
		}
	}
}
