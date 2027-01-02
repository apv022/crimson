// Package schema describes the parameters of operations and actions: a small
// JSON Schema subset with units, defaults and ranges. The same description
// drives validation, the UI forms, CLI flags, the Sol manifest and MCP.
package schema

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/units"
)

// Types a property may have.
const (
	Object   = "object"
	Array    = "array"
	String   = "string"
	Number   = "number"
	Integer  = "integer"
	Boolean  = "boolean"
	Quantity = "quantity" // a number in Unit, or a string such as "4.7 uF"
	Any      = "any"      // kept as given; Kinds can narrow it
)

// Formats tell the UI and the job runner what a string means.
const (
	File      = "file"      // project-relative path of an input file; snapshotted into the run
	Dir       = "dir"       // project-relative path of an input folder; snapshotted into the run
	Code      = "code"      // source code typed by the user
	Multiline = "multiline" // free text
)

// Schema is one parameter or a group of parameters.
type Schema struct {
	Type        string             `json:"type"`
	Title       string             `json:"title,omitempty"`
	Description string             `json:"description,omitempty"`
	Default     any                `json:"default,omitempty"`
	Unit        string             `json:"unit,omitempty"`
	Min         *float64           `json:"min,omitempty"`
	Max         *float64           `json:"max,omitempty"`
	Positive    bool               `json:"positive,omitempty"`
	Enum        []string           `json:"enum,omitempty"`
	Format      string             `json:"format,omitempty"`
	Extensions  []string           `json:"extensions,omitempty"`
	Language    string             `json:"language,omitempty"` // for Code
	Properties  map[string]*Schema `json:"properties,omitempty"`
	Order       []string           `json:"order,omitempty"`
	Required    []string           `json:"required,omitempty"`
	Items       *Schema            `json:"items,omitempty"`
	MaxItems    int                `json:"maxItems,omitempty"`
	Open        bool               `json:"open,omitempty"` // object accepts properties not listed
	Advanced    bool               `json:"advanced,omitempty"`
	// Kinds are the JSON types that an Any value may have; none means all.
	Kinds []string `json:"kinds,omitempty"`
	// Opt marks an object that is not wanted when it is absent or empty, so
	// that nothing in it is required or filled in then.
	Opt bool `json:"optional,omitempty"`
	// See says where the same group is described already. JSONSchema then
	// leaves its parts out; they are checked all the same.
	See string `json:"see,omitempty"`
}

// Field is a named property, used to build objects in declaration order.
type Field struct {
	Name     string
	Schema   *Schema
	Required bool
}

// F declares an optional field and R a required one.
func F(name string, s *Schema) Field { return Field{Name: name, Schema: s} }

// R declares a required field.
func R(name string, s *Schema) Field { return Field{Name: name, Schema: s, Required: true} }

// Obj builds an object schema from fields, keeping their order.
func Obj(fields ...Field) *Schema {
	s := &Schema{Type: Object, Properties: map[string]*Schema{}}
	for _, f := range fields {
		s.Properties[f.Name] = f.Schema
		s.Order = append(s.Order, f.Name)
		if f.Required {
			s.Required = append(s.Required, f.Name)
		}
	}
	return s
}

// Str, Num, Int, Bool, Qty, ArrayOf, Pick and FilePath are constructors.
func Str(title string) *Schema  { return &Schema{Type: String, Title: title} }
func Num(title string) *Schema  { return &Schema{Type: Number, Title: title} }
func Int(title string) *Schema  { return &Schema{Type: Integer, Title: title} }
func Bool(title string) *Schema { return &Schema{Type: Boolean, Title: title} }

// Qty is a number with a physical unit.
func Qty(title, unit string) *Schema { return &Schema{Type: Quantity, Title: title, Unit: unit} }

// ArrayOf is a list of item.
func ArrayOf(title string, item *Schema) *Schema {
	return &Schema{Type: Array, Title: title, Items: item}
}

// Pick is a string restricted to values; the first is the default.
func Pick(title string, values ...string) *Schema {
	return &Schema{Type: String, Title: title, Enum: values, Default: values[0]}
}

