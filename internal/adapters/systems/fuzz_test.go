package systems

import (
	"bytes"
	"testing"
)

func FuzzDescription(f *testing.F) {
	f.Add([]byte(`<?xml version="1.0"?><fmiModelDescription fmiVersion="2.0" modelName="m"><CoSimulation/><ModelVariables><ScalarVariable name="x" causality="output"><Real unit="m" start="1"/></ScalarVariable></ModelVariables></fmiModelDescription>`))
	f.Add([]byte(`<fmiModelDescription fmiVersion="3.0"><ModelVariables><Float64 name="x"/></ModelVariables></fmiModelDescription>`))
	f.Fuzz(func(_ *testing.T, data []byte) {
		if d, err := parseDescription(bytes.NewReader(data)); err == nil {
			d.unit("x")
			for _, v := range d.variables {
				displayUnit(v.unit)
			}
		}
	})
}
