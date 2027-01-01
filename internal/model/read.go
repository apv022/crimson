package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/units"
)

const (
	maxExperimentBytes = 4 << 20
	maxJSONDepth       = 40
	maxJSONValues      = 200_000
)

// decodeJSON reads JSON into maps, lists, strings, float64, bool and nil. A
// name given twice is an error rather than a silent choice.
func decodeJSON(data []byte) (any, error) {
	if len(data) > maxExperimentBytes {
		return nil, fmt.Errorf("the file is larger than %d MB", maxExperimentBytes>>20)
	}
	d := json.NewDecoder(bytes.NewReader(data))
	count := 0
	var value func(depth int, where string) (any, error)
	value = func(depth int, where string) (any, error) {
		if depth > maxJSONDepth {
			return nil, fmt.Errorf("values are nested more than %d deep", maxJSONDepth)
		}
		if count++; count > maxJSONValues {
			return nil, fmt.Errorf("more than %d values", maxJSONValues)
		}
		t, err := d.Token()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		switch t {
		case json.Delim('{'):
			m := map[string]any{}
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return nil, err
				}
				name := k.(string)
				if _, dup := m[name]; dup {
					return nil, fmt.Errorf("%s is given twice", joinPath(where, name))
				}
				if m[name], err = value(depth+1, joinPath(where, name)); err != nil {
					return nil, err
				}
			}
			_, err := d.Token()
			return m, err
		case json.Delim('['):
			l := []any{}
			for d.More() {
				v, err := value(depth+1, where)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			_, err := d.Token()
			return l, err
		}
		return t, nil
	}
	v, err := value(0, "")
	if err == nil && d.More() {
		err = errors.New("something follows the end of the object")
	}
	if err != nil {
		line := 1 + bytes.Count(data[:min(int64(len(data)), d.InputOffset())], []byte("\n"))
		return nil, fmt.Errorf("line %d: not a valid experiment: %w", line, err)
	}
	return v, nil
}

func joinPath(a, b string) string {
	if a == "" {
		return b
	}
	return a + "." + b
}

// object reads the fields of a JSON object, keeping track of which were
// asked for, so that the rest can be reported as unknown.
type object struct {
	c    *compiler
	path string
	m    map[string]any
	used map[string]bool
}

func (c *compiler) fail(where, fix, format string, a ...any) {
	c.issues.add(Issue{Severity: Error, Where: where, Message: fmt.Sprintf(format, a...), Fix: fix, File: c.path})
}

// lacks is fail for a value that is needed and not there.
func (c *compiler) lacks(where, fix, format string, a ...any) {
	c.issues.add(Issue{Severity: Error, Where: where, Message: fmt.Sprintf(format, a...), Fix: fix, File: c.path, Missing: true})
}

func (c *compiler) warn(where, fix, format string, a ...any) {
	c.issues.add(Issue{Severity: Warning, Where: where, Message: fmt.Sprintf(format, a...), Fix: fix, File: c.path})
}

func (c *compiler) object(path string, v any) *object {
	m, ok := v.(map[string]any)
	if !ok && v != nil {
		c.fail(path, "", "expected an object")
	}
	return &object{c: c, path: path, m: m, used: map[string]bool{}}
}

func (o *object) at(name string) string { return joinPath(o.path, name) }

func (o *object) raw(name string) (any, bool) {
	o.used[name] = true
	v, ok := o.m[name]
	return v, ok && v != nil
}

func (o *object) has(name string) bool { _, ok := o.raw(name); return ok }

// done reports fields nobody asked for.
func (o *object) done() {
	var extra, known []string
	for k := range o.m {
		if !o.used[k] {
			extra = append(extra, k)
		}
	}
	if len(extra) == 0 {
		return
	}
	for k := range o.used {
		known = append(known, k)
	}
	sort.Strings(extra)
	sort.Strings(known)
	for _, k := range extra {
		o.c.fail(o.at(clip(k, 60)), "known fields: "+strings.Join(known, ", "), "unknown field")
	}
}

func (o *object) sub(name string) *object {
	v, ok := o.raw(name)
	if !ok {
		return nil
	}
	return o.c.object(o.at(name), v)
}

// list returns the items of a list of objects, with paths that use names.
func (o *object) list(name string, limit int) []*object {
	v, ok := o.raw(name)
	if !ok {
		return nil
	}
	l, ok := v.([]any)
	if !ok {
		o.c.fail(o.at(name), "", "expected a list")
		return nil
	}
	if len(l) > limit {
		o.c.fail(o.at(name), "", "at most %d items", limit)
		return nil
	}
	var out []*object
	for i, item := range l {
		label := strconv.Itoa(i)
		if m, ok := item.(map[string]any); ok {
			for _, k := range itemKeys {
				if s, ok := m[k].(string); ok && s != "" {
					label = clip(s, 60)
					break
				}
			}
		}
		out = append(out, o.c.object(o.at(name)+"["+label+"]", item))
	}
	return out
}

func (o *object) str(name string) string {
	v, ok := o.raw(name)
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		o.c.fail(o.at(name), "", "expected text")
	}
	return strings.TrimSpace(s)
}

func (o *object) need(name string) string {
	s := o.str(name)
	if s == "" && !o.broken(name) {
		o.c.lacks(o.at(name), "", "is required")
	}
	return s
}

// broken reports that a field is there but was of the wrong kind, which has
// been reported.
func (o *object) broken(name string) bool {
	v, ok := o.m[name]
	_, text := v.(string)
	return ok && v != nil && !text
}

