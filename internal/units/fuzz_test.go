package units

import "testing"

func FuzzUnits(f *testing.F) {
	for _, s := range []string{"kg*m^2/s", "N/(mm^2)", "1/s", "m^-2", "((((m))))", "10 kΩ", "µm"} {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, s string) {
		_, _ = ParseUnit(s)
		_, _ = Split(s)
		_, _ = Convert(s, "m")
	})
}
