package units

import (
	"math"
	"strings"
	"testing"
)

func TestConvert(t *testing.T) {
	cases := []struct {
		in   any
		want string
		v    float64
	}{
		{"4.7 uF", "F", 4.7e-6},
		{"4.7µF", "F", 4.7e-6},
		{"10 kohm", "ohm", 1e4},
		{"10 kΩ", "ohm", 1e4},
		{"100 mH", "H", 0.1},
		{"25 degC", "K", 298.15},
		{"300 K", "degC", 26.85},
		{"9.81 m/s^2", "m/s^2", 9.81},
		{"1 N/mm^2", "Pa", 1e6},
		{"210 GPa", "Pa", 2.1e11},
		{"1 g/cm^3", "kg/m^3", 1000},
		{"90 deg", "rad", math.Pi / 2},
		{"60 rpm", "rad/s", 2 * math.Pi},
		{"1.2 J/(kg*K)", "J/kg/K", 1.2},
		{"3 km", "m", 3000},
		{"2", "s", 2},
		{5.0, "V", 5},
		{"1e3 mm", "m", 1},
		{"12 %", "", 0.12},
		{"1 kN*m", "N*m", 1000},
		{"5 min", "s", 300},
		{"7 W/m^2", "W/m^2", 7},
		{"0.5 kg*m^2", "kg*m^2", 0.5},
		{"1 mm^2", "m^2", 1e-6},
	}
	for _, c := range cases {
		got, err := Convert(c.in, c.want)
		if err != nil {
			t.Errorf("Convert(%v, %q): %v", c.in, c.want, err)
			continue
		}
		if math.Abs(got-c.v) > 1e-9*math.Max(1, math.Abs(c.v)) {
			t.Errorf("Convert(%v, %q) = %g, want %g", c.in, c.want, got, c.v)
		}
	}
}

func TestDimensionErrors(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"5 V", "A"}, {"1 Hz", "rad/s"}, {"3 m", "s"}, {"2 kg", "N"}, {"1 xyz", "m"}, {"abc", "m"}, {"1 m^99", "m"},
	} {
		if v, err := Convert(c.in, c.want); err == nil {
			t.Errorf("Convert(%q, %q) = %g, want an error", c.in, c.want, v)
		}
	}
	_, err := Convert("5 V", "A")
	if err == nil || !strings.Contains(err.Error(), "expected A") {
		t.Fatalf("unhelpful error: %v", err)
	}
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		v    float64
		u    string
		want string
	}{{4.7e-6, "F", "4.7 uF"}, {1591.55, "Hz", "1.592 kHz"}, {0.002, "s", "2 ms"}, {0.5, "m", "0.5 m"}, {3, "", "3"}, {2e11, "Pa", "200 GPa"}} {
		if got := Format(c.v, c.u); got != c.want {
			t.Errorf("Format(%g, %q) = %q, want %q", c.v, c.u, got, c.want)
		}
	}
}

func TestDecibelsStayApart(t *testing.T) {
	if v, err := Convert("-3 dB", "dB"); err != nil || v != -3 {
		t.Fatal(v, err)
	}
	if v, err := Convert(-3.0, "dB"); err != nil || v != -3 {
		t.Fatal(v, err)
	}
	for _, c := range [][2]string{{"3 dB", ""}, {"3 %", "dB"}} {
		if v, err := Convert(c[0], c[1]); err == nil {
			t.Fatalf("%v became %g", c, v)
		}
	}
}
