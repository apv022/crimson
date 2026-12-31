package fem

import (
	"errors"

	"github.com/apv022/crimson/internal/schema"
)

// Material holds the properties a study uses, in the units shown.
type Material struct {
	Name         string
	Youngs       float64 // MPa
	Poisson      float64
	Density      float64 // kg/m^3
	Yield        float64 // MPa, 0 when unknown
	Conductivity float64 // W/(m*K)
}

// Nominal room-temperature values. Steel follows EN 1993 (S235: E 210 GPa,
// yield 235 MPa up to 16 mm; conductivity of EN 1993-1-2 at 20 degC); the
// others are typical data-sheet values. They are not certified data.
var materials = map[string]Material{
	"steel_s235":      {"Steel S235", 210000, 0.3, 7850, 235, 53.3},
	"aluminium_6061":  {"Aluminium 6061-T6", 68900, 0.33, 2700, 276, 167},
	"stainless_304":   {"Stainless steel 304", 193000, 0.29, 8000, 215, 16.2},
	"titanium_ti6al4": {"Titanium Ti-6Al-4V", 113800, 0.342, 4430, 880, 6.7},
}

func materialField() schema.Field {
	s := schema.Obj(
		schema.F("name", schema.Pick("Material", "steel_s235", "aluminium_6061", "stainless_304", "titanium_ti6al4", "custom").Doc("Nominal values. Any field below replaces one.")),
		schema.F("youngs_modulus", schema.Qty("Young's modulus", "MPa").Pos()),
		schema.F("poisson", schema.Num("Poisson's ratio").Range(0, 0.495)),
		schema.F("density", schema.Qty("Density", "kg/m^3").Pos()),
		schema.F("yield_strength", schema.Qty("Yield strength", "MPa").Pos()),
		schema.F("conductivity", schema.Qty("Thermal conductivity", "W/(m*K)").Pos()),
	)
	s.Title = "Material"
	return schema.F("material", s)
}

func parseMaterial(v any, thermal bool) (Material, error) {
	p, _ := v.(map[string]any)
	name, _ := p["name"].(string)
	m := materials[name]
	if name == "custom" {
		m.Name = "Custom material"
	}
	changed := false
	for k, dst := range map[string]*float64{"youngs_modulus": &m.Youngs, "poisson": &m.Poisson, "density": &m.Density, "yield_strength": &m.Yield, "conductivity": &m.Conductivity} {
		if f, ok := p[k].(float64); ok {
			*dst, changed = f, true
		}
	}
	if changed && name != "custom" {
		m.Name += " (changed)"
	}
	if thermal && m.Conductivity == 0 {
		return m, errors.New("material: a thermal study needs the conductivity")
	}
	if _, given := p["poisson"]; !thermal && (m.Youngs == 0 || name == "custom" && !given) {
		return m, errors.New("material: a custom material needs youngs_modulus and poisson")
	}
	return m, nil
}
