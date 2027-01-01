package schema

import (
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	s := Obj(
		R("r", Qty("Resistance", "ohm").Pos()),
		F("c", Qty("Capacitance", "F").With("1 uF")),
		F("kind", Pick("Kind", "low", "high")),
		F("n", Int("Points").With(10).Range(2, 100)),
		F("parts", ArrayOf("Parts", Obj(R("v", Qty("V", "V"))))),
		F("file", FilePath("Netlist", ".cir")),
	)
	out, err := s.ResolveObject(map[string]any{"r": "2.2 kohm", "parts": []any{map[string]any{"v": "5 V"}}, "file": "models/a.cir"})
	if err != nil {
		t.Fatal(err)
	}
	if out["r"] != 2200.0 || out["c"] != 1e-6 || out["kind"] != "low" || out["n"] != 10.0 {
		t.Fatalf("unexpected %v", out)
	}
	var files []string
	if err := s.Walk(out, func(p, v string, _ *Schema) error { files = append(files, p+"="+v); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "file=models/a.cir" {
		t.Fatalf("files %v", files)
	}
	for _, bad := range []map[string]any{
		{}, {"r": "5 V"}, {"r": -1.0}, {"r": 1.0, "n": 1.5}, {"r": 1.0, "kind": "mid"}, {"r": 1.0, "typo": 1.0},
		{"r": 1.0, "parts": []any{map[string]any{}}},
	} {
		if _, err := s.ResolveObject(bad); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}
	_, err = s.ResolveObject(map[string]any{"r": "5 V"})
	if !strings.HasPrefix(err.Error(), "r: expected ohm") {
		t.Fatalf("message: %v", err)
	}
}