// OneOf is a string restricted to values, without a default.
func OneOf(title string, values ...string) *Schema {
	return &Schema{Type: String, Title: title, Enum: values}
}

// Raw is a value kept as it was given, of one of the JSON types in kinds.
func Raw(title string, kinds ...string) *Schema {
	return &Schema{Type: Any, Title: title, Kinds: kinds}
}

// FilePath is a project file with one of the given extensions.
func FilePath(title string, extensions ...string) *Schema {
	return &Schema{Type: String, Title: title, Format: File, Extensions: extensions}
}

// Source is code typed into the form.
func Source(title, language string) *Schema {
	return &Schema{Type: String, Title: title, Format: Code, Language: language}
}

// With sets the default value.
func (s *Schema) With(def any) *Schema { s.Default = def; return s }

// Doc sets the description.
func (s *Schema) Doc(d string) *Schema { s.Description = d; return s }

// Range sets inclusive bounds in the canonical unit.
func (s *Schema) Range(lo, hi float64) *Schema { s.Min, s.Max = &lo, &hi; return s }

// AtLeast sets the inclusive minimum.
func (s *Schema) AtLeast(lo float64) *Schema { s.Min = &lo; return s }

// Pos requires a value above zero.
func (s *Schema) Pos() *Schema { s.Positive = true; return s }

// Adv marks an advanced setting the UI folds away.
func (s *Schema) Adv() *Schema { s.Advanced = true; return s }

// OpenObj accepts unknown properties.
func (s *Schema) OpenObj() *Schema { s.Open = true; return s }

// Optional marks a group that is left out when absent or empty.
func (s *Schema) Optional() *Schema { s.Opt = true; return s }

// As marks a group that is described elsewhere.
func (s *Schema) As(where string) *Schema { s.See = where; return s }

// Error is a validation failure that names the parameter.
type Error struct {
	Path string
	Msg  string
}

func (e *Error) Error() string {
	if e.Path == "" {
		return e.Msg
	}
	return e.Path + ": " + e.Msg
}

// kindOf names the JSON type of a value.
func kindOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case float64, int, json.Number:
		return "number"
	}
	return fmt.Sprintf("%T", v)
}

// got describes a value of the wrong type for a message.
func got(v any) string {
	words := map[string]string{"string": "text", "boolean": "true or false", "object": "an object", "array": "a list", "number": "a number"}
	k := kindOf(v)
	if str, ok := v.(string); ok && len(str) <= 40 {
		return strconv.Quote(str)
	}
	if w := words[k]; w != "" {
		return w
	}
	return k
}

func fail(path, format string, a ...any) error {
	return &Error{Path: path, Msg: fmt.Sprintf(format, a...)}
}

// Resolve validates v against s and returns a normalized copy: defaults
// filled in, quantities converted to the canonical unit, integers as float64.
func (s *Schema) Resolve(v any) (any, error) {
	return s.resolve("", v)
}

// ResolveObject is Resolve for the usual case of an object of parameters.
func (s *Schema) ResolveObject(m map[string]any) (map[string]any, error) {
	if m == nil {
		m = map[string]any{}
	}
	if s == nil {
		return m, nil
	}
	out, err := s.resolve("", m)
	if err != nil {
		return nil, err
	}
	o, ok := out.(map[string]any)
	if !ok {
		return nil, errors.New("parameters must be an object")
	}
	return o, nil
}

