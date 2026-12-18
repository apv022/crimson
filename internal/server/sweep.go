package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var segRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(?:\[([^\]]+)\])?$`)

// setParam sets a numeric value inside a JSON document addressed by a path
// such as "springs[0].c", "masses[m1].mass" or "components[R1].value". A
// bracketed key that is not a number matches an element's name or ref.
func setParam(doc []byte, path string, value float64) ([]byte, error) {
	var root any
	if err := json.Unmarshal(doc, &root); err != nil {
		return nil, err
	}
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("choose a parameter to sweep")
	}
	segs := strings.Split(path, ".")
	cur := root
	for i, seg := range segs {
		m := segRe.FindStringSubmatch(strings.TrimSpace(seg))
		if m == nil {
			return nil, fmt.Errorf("bad parameter path segment %q", seg)
		}
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%q is not an object", strings.Join(segs[:i], "."))
		}
		last := i == len(segs)-1
		if m[2] == "" {
			if last {
				if _, exists := obj[m[1]]; !exists {
					return nil, fmt.Errorf("parameter %q does not exist", path)
				}
				if _, isNum := obj[m[1]].(float64); !isNum {
					return nil, fmt.Errorf("parameter %q is not a number", path)
				}
				obj[m[1]] = value
				break
			}
			cur = obj[m[1]]
			continue
		}
		arr, ok := obj[m[1]].([]any)
		if !ok {
			return nil, fmt.Errorf("%q is not a list", m[1])
		}
		var el any
		if n, err := strconv.Atoi(m[2]); err == nil {
			if n < 0 || n >= len(arr) {
				return nil, fmt.Errorf("%s[%d] is out of range", m[1], n)
			}
			el = arr[n]
		} else {
			for _, a := range arr {
				if o, ok := a.(map[string]any); ok && (strings.EqualFold(fmt.Sprint(o["name"]), m[2]) || strings.EqualFold(fmt.Sprint(o["ref"]), m[2])) {
					el = o
					break
				}
			}
			if el == nil {
				return nil, fmt.Errorf("no %s entry named %q", m[1], m[2])
			}
		}
		if last {
			return nil, fmt.Errorf("parameter path %q must end at a number", path)
		}
		cur = el
	}
	return json.Marshal(root)
}

// sweepValues returns count evenly spaced values from start to stop.
func sweepValues(start, stop float64, count int) ([]float64, error) {
	if count < 2 || count > 50 {
		return nil, errors.New("a sweep needs 2 to 50 runs")
	}
	if math.IsNaN(start) || math.IsNaN(stop) || math.IsInf(start, 0) || math.IsInf(stop, 0) {
		return nil, errors.New("sweep bounds must be finite")
	}
	out := make([]float64, count)
	for i := range out {
		out[i] = start + (stop-start)*float64(i)/float64(count-1)
	}
	return out, nil
}
