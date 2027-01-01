package jsonx

import (
	"encoding/json"
	"math"
	"testing"
)

func TestFloatKeepsNaN(t *testing.T) {
	type m struct {
		Value Float `json:"value"`
	}
	b, err := json.Marshal(m{Float(math.NaN())})
	if err != nil || string(b) != `{"value":null}` {
		t.Fatalf("%s %v", b, err)
	}
	var got m
	if err := json.Unmarshal(b, &got); err != nil || !math.IsNaN(float64(got.Value)) {
		t.Fatalf("null read back as %v (%v)", got.Value, err)
	}
	if err := json.Unmarshal([]byte(`{"value":2.5}`), &got); err != nil || got.Value != 2.5 {
		t.Fatalf("%v %v", got, err)
	}
}