func (s *Schema) resolve(path string, v any) (any, error) {
	if s == nil {
		return v, nil
	}
	if v == nil {
		v = s.Default
	}
	if n, ok := v.(json.Number); ok {
		f, err := n.Float64()
		if err != nil {
			return nil, fail(path, "not a number")
		}
		v = f
	}
	if n, ok := v.(int); ok {
		v = float64(n)
	}
	switch s.Type {
	case Object:
		if v == nil {
			v = map[string]any{}
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fail(path, "expected an object, got %s", got(v))
		}
		out := map[string]any{}
		for k, pv := range m {
			if _, known := s.Properties[k]; !known {
				if !s.Open && len(s.Properties) > 0 {
					return nil, fail(join(path, k), "unknown parameter (known: %s)", strings.Join(s.names(), ", "))
				}
				out[k] = pv
			}
		}
		for _, k := range s.names() {
			p := s.Properties[k]
			pv, has := m[k]
			if !has || pv == nil {
				if slices.Contains(s.Required, k) && p.Default == nil {
					return nil, fail(join(path, k), "is required")
				}
				if p.Default == nil && (p.Type != Object || p.Opt) {
					continue
				}
				pv = nil
			}
			if given, ok := pv.(map[string]any); ok && p.Opt && len(given) == 0 {
				continue
			}
			// An empty choice is no choice.
			if pv == "" && len(p.Enum) > 0 && p.Default == nil && !slices.Contains(p.Enum, "") && !slices.Contains(s.Required, k) {
				continue
			}
			r, err := p.resolve(join(path, k), pv)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case Array:
		if v == nil {
			return []any{}, nil
		}
		list, ok := v.([]any)
		if !ok {
			// Defaults are often written as typed slices.
			b, err := json.Marshal(v)
			if err != nil || json.Unmarshal(b, &list) != nil {
				return nil, fail(path, "expected a list, got %s", got(v))
			}
		}
		limit := s.MaxItems
		if limit == 0 {
			limit = 100_000
		}
		if len(list) > limit {
			return nil, fail(path, "at most %d items", limit)
		}
		out := make([]any, len(list))
		for i, item := range list {
			r, err := s.Items.resolve(fmt.Sprintf("%s[%d]", path, i), item)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	case Quantity:
		if v == nil {
			return nil, fail(path, "is required")
		}
		if str, ok := v.(string); ok && strings.TrimSpace(str) == "" {
			return nil, fail(path, "is required")
		}
		f, err := units.Convert(v, s.Unit)
		if err != nil {
			return nil, fail(path, "%v", err)
		}
		return f, s.checkRange(path, f)
	case Number, Integer:
		if str, ok := v.(string); ok {
			f, err := strconv.ParseFloat(strings.TrimSpace(str), 64)
			if err != nil {
				return nil, fail(path, "expected a number, got %q", str)
			}
			v = f
		}
		f, ok := v.(float64)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fail(path, "expected a finite number, got %s", got(v))
		}
		if s.Type == Integer && f != math.Trunc(f) {
			return nil, fail(path, "expected a whole number")
		}
		return f, s.checkRange(path, f)
	case Boolean:
		if v == nil {
			return false, nil
		}
		if str, ok := v.(string); ok {
			b, err := strconv.ParseBool(str)
			if err != nil {
				return nil, fail(path, "expected true or false")
			}
			return b, nil
		}
		b, ok := v.(bool)
		if !ok {
			return nil, fail(path, "expected true or false")
		}
		return b, nil
	case String:
		if v == nil {
			return "", nil
		}
		str, ok := v.(string)
		if !ok {
			return nil, fail(path, "expected text, got %s", got(v))
		}
		if len(s.Enum) > 0 && !slices.Contains(s.Enum, str) {
			return nil, fail(path, "must be one of %s", strings.Join(s.Enum, ", "))
		}
		if len(str) > 4<<20 {
			return nil, fail(path, "text is too long")
		}
		// Inputs are copied under their own names, and some programs run start
		// files by name, so the kind of file is part of what makes an
		// operation safe.
		if str != "" && s.Format == File && len(s.Extensions) > 0 && !slices.ContainsFunc(s.Extensions, func(x string) bool { return strings.HasSuffix(strings.ToLower(str), strings.ToLower(x)) }) {
			return nil, fail(path, "%q is not a %s file", str, strings.Join(s.Extensions, " or "))
		}
		return str, nil
	default:
		if v != nil && len(s.Kinds) > 0 && !slices.Contains(s.Kinds, kindOf(v)) {
			return nil, fail(path, "expected %s, got %s", strings.Join(s.Kinds, " or "), got(v))
		}
		return v, nil
	}
}

func (s *Schema) checkRange(path string, f float64) error {
	if s.Positive && !(f > 0) {
		return fail(path, "must be greater than zero")
	}
	if s.Min != nil && f < *s.Min {
		return fail(path, "must be at least %s", units.Format(*s.Min, s.Unit))
	}
	if s.Max != nil && f > *s.Max {
		return fail(path, "must be at most %s", units.Format(*s.Max, s.Unit))
	}
	return nil
}

// names lists properties in declaration order, then any others sorted.
func (s *Schema) names() []string {
	out := slices.Clone(s.Order)
	var rest []string
	for k := range s.Properties {
		if !slices.Contains(out, k) {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// Names lists the property names in the order forms show them.
func (s *Schema) Names() []string {
	if s == nil {
		return nil
	}
	return s.names()
}

func join(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

// JSONSchema renders s as a standard JSON Schema (for MCP and documentation).
func (s *Schema) JSONSchema() map[string]any {
	if s == nil {
		return map[string]any{"type": "object"}
	}
	m := map[string]any{}
	switch s.Type {
	case Quantity:
		m["type"] = []string{"number", "string"}
	case Any, "":
		if len(s.Kinds) > 0 {
			m["type"] = s.Kinds
		}
	default:
		m["type"] = s.Type
	}
	desc := s.Description
	if desc == "" {
		desc = s.Title
	}
	if s.Type == Quantity {
		unit := s.Unit
		if unit == "" {
			unit = "dimensionless"
		}
		desc = strings.TrimSpace(desc + " (number in " + unit + ", or a string with a unit)")
	}
	if s.Format == File || s.Format == Dir {
		kind := ""
		if len(s.Extensions) > 0 {
			kind = ", " + strings.Join(s.Extensions, " or ")
		}
		desc = strings.TrimSpace(desc + " (project-relative " + s.Format + " path" + kind + ")")
	}
	if desc != "" {
		m["description"] = desc
	}
	if s.Default != nil {
		m["default"] = s.Default
	}
	if len(s.Enum) > 0 {
		m["enum"] = s.Enum
	}
	// Limits hold for numbers in the unit named above. JSON Schema does not
	// apply them to text, and Crimson does after converting it.
	if s.Min != nil {
		m["minimum"] = *s.Min
	}
	if s.Max != nil {
		m["maximum"] = *s.Max
	}
	if s.Positive {
		m["exclusiveMinimum"] = 0
	}
	if s.See != "" {
		m["description"] = strings.TrimSpace(desc + " (" + s.See + ")")
		return m
	}
	if s.Type == Object {
		props := map[string]any{}
		for _, k := range s.names() {
			props[k] = s.Properties[k].JSONSchema()
		}
		if len(props) > 0 || !s.Open {
			m["properties"] = props
		}
		if len(s.Required) > 0 {
			m["required"] = s.Required
		}
		if !s.Open {
			m["additionalProperties"] = false
		}
	}
	if s.Items != nil {
		m["items"] = s.Items.JSONSchema()
	}
	if s.MaxItems > 0 {
		m["maxItems"] = s.MaxItems
	}
	return m
}

// Walk calls fn for every file or folder parameter present in params, with
// its dotted path and the schema that describes it.
func (s *Schema) Walk(params any, fn func(path string, value string, prop *Schema) error) error {
	return s.walk("", params, fn)
}

func (s *Schema) walk(path string, v any, fn func(string, string, *Schema) error) error {
	if s == nil || v == nil {
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		for _, k := range s.names() {
			if pv, ok := x[k]; ok {
				if err := s.Properties[k].walk(join(path, k), pv, fn); err != nil {
					return err
				}
			}
		}
	case []any:
		for i, item := range x {
			if err := s.Items.walk(fmt.Sprintf("%s[%d]", path, i), item, fn); err != nil {
				return err
			}
		}
	case string:
		if x != "" && (s.Format == File || s.Format == Dir) {
			return fn(path, x, s)
		}
	}
	return nil
}
