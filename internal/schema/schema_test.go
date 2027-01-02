package schema

import (
	"encoding/json"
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

func TestTypedGroups(t *testing.T) {
	group := Obj(R("param", Str("")), F("from", Raw("", "number", "string")), F("size", OneOf("", "h", "n"))).Optional()
	s := Obj(F("sweep", group), F("list", ArrayOf("", group)))
	for given, want := range map[string]string{
		`{}`:                                    `{}`,
		`{"sweep":{}}`:                          `{}`,
		`{"sweep":null}`:                        `{}`,
		`{"sweep":{"param":"x","from":"1 mm"}}`: `{"sweep":{"from":"1 mm","param":"x"}}`, // kept as written
		`{"sweep":{"param":"x","from":1}}`:      `{"sweep":{"from":1,"param":"x"}}`,
		`{"sweep":{"param":"x","size":""}}`:     `{"sweep":{"param":"x"}}`,
		`{"sweep":{"from":1}}`:                  "sweep.param: is required",
		`{"sweep":{"param":"x","size":"k"}}`:    "sweep.size: must be one of h, n",
		`{"sweep":{"param":"x","from":[1]}}`:    "sweep.from: expected number or string, got a list",
		`{"sweep":{"param":"x","form":1}}`:      "sweep.form: unknown parameter (known: param, from, size)",
		`{"sweep":"x"}`:                         `sweep: expected an object, got "x"`,
		`{"list":[{"param":"x"},{"param":5}]}`:  "list[1].param: expected text, got a number",
		`{"list":{"param":"x"}}`:                "list: expected a list, got an object",
	} {
		var m map[string]any
		if err := json.Unmarshal([]byte(given), &m); err != nil {
			t.Fatal(err)
		}
		out, err := s.ResolveObject(m)
		got := ""
		if err != nil {
			got = err.Error()
		} else {
			b, _ := json.Marshal(out)
			got = string(b)
		}
		if got != want {
			t.Errorf("%s: got %s, want %s", given, got, want)
		}
	}
	b, _ := json.Marshal(Obj(F("a", Obj(R("b", Qty("", "m").Pos())).As("as in run")), F("c", Qty("C", "m").Range(0, 2))).JSONSchema())
	for _, want := range []string{`"a":{"description":"(as in run)","type":"object"}`, `"maximum":2`, `"type":["number","string"]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
}
