package model

// What an experiment file may hold, as a table, and the JSON Schema made of
// it. The compiler reads the fields in its own code (compile.go, devices.go);
// format_test.go asks it about every field here, so the two cannot drift.

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Kinds of a field.
const (
	kText   = "text"
	kFlag   = "flag"
	kNumber = "number" // a quantity without a unit; text may be an equation
	kQty    = "quantity"
	kVec    = "list" // count quantities
	kChoice = "choice"
	kObject = "object"
	kList   = "objects" // a list of objects
	kMap    = "map"     // names of the user's own to values
	kAny    = "any"
)

type field struct {
	name, kind string
	doc        string
	unit       string // the unit of a plain number
	also       string // what the unit is in the other case, in words
	need       bool
	instead    string // needed unless this is so
	sign       int
	max        float64 // 0 for none
	count      int
	longer     int // another length that is allowed
	options    []string
	of         *shape
}

// shape is an object: its fields, or the variants that one of them chooses.
type shape struct {
	fields   []field
	by       string // the field that picks the variant; "" when its presence does
	variants []variant
	open     bool // further fields are allowed
	doc      string
}

type variant struct {
	name   string
	doc    string
	fields []field
}

func (f field) req() field                { f.need = true; return f }
func (f field) or(instead string) field   { f.need, f.instead = true, instead; return f }
func (f field) upTo(max float64) field    { f.max = max; return f }
func (f field) onSlide(unit string) field { f.also = unit + " on a slide"; return f }
func aText(name, doc string) field        { return field{name: name, kind: kText, doc: doc} }
func aFlag(name, doc string) field        { return field{name: name, kind: kFlag, doc: doc} }
func aNumber(name string, sign int, doc string) field {
	return field{name: name, kind: kNumber, sign: sign, doc: doc}
}
func aQuantity(name, unit string, sign int, doc string) field {
	return field{name: name, kind: kQty, unit: unit, sign: sign, doc: doc}
}
func aVector(name, unit, doc string) field {
	return field{name: name, kind: kVec, unit: unit, count: 3, doc: doc}
}
func aChoice(name, doc string, options ...string) field {
	return field{name: name, kind: kChoice, doc: doc, options: options}
}
func anObject(name, doc string, of *shape) field {
	return field{name: name, kind: kObject, doc: doc, of: of}
}
func objects(name, doc string, of *shape) field {
	return field{name: name, kind: kList, doc: doc, of: of}
}
func aMap(name, doc string, of *shape) field {
	return field{name: name, kind: kMap, doc: doc, of: of}
}

const inBody = "In the body's frame; [0, 0, 0] without it"

