package physics

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/study"
)

func init() {
	study.RegisterMigrator(study.Migrator{
		Name:    "physics-scene",
		Match:   isScene,
		Convert: func(_ string, data []byte) (*study.Study, error) { return convertScene(data) },
	})
}

// isScene accepts *.scene.json and the JSON files of the old scene folders.
func isScene(path string) bool {
	return strings.HasSuffix(path, ".scene.json") || strings.HasSuffix(path, ".experiment.json") ||
		strings.HasSuffix(path, ".json") && (strings.HasPrefix(path, "scenes/") || strings.HasPrefix(path, "experiments/"))
}

// convertScene understands crimson-scene/1 mass-spring files and the
// prototype's solver requests {"tool": ..., "params": {...}}.
func convertScene(data []byte) (*study.Study, error) {
	var head struct {
		Format string         `json:"format"`
		Type   string         `json:"type"`
		Title  string         `json:"title"`
		Tool   string         `json:"tool"`
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	var s *study.Study
	var err error
	switch {
	case head.Format == "crimson-scene/1" || head.Type == "mass-spring":
		if head.Type != "" && head.Type != "mass-spring" {
			return nil, fmt.Errorf("scene type %q is not known", head.Type)
		}
		s, err = springStudy(data)
	case head.Params == nil:
		return nil, nil
	case head.Tool == "physics2d":
		s = projectileStudy(head.Params)
	case head.Tool == "mechanics":
		s, err = bodiesStudy(head.Params)
	case head.Tool == "experiment":
		s, err = experimentStudy(head.Params)
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Format = study.Format
	if head.Title != "" {
		s.Title = head.Title
	}
	if _, _, err := s.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

// keep copies the listed keys that are present.
func keep(from map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := from[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

func springStudy(data []byte) (*study.Study, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	s := &study.Study{Title: "Mass-spring scene", Operation: "physics.mass-spring", Params: keep(raw, "duration", "dt", "masses", "springs", "drive", "solver")}
	if s.Params["solver"] == "" {
		delete(s.Params, "solver")
	}
	var old struct {
		Sweep *struct {
			Param string  `json:"param"`
			Start float64 `json:"start"`
			Stop  float64 `json:"stop"`
			Count int     `json:"count"`
		} `json:"sweep"`
	}
	if err := json.Unmarshal(data, &old); err != nil {
		return nil, err
	}
	if w := old.Sweep; w != nil && w.Param != "" && w.Count >= 2 {
		s.Sweep = &study.Sweep{Param: w.Param, From: w.Start, To: w.Stop, Steps: w.Count}
	}
	return s, nil
}

func projectileStudy(p map[string]any) *study.Study {
	return &study.Study{Title: "2D projectile", Operation: "physics.projectile", Params: keep(p, "speed", "angle", "gravity", "duration", "dt")}
}

func bodiesStudy(p map[string]any) (*study.Study, error) {
	list, _ := p["bodies"].([]any)
	if list == nil {
		list = []any{p}
	}
	var bodies []any
	used := map[string]bool{}
	for i, item := range list {
		b, ok := item.(map[string]any)
		if !ok {
			return nil, errors.New("bodies must be objects")
		}
		out := keep(b, "name", "mass", "inertia", "x", "y", "theta", "vx", "vy", "omega", "gravity", "torque", "forces")
		for _, shared := range []string{"gravity", "forces"} {
			if out[shared] == nil && p[shared] != nil {
				out[shared] = p[shared]
			}
		}
		name, _ := out["name"].(string)
		if slug(name) == "" || used[slug(name)] {
			name = strings.TrimSpace(fmt.Sprintf("%s Body %d", name, i+1))
		}
		used[slug(name)] = true
		out["name"] = name
		bodies = append(bodies, out)
	}
	params := keep(p, "duration", "dt")
	params["bodies"] = bodies
	return &study.Study{Title: "Planar free rigid bodies", Operation: "physics.planar-bodies", Params: params}, nil
}

func experimentStudy(p map[string]any) (*study.Study, error) {
	low, ok1 := p["speed_min"].(float64)
	high, ok2 := p["speed_max"].(float64)
	if !ok1 || !ok2 || !(high > low) {
		return nil, errors.New("the experiment needs speed_min below speed_max")
	}
	number := func(key string, def float64) float64 {
		if v, ok := p[key].(float64); ok {
			return v
		}
		return def
	}
	return &study.Study{
		Title: "Launch-speed sweep", Operation: "physics.projectile",
		Params: map[string]any{"speed": low, "angle": number("angle", 45), "duration": 30.0, "dt": 0.02},
		Sweep:  &study.Sweep{Param: "speed", From: low, To: high, Steps: int(number("samples", 8))},
		Checks: []checks.Check{{Name: "Minimum apogee", Metric: "apogee", Op: ">=", Value: fmt.Sprintf("%g m", number("minimum_apogee", 10)), Source: "requirement of the original experiment"}},
	}, nil
}