func (o *object) pick(name string, def string, options ...string) string {
	s := o.str(name)
	if s == "" {
		return def
	}
	if !slices.Contains(options, s) {
		o.c.fail(o.at(name), "", "%q is not one of %s", clip(s, 40), strings.Join(options, ", "))
		return def
	}
	return s
}

func (o *object) boolean(name string) *bool {
	v, ok := o.raw(name)
	if !ok {
		return nil
	}
	b, ok := v.(bool)
	if !ok {
		o.c.fail(o.at(name), "", "expected true or false")
		return nil
	}
	return &b
}

// quantity converts a value to the first unit; the others are accepted
// spellings of the same quantity, such as with and without radians.
func (c *compiler) quantity(v any, accept ...string) (float64, error) {
	if s, ok := v.(string); ok {
		if expr, ok := strings.CutPrefix(strings.TrimSpace(s), "="); ok {
			return c.evaluate(expr, accept[0])
		}
	}
	var first error
	for _, u := range accept {
		f, err := units.Convert(v, u)
		if err == nil && (math.IsNaN(f) || math.IsInf(f, 0)) {
			err = errors.New("the value must be finite")
		}
		if err == nil {
			return f, nil
		}
		if first == nil {
			first = err
		}
	}
	return 0, first
}

// qty reads an optional quantity; nil when absent or wrong.
func (o *object) qty(name string, accept ...string) *float64 {
	v, ok := o.raw(name)
	if !ok {
		return nil
	}
	f, err := o.c.quantity(v, accept...)
	if err != nil {
		o.c.fail(o.at(name), "", "%v", err)
		return nil
	}
	o.c.given(o.at(name), accept[0], v, f)
	return &f
}

// Rules for the sign of a quantity.
const (
	anySign = iota
	notNegative
	positive
)

// value reads an optional quantity with a sign rule, 0 when absent.
func (o *object) value(name string, sign int, accept ...string) float64 {
	f := o.qty(name, accept...)
	if f == nil {
		return 0
	}
	if sign == positive && !(*f > 0) {
		o.c.fail(o.at(name), "", "must be greater than zero")
		return 0
	}
	if sign == notNegative && *f < 0 {
		o.c.fail(o.at(name), "", "cannot be negative")
		return 0
	}
	return *f
}

// must is value for a required field.
func (o *object) must(name, fix string, sign int, accept ...string) float64 {
	if !o.has(name) {
		o.c.lacks(o.at(name), fix, "is required (%s)", orPlain(accept[0]))
		return 0
	}
	return o.value(name, sign, accept...)
}

func orPlain(u string) string {
	if u == "" {
		return "a plain number"
	}
	return u
}

func (o *object) whole(name, fix string, lo, hi int) int {
	f := o.must(name, fix, anySign, "")
	if f != math.Trunc(f) || f < float64(lo) || f > float64(hi) {
		if o.has(name) {
			o.c.fail(o.at(name), "", "must be a whole number from %d to %d", lo, hi)
		}
		return lo
	}
	return int(f)
}

// vec reads a list of count quantities; nil when absent or wrong.
func (o *object) vec(name string, count int, accept ...string) []float64 {
	v, ok := o.raw(name)
	if !ok {
		return nil
	}
	l, ok := v.([]any)
	if !ok || len(l) != count {
		o.c.fail(o.at(name), "", "expected a list of %d values", count)
		return nil
	}
	out := make([]float64, count)
	for i, x := range l {
		f, err := o.c.quantity(x, accept...)
		if err != nil {
			o.c.fail(fmt.Sprintf("%s[%d]", o.at(name), i), "", "%v", err)
			return nil
		}
		out[i] = f
	}
	o.c.given(o.at(name), accept[0], nil, out...)
	return out
}

// itemKeys are the fields that name an item of a list, best first.
var itemKeys = []string{"name", "body", "joint"}

// override replaces the value at a dotted path. List items are picked by
// their name (or the body or joint they are about), or by number.
func override(root map[string]any, o Override) error {
	segs := strings.Split(o.Name, ".")
	var cur any = root
	for i, s := range segs {
		last := i == len(segs)-1
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[s]
			if last {
				if !ok && segs[0] == "control" {
					return fmt.Errorf("override %q: control has no %q to replace", o.Name, s)
				}
				node[s] = o.Value
				return nil
			}
			if !ok {
				return fmt.Errorf("override %q: there is no %q", o.Name, strings.Join(segs[:i+1], "."))
			}
			cur = next
		case []any:
			at := -1
			for _, k := range itemKeys {
				for j, item := range node {
					if m, ok := item.(map[string]any); ok && m[k] == s && at < 0 {
						at = j
					}
				}
			}
			if n, err := strconv.Atoi(s); at < 0 && err == nil && n >= 0 && n < len(node) {
				at = n
			}
			if at < 0 {
				return fmt.Errorf("override %q: there is no item %q", o.Name, s)
			}
			if last {
				node[at] = o.Value
				return nil
			}
			cur = node[at]
		default:
			return fmt.Errorf("override %q: %q is a single value", o.Name, strings.Join(segs[:i], "."))
		}
	}
	return nil
}

// fileRefs lists every "file" field of the experiment and the control type,
// which decide what is read and run. Overrides may not change them.
func fileRefs(v any, path string, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			p := joinPath(path, k)
			if s, ok := item.(string); ok && (k == "file" || p == "control.type") {
				out[p] = s
			}
			fileRefs(item, p, out)
		}
	case []any:
		for i, item := range x {
			fileRefs(item, path+"["+strconv.Itoa(i)+"]", out)
		}
	}
}