var (
	airShape = &shape{fields: []field{
		aQuantity("density", "kg/m^3", positive, "1.225 is the standard atmosphere at sea level").req(),
		objects("drag", "The bodies that feel it: 1/2 rho C A u^2 against the speed u relative to the wind", &shape{fields: []field{
			aText("body", "").req(),
			aNumber("coefficient", positive, "About 1 for a blunt body").req(),
			aQuantity("area", "m^2", positive, "").req(),
		}}).req(),
		aVector("wind", "m/s", "None without it"),
		aQuantity("from", "s", notNegative, "Start of the wind"),
		aQuantity("until", "s", positive, "End of the wind"),
	}}

	objectFields = []field{
		aText("name", "Unlike any other body").req(),
		aVector("pos", "m", "Of the centre").req(),
		aVector("rpy", "rad", "Turns about fixed x, then y, then z"),
		aQuantity("mass", "kg", positive, "One of mass, density and material, unless fixed").or("fixed, density or material is given"),
		aQuantity("density", "kg/m^3", positive, ""),
		aText("material", "A name under materials"),
		aVector("inertia", "kg*m^2", "[ixx, iyy, izz] about the centre; spread evenly without it"),
		aNumber("friction", notNegative, "Sliding friction; without it the other surface's counts"),
		aText("color", "#rrggbb or #rrggbbaa"),
		aFlag("fixed", "true fixes it to the world"),
	}

	objectShape = &shape{by: "type", variants: []variant{
		{"box", "", append(slices.Clone(objectFields), aVector("size", "m", "Full edge lengths").req())},
		{"sphere", "", append(slices.Clone(objectFields), aQuantity("radius", "m", positive, "").req())},
		{"cylinder", "Along its own z axis", append(slices.Clone(objectFields), aQuantity("radius", "m", positive, "").req(), aQuantity("length", "m", positive, "").req())},
		{"capsule", "Along its own z axis", append(slices.Clone(objectFields), aQuantity("radius", "m", positive, "").req(), aQuantity("length", "m", positive, "Of the straight part").req())},
	}}

	worldShape = &shape{fields: []field{
		aVector("gravity", "m/s^2", "[0, 0, -9.80665] without it, which is listed as an assumption"),
		anObject("ground", "An infinite plane at z = 0", &shape{fields: []field{aNumber("friction", notNegative, "Sliding friction").req()}}),
		objects("objects", "Things that are not part of the model", objectShape),
		anObject("air", "Vacuum without it", airShape),
	}}

	materialShape = &shape{fields: []field{
		aQuantity("density", "kg/m^3", positive, ""),
		aQuantity("youngs_modulus", "Pa", positive, ""),
		aQuantity("yield_strength", "Pa", positive, ""),
		aQuantity("ultimate_strength", "Pa", positive, ""),
		aQuantity("thermal_conductivity", "W/(m*K)", positive, ""),
		aQuantity("specific_heat", "J/(kg*K)", positive, ""),
		aQuantity("thermal_expansion", "1/K", positive, ""),
		aNumber("poisson", anySign, "Above -1 and below 0.5").upTo(0.5),
		aText("source", "Where the values come from"),
	}}

	reason = aText("reason", "Why the value is right").req()

	assumeShape = &shape{variants: []variant{
		{"body", "", []field{
			aText("body", "").req(), reason,
			aQuantity("mass", "kg", notNegative, "With inertia. 0: counted elsewhere"),
			{name: "inertia", kind: kVec, unit: "kg*m^2", count: 3, longer: 6, doc: "[ixx, iyy, izz] or [ixx, iyy, izz, ixy, ixz, iyz] about the centre of mass", need: true, instead: "the model gives it, or there is no mass"},
			aVector("com", "m", "Centre of mass; the body's origin without it"),
			aQuantity("density", "kg/m^3", positive, "In place of a mass, times the volume of the shapes"),
			aText("material", "In place of a density"),
			aNumber("friction", notNegative, "Of the body's shapes"),
		}},
		{"joint", "", []field{
			aText("joint", "A hinge or slide").req(), reason,
			aQuantity("damping", "N*m*s/rad", notNegative, "").onSlide("N*s/m"),
			aQuantity("friction", "N*m", notNegative, "").onSlide("N"),
			aQuantity("effort", "N*m", notNegative, "Compared with the motor, not enforced").onSlide("N"),
			aQuantity("velocity", "rad/s", notNegative, "Compared with the motor, not enforced").onSlide("m/s"),
		}},
	}}

	actuatorShape = &shape{by: "type", variants: []variant{
		{"dc-motor", "Takes volts from the controller", []field{
			aText("name", "").req(), aText("joint", "").req(),
			{name: "gear", kind: kNumber, sign: positive, also: "rad/m on a slide", doc: "1 is direct drive", need: true},
			aQuantity("voltage", "V", positive, "Supply").req(),
			aQuantity("torque_constant", "N*m/A", positive, "From the data sheet; the back-EMF constant is the same number").req(),
			aQuantity("resistance", "ohm", positive, "Of the winding").or("circuit names a resistor"),
			aQuantity("inductance", "H", notNegative, "0 without it"),
			anObject("circuit", "Takes the winding from a SPICE netlist", &shape{fields: []field{
				aText("file", ".cir, .net, .sp or .spice").req(), aText("resistor", "Name of the part, such as Rw"), aText("inductor", ""),
			}}),
			aNumber("efficiency", positive, "Of the gearbox; 1 without it").upTo(1),
			aQuantity("current_limit", "A", positive, ""),
			aQuantity("rotor_inertia", "kg*m^2", notNegative, "On the motor's side of the gear"),
			aQuantity("viscous_friction", "N*m*s/rad", notNegative, "At the joint").onSlide("N*s/m"),
			aQuantity("coulomb_friction", "N*m", notNegative, "At the joint").onSlide("N"),
			anObject("thermal", "Heating of the winding; not modelled without it", &shape{fields: []field{
				aQuantity("resistance", "K/W", positive, "Winding to ambient").req(),
				aQuantity("capacitance", "J/K", positive, "").req(),
				aQuantity("ambient", "degC", anySign, "").req(),
				aQuantity("copper_tempco", "1/K", notNegative, "0.00393 for copper; 0 without it"),
				aQuantity("reference", "degC", anySign, "Where the electrical resistance holds; 20 without it"),
				aQuantity("max", "degC", anySign, ""),
			}}),
		}},
		{"torque", "An ideal torque (or force) source with a limit", []field{
			aText("name", "").req(), aText("joint", "").req(), aQuantity("limit", "N*m", positive, "").onSlide("N").req(),
		}},
		{"rotor", "A propeller: thrust k w^2. Takes rad/s from the controller", []field{
			aText("name", "").req(), aText("body", "").req(),
			aVector("pos", "m", "In the body's frame").req(),
			aVector("axis", "", "Of the thrust, such as [0, 0, 1]").req(),
			aQuantity("thrust_coefficient", "N*s^2", positive, "").req(),
			aQuantity("torque_coefficient", "N*m*s^2", notNegative, "").req(),
			aNumber("spin", anySign, "1 (counter-clockwise about the axis) or -1").upTo(1).req(),
			aQuantity("max_speed", "rad/s", positive, "").req(),
			aQuantity("time_constant", "s", notNegative, "0 without it"),
		}},
	}}

	sensorRate = aQuantity("rate", "Hz", positive, "The control rate without it")
	onBody     = []field{aText("name", "").req(), aText("body", "").req(), sensorRate, aVector("pos", "m", inBody)}

	sensorShape = &shape{by: "type", doc: "Noise is a standard deviation for each reading, 0 without it", variants: []variant{
		{"encoder", "", []field{
			aText("name", "").req(), aText("joint", "").req(), sensorRate,
			aNumber("counts_per_rev", positive, "Hinges only. Either this or resolution"),
			aQuantity("resolution", "rad", positive, "").onSlide("m"),
		}},
		{"imu", "Gyro and specific force", append(slices.Clone(onBody),
			aQuantity("gyro_noise", "rad/s", notNegative, ""), aQuantity("gyro_bias", "rad/s", anySign, ""),
			aQuantity("accel_noise", "m/s^2", notNegative, ""), aQuantity("accel_bias", "m/s^2", anySign, ""))},
		{"lidar", "Ranges in the body's x-y plane", append(slices.Clone(onBody),
			aNumber("rays", positive, "Whole number").upTo(4096).req(),
			aQuantity("fov", "rad", positive, "\"360 deg\" is all around").upTo(6.2831853072).req(),
			aQuantity("max_range", "m", positive, "").req(), aQuantity("min_range", "m", notNegative, ""),
			aQuantity("noise", "m", notNegative, ""), aNumber("dropout", notNegative, "Share of lost readings").upTo(1))},
		{"depth", "Depth image along the sensor's +x", append(slices.Clone(onBody),
			aVector("rpy", "rad", ""),
			aNumber("width", positive, "Pixels").upTo(640).req(), aNumber("height", positive, "Pixels").upTo(480).req(),
			aQuantity("fovy", "rad", positive, "Below 180 deg").upTo(3.1415926536).req(),
			aQuantity("max_range", "m", positive, "").req(), aQuantity("noise", "m", notNegative, ""))},
		{"gps", "World position", append(slices.Clone(onBody), aQuantity("noise", "m", notNegative, "x and y"), aQuantity("vertical_noise", "m", notNegative, ""))},
		{"barometer", "Altitude", append(slices.Clone(onBody), aQuantity("noise", "m", notNegative, ""), aQuantity("bias", "m", anySign, ""))},
		{"force-torque", "What the parent applies to the body", append(slices.Clone(onBody),
			aQuantity("noise_force", "N", notNegative, ""), aQuantity("noise_torque", "N*m", notNegative, ""))},
	}}

	poseShape = &shape{fields: []field{aVector("pos", "m", ""), aVector("rpy", "rad", "")}}

	experimentShape = &shape{fields: []field{
		{name: "format", kind: kChoice, options: []string{Format}, need: true},
		aText("title", ""), aText("description", ""),
		aMap("parameters", "Named values for equations and sweeps: a number, \"0.5 kg\", or an equation of others", nil),
		anObject("model", "The robot or mechanism", &shape{fields: []field{
			aText("file", ".urdf, .sdf, .xml or .mjcf").req(),
			aFlag("fixed_base", "true fixes the root link to the world; the base floats without it"),
			aVector("pos", "m", "Where the root goes"), aVector("rpy", "rad", ""),
			aNumber("friction", notNegative, "Of every collision shape that has none"),
			aFlag("self_collision", "Whether links collide with each other"),
		}, doc: "With an MJCF model only file is allowed"}).req(),
		anObject("world", "", worldShape),
		aMap("materials", "", materialShape),
		objects("assume", "Values that the model file lacks, each with a reason. Never repeats what the model says", assumeShape),
		objects("actuators", "At most one for a joint", actuatorShape),
		objects("sensors", "", sensorShape),
		anObject("control", "Every actuator stays off without it", nil),
		anObject("initial", "Start positions", &shape{fields: []field{
			aMap("joints", "Joint to position in rad, or m on a slide", nil),
			aMap("bodies", "Floating bodies and objects to {pos, rpy}", poseShape),
		}}),
		anObject("simulation", "", &shape{fields: []field{
			aQuantity("duration", "s", positive, "").upTo(86400).req(),
			aQuantity("timestep", "s", positive, "0.001 without it").upTo(0.05),
			aQuantity("record_rate", "Hz", positive, "50 without it"),
			aNumber("seed", notNegative, "Of the sensor noise; 1 without it"),
			aChoice("integrator", "implicitfast without it; RK4 keeps the energy of free swings", "Euler", "RK4", "implicit", "implicitfast"),
			aQuantity("contact_time", "s", positive, "Softness of contacts; 0.02 without it, at least two time steps"),
		}}).req(),
	}}
)

