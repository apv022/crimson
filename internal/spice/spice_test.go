package spice

import (
	"strings"
	"testing"
)

func TestParseNumber(t *testing.T) {
	cases := map[string]float64{"10k": 1e4, "4.7u": 4.7e-6, "2meg": 2e6, "1e-3": 1e-3, "5": 5, "100n": 1e-7, "3m": 3e-3}
	for in, want := range cases {
		got, err := ParseNumber(in)
		if err != nil || abs(got-want) > 1e-12*abs(want) {
			t.Errorf("ParseNumber(%q) = %g, %v; want %g", in, got, err, want)
		}
	}
	if _, err := ParseNumber("abc"); err == nil {
		t.Error("expected an error for abc")
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

const rc = `{"title":"rc","components":[
 {"ref":"V1","kind":"V","n1":"in","n2":"0","value":5,"sourceMode":"step"},
 {"ref":"R1","kind":"R","n1":"in","n2":"out","value":1000},
 {"ref":"C1","kind":"C","n1":"out","n2":"gnd","value":1e-6}],"duration":0.005,"timeStep":1e-6}`

func TestNetlist(t *testing.T) {
	c, err := Parse(rc, "rc.crimson-circuit.json")
	if err != nil {
		t.Fatal(err)
	}
	n, err := Normalize(c)
	if err != nil {
		t.Fatal(err)
	}
	net, _ := Netlist(n, "out.dat")
	for _, want := range []string{"R1 in out 1000", "C1 out 0 1e-06", "PULSE", "tran 1e-06 0.005", "wrdata out.dat", ".options interp"} {
		if !strings.Contains(net, want) {
			t.Errorf("netlist is missing %q:\n%s", want, net)
		}
	}
	if got := strings.Join(Nodes(n), ","); got != "in,out" {
		t.Errorf("nodes = %s", got)
	}
}

func TestNormalizeRejectsFloating(t *testing.T) {
	c, _ := Parse(`{"components":[{"ref":"V1","kind":"V","n1":"a","n2":"0","value":1},{"ref":"R1","kind":"R","n1":"b","n2":"c","value":1}],"duration":1,"timeStep":0.01}`, "x.json")
	if _, err := Normalize(c); err == nil {
		t.Error("expected an error for a part with no path to ground")
	}
	c, _ = Parse(`{"components":[{"ref":"R1","kind":"R","n1":"a","n2":"0","value":-5},{"ref":"V1","kind":"V","n1":"a","n2":"0","value":1}],"duration":1,"timeStep":0.01}`, "x.json")
	if _, err := Normalize(c); err == nil {
		t.Error("expected an error for a negative resistor")
	}
}

func TestImportNetlist(t *testing.T) {
	c, err := Parse("* legacy\nV1 vin 0 PULSE(0 5 0 1n 1n 1 2)\nR1 vin n1 10\nL1 n1 n2 10m\nC1 n2 0 4.7u\n.tran 10u 5m\n.end\n", "old.cir")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Components) != 4 || abs(c.Duration-5e-3) > 1e-12 || abs(c.TimeStep-1e-5) > 1e-15 {
		t.Fatalf("got %+v", c)
	}
	if c.Components[3].Value != 4.7e-6 {
		t.Errorf("C1 = %g", c.Components[3].Value)
	}
}

func TestParseWrdata(t *testing.T) {
	sig, err := ParseWrdata(" time v(out) i(v1)\n 0 0 0\n 1e-3 2.5 -1e-3\n 2e-3 4 -5e-4\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(sig) != 2 || sig[0].Label != "V(out)" || sig[1].Label != "I(V1)" || sig[0].Values[2] != 4 || sig[0].Time[1] != 1e-3 {
		t.Fatalf("got %+v", sig)
	}
}
