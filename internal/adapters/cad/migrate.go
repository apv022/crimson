package cad

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"

	"github.com/apv022/crimson/internal/study"
)

func init() {
	study.RegisterMigrator(study.Migrator{
		Name:    "Crimson prototype CAD model",
		Match:   func(p string) bool { return strings.HasPrefix(p, "cad/") && path.Ext(p) == ".json" },
		Convert: convertPrototype,
	})
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// convertPrototype reads the box and cylinder models of the first prototype
// (cad/*.json, schemaVersion 1, mm). JSCAD centred both primitives on their
// position and turned them about x, then y, then z, as cad.assembly does with
// the anchor "center".
func convertPrototype(name string, data []byte) (*study.Study, error) {
	var m struct {
		SchemaVersion int    `json:"schemaVersion"`
		Units         string `json:"units"`
		Parts         []struct {
			ID, Name, Kind     string
			Position, Rotation []float64
			Dimensions         struct{ Width, Depth, Height, Diameter float64 }
		} `json:"parts"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if m.SchemaVersion == 0 || m.Parts == nil {
		return nil, nil // some other JSON file
	}
	if m.SchemaVersion != 1 || m.Units != "mm" {
		return nil, fmt.Errorf("unsupported CAD model (schemaVersion %d, units %q)", m.SchemaVersion, m.Units)
	}
	if len(m.Parts) == 0 {
		return nil, errors.New("the model has no parts")
	}
	if len(m.Parts) > 100 {
		return nil, errors.New("a model may hold at most 100 parts")
	}
	parts := make([]any, 0, len(m.Parts))
	used := map[string]bool{}
	for i, p := range m.Parts {
		at := fmt.Sprintf("part %d", i+1)
		if !idRe.MatchString(p.ID) {
			return nil, fmt.Errorf("%s has an invalid id", at)
		}
		vec := func(v []float64, what string, limit float64) ([]any, error) {
			if len(v) != 3 {
				return nil, fmt.Errorf("%s: %s needs three numbers", at, what)
			}
			out := make([]any, 3)
			for k, x := range v {
				if math.Abs(x) > limit {
					return nil, fmt.Errorf("%s: %s is out of range", at, what)
				}
				out[k] = x
			}
			return out, nil
		}
		pos, err := vec(p.Position, "position", 1e6)
		if err != nil {
			return nil, err
		}
		turned := make([]float64, len(p.Rotation))
		for k, x := range p.Rotation {
			turned[k] = math.Mod(x, 360)
		}
		rot, err := vec(turned, "rotation", 360)
		if err != nil {
			return nil, err
		}
		part := map[string]any{"kind": p.Kind, "anchor": "center", "position": pos}
		if turned[0] != 0 || turned[1] != 0 || turned[2] != 0 {
			// The prototype stored degrees; the operation's canonical unit is degrees too.
			part["rotation"] = rot
		}
		dims := map[string]float64{}
		switch p.Kind {
		case "box":
			dims = map[string]float64{"width": p.Dimensions.Width, "depth": p.Dimensions.Depth, "height": p.Dimensions.Height}
		case "cylinder":
			dims = map[string]float64{"diameter": p.Dimensions.Diameter, "height": p.Dimensions.Height}
		default:
			return nil, fmt.Errorf("%s: unsupported kind %q", at, p.Kind)
		}
		for k, v := range dims {
			if !(v >= 0.1 && v <= 100_000) {
				return nil, fmt.Errorf("%s: %s must be from 0.1 to 100000 mm", at, k)
			}
			part[k] = v
		}
		label := strings.TrimSpace(p.Name)
		if !nameRe.MatchString(label) || used[label] {
			label = p.ID
		}
		if used[label] {
			return nil, fmt.Errorf("%s: the id %q is used twice", at, p.ID)
		}
		used[label] = true
		part["name"] = label
		parts = append(parts, part)
	}
	title := strings.TrimSuffix(path.Base(name), ".json")
	return &study.Study{
		Format: study.Format, Title: title, Operation: "cad.assembly",
		Description: "Converted from the prototype CAD model " + name + ".",
		Params:      map[string]any{"parts": parts},
		Assumptions: []string{"The prototype stored no material, so every part has the default density of 7850 kg/m^3."},
	}, nil
}