// controlDocs is what the controllers say of themselves, by type. The package
// that holds them fills it, so that their own text is the only one.
var controlDocs = map[string]ControlDoc{}

// ControlDoc describes a built-in controller.
type ControlDoc struct {
	Fields []string // what its control object may hold
	Text   string
}

// DescribeControl registers the description of a built-in controller.
func DescribeControl(typ string, d ControlDoc) { controlDocs[typ] = d }

func controlSchema(typ string) map[string]any {
	props := map[string]any{
		"type": map[string]any{"const": typ},
		"rate": field{kind: kQty, unit: "Hz", sign: positive, doc: "Every time step without it"}.schema(),
	}
	out := map[string]any{"type": "object", "required": []string{"type"}, "properties": props}
	if typ == "python" {
		out["required"] = []string{"type", "file"}
		props["file"] = map[string]any{"type": "string", "description": "Your own controller, such as control/mine.py. Needs the operation robot.simulate-code and the owner's approval. All other fields reach it as ctx.cfg"}
		return out
	}
	if d, ok := controlDocs[typ]; ok {
		for _, f := range d.Fields {
			if props[f] == nil {
				props[f] = map[string]any{}
			}
		}
		out["additionalProperties"] = false
		out["description"] = d.Text
	}
	return out
}

// says is the field's own text and that of its objects, ready to go on.
func (f field) says() string {
	var s string
	for _, t := range []string{f.doc, f.of.doc} {
		if t != "" {
			s += t + ". "
		}
	}
	return s
}

func (f field) schema() map[string]any {
	m := map[string]any{}
	doc := f.doc
	numeric := func() {
		m["type"] = []string{"number", "string"}
		switch f.sign {
		case positive:
			m["exclusiveMinimum"] = 0
		case notNegative:
			m["minimum"] = 0
		}
		if f.max != 0 {
			m["maximum"] = f.max
		}
	}
	unit := f.unit
	if f.also != "" {
		if unit != "" {
			unit += ", or "
		}
		unit += f.also
	}
	if unit != "" {
		if doc != "" {
			unit += ". "
		}
		doc = unit + doc
	}
	if f.instead != "" {
		doc = strings.TrimSpace(doc + ". Required unless " + f.instead)
	}
	switch f.kind {
	case kText:
		m["type"] = "string"
	case kFlag:
		m["type"] = "boolean"
	case kChoice:
		m["type"] = "string"
		m["enum"] = f.options
	case kNumber, kQty:
		numeric()
	case kVec:
		m["type"] = "array"
		m["items"] = map[string]any{"type": []string{"number", "string"}}
		m["minItems"] = f.count
		m["maxItems"] = max(f.count, f.longer)
	case kObject:
		if f.of != nil {
			m = f.of.schema()
		} else {
			m["type"] = "object"
		}
	case kList:
		m["type"], m["items"], m["maxItems"] = "array", f.of.schema(), maxItems
	case kMap:
		m["type"] = "object"
		if f.of != nil {
			m["additionalProperties"] = f.of.schema()
		} else {
			m["additionalProperties"] = map[string]any{"type": []string{"number", "string"}}
		}
	}
	if f.of != nil && f.of.doc != "" {
		delete(m, "description")
		doc = strings.TrimSpace(strings.TrimSuffix(doc, ".") + ". " + f.of.doc)
		doc = strings.TrimPrefix(doc, ". ")
	}
	if doc != "" {
		m["description"] = doc
	}
	return m
}

func fieldsSchema(fields []field) map[string]any {
	props, need := map[string]any{}, []string{}
	for _, f := range fields {
		props[f.name] = f.schema()
		if f.need && f.instead == "" {
			need = append(need, f.name)
		}
	}
	m := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(need) > 0 {
		m["required"] = need
	}
	return m
}

func (s *shape) schema() map[string]any {
	if s.variants == nil {
		return fieldsSchema(s.fields)
	}
	var all []map[string]any
	for _, v := range s.variants {
		all = append(all, v.schema(s.by))
	}
	return map[string]any{"oneOf": all}
}

func (v variant) schema(by string) map[string]any {
	m := fieldsSchema(v.fields)
	if by != "" {
		m["properties"].(map[string]any)[by] = map[string]any{"const": v.name}
		need, _ := m["required"].([]string)
		m["required"] = append([]string{by}, need...)
	}
	if v.doc != "" {
		m["description"] = v.doc
	}
	return m
}

const quantityRule = `A quantity is a number in the unit that its description starts with, text with a unit ("24 V", "30 deg"), or an equation of parameters ("= 2*length + 1e-3"). Files are paths in the project. Unknown fields are errors.`

// outline is the schema of the whole file in which a list of several kinds of
// objects names the kinds and leaves their fields to a part of its own.
func outline() map[string]any {
	m := experimentShape.schema()
	props := m["properties"].(map[string]any)
	kinds := func(f field, where string) map[string]any {
		var names []string
		for _, v := range f.of.variants {
			names = append(names, v.name)
		}
		item := map[string]any{"type": "object", "required": []string{"name", f.of.by}, "properties": map[string]any{f.of.by: map[string]any{"enum": names}}}
		if f.of.by == "" {
			item = map[string]any{"type": "object", "required": []string{"reason"}}
		}
		return map[string]any{"type": "array", "items": item, "description": f.says() + "Fields: part " + where + "." + strings.Join(names, ", "+where+".")}
	}
	for _, f := range experimentShape.fields {
		if f.kind == kList {
			props[f.name] = kinds(f, f.name)
		}
	}
	world := props["world"].(map[string]any)["properties"].(map[string]any)
	for _, f := range worldShape.fields {
		switch f.name {
		case "objects":
			world[f.name] = kinds(f, "objects")
		case "air":
			world[f.name] = map[string]any{"type": "object", "description": f.says() + "Fields: part world.air"}
		}
	}
	props["materials"] = map[string]any{"type": "object", "description": "Name to {density, source, ...}. Fields: part materials"}
	props["control"] = map[string]any{"type": "object", "required": []string{"type"}, "properties": map[string]any{
		"type": map[string]any{"enum": controllers}, "rate": controlSchema("none")["properties"].(map[string]any)["rate"]},
		"description": "Every actuator stays off without it. Fields: part control." + strings.Join(controllers[1:], ", control.")}
	m["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	m["description"] = quantityRule
	return m
}

// ExperimentSchema is the JSON Schema of an experiment file: its outline
// without a part, everything for "all", and otherwise one part, such as
// "actuators" or "actuators.dc-motor". Several parts are separated by commas;
// the answer then has each under its name.
func ExperimentSchema(part string) (map[string]any, error) {
	if many := strings.Split(part, ","); len(many) > 1 {
		out := map[string]any{"$comment": quantityRule}
		for _, p := range many {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			m, err := ExperimentSchema(p)
			if err != nil {
				return nil, err
			}
			delete(m, "$comment")
			out[p] = m
		}
		return out, nil
	}
	switch part {
	case "":
		return outline(), nil
	case "all":
		m := experimentShape.schema()
		m["properties"].(map[string]any)["control"], _ = ExperimentSchema("control")
		m["$schema"] = "https://json-schema.org/draft/2020-12/schema"
		m["description"] = quantityRule
		return m, nil
	}
	top, name, chosen := strings.Cut(part, ".")
	if top == "control" {
		if !chosen {
			var all []map[string]any
			for _, c := range controllers {
				all = append(all, controlSchema(c))
			}
			return map[string]any{"oneOf": all}, nil
		}
		if slices.Contains(controllers, name) {
			return controlSchema(name), nil
		}
		return nil, fmt.Errorf("there is no controller %q; there are %s", name, strings.Join(controllers, ", "))
	}
	fields := experimentShape.fields
	if top == "objects" {
		fields = worldShape.fields
	}
	i := slices.IndexFunc(fields, func(f field) bool { return f.name == top })
	if i < 0 {
		var all []string
		for _, f := range experimentShape.fields {
			all = append(all, f.name)
		}
		return nil, fmt.Errorf("an experiment has no part %q; its parts are %s, objects, and all", top, strings.Join(all, ", "))
	}
	f := fields[i]
	m := f.schema()
	if chosen {
		m = nil
		known := []string{}
		if f.of != nil {
			for _, v := range f.of.variants {
				if known = append(known, v.name); v.name == name {
					m = v.schema(f.of.by)
				}
			}
			for _, x := range f.of.fields {
				if known = append(known, x.name); x.name == name {
					m = x.schema()
				}
			}
		}
		if m == nil {
			return nil, fmt.Errorf("%s has no part %q; it has %s", top, name, strings.Join(known, ", "))
		}
	}
	m = maps.Clone(m)
	m["$comment"] = quantityRule
	return m, nil
}
