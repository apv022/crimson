package model

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/units"
)

// Format is the experiment format this package reads.
const Format = "crimson-experiment/1"

const maxItems = 500

// Report is the result of checking an experiment. Compiled is nil when there
// is an error among the issues.
type Report struct {
	Title       string
	Issues      Issues
	Assumptions []string
	Facts       []Fact // what is determined, assumed and left open, and by whom
	Robot       *Robot // the model with the experiment's values; nil when unreadable
	Objects     []*Body
	Ground      bool
	Initial     Initial
	Circuits    []CircuitReport
	Actuators   int
	Sensors     int
	Compiled    *Compiled
}

// Compile reads the experiment file at path, applies the overrides, reads the
// model and everything else it names, checks it and builds the compiled form.
// A missing or contradictory value that decides behaviour is an error.
func Compile(read Reader, path string, overrides []Override) (*Compiled, error) {
	rep := Check(read, path, overrides)
	if rep.Compiled != nil {
		return rep.Compiled, nil
	}
	var lines []string
	for _, i := range rep.Issues {
		if i.Severity != Error {
			continue
		}
		s := i.Where + ": " + i.Message
		if i.Fix != "" {
			s += " (" + i.Fix + ")"
		}
		lines = append(lines, s)
	}
	more := ""
	if len(lines) > 12 {
		more = fmt.Sprintf("\n… and %d more; run experiment.check for the list", len(lines)-12)
		lines = lines[:12]
	}
	return nil, errors.New(strings.Join(lines, "\n") + more)
}

// Linked lists the project files that the experiment file at path refers to,
// directly or through its model: the model, meshes, circuits, controller.
// The experiment file itself is not listed.
func Linked(read Reader, path string) ([]string, error) {
	data, err := read(path)
	if err != nil {
		return nil, fmt.Errorf("the experiment %s cannot be read: %w", path, err)
	}
	v, err := decodeJSON(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	root, _ := v.(map[string]any)
	refs := map[string]string{}
	fileRefs(v, "", refs)
	var out []string
	link := func(f string) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	var names []string
	for k := range refs {
		names = append(names, k)
	}
	slices.Sort(names)
	var bad error
	for _, k := range names {
		if k == "control.type" {
			continue
		}
		f, err := within(".", refs[k])
		if err != nil {
			bad = errors.Join(bad, fmt.Errorf("%s: %s: %w", path, k, err))
			continue
		}
		link(f)
	}
	if m, ok := root["model"].(map[string]any); ok {
		if f, ok := m["file"].(string); ok {
			if f, err := within(".", f); err == nil {
				r, err := load(read, f)
				if err != nil {
					return out, errors.Join(bad, err)
				}
				for _, x := range r.Files {
					link(x)
				}
			}
		}
	}
	return out, bad
}

// LinkedModel lists the files a model file names.
func LinkedModel(read Reader, path string) ([]string, error) {
	r, err := load(read, path)
	if err != nil {
		return nil, err
	}
	return r.Files, nil
}

type compiler struct {
	read        Reader
	path        string
	issues      Issues
	assumptions []string
	facts       []Fact
	rep         *Report
	robot       *Robot
	// blind is set when the model cannot be read. The rest is still checked,
	// except for what it says about the model.
	blind bool
	out   *Compiled

	rawParams map[string]any
	params    map[string]*term
	exprDepth int

	materials map[string]material
	files     []string
	objects   []*object3
	ground    *groundPlane
	gravity   *Vec
	sites     []site
	// selfCollide, frictionAll and friction decide the robot's contacts.
	selfCollide *bool
	frictionAll *float64
	friction    map[string]float64
	placed      *Pose
}

type groundPlane struct{ friction *float64 }

type site struct {
	name, body string
	pose       Pose
}

// Check is Compile that keeps going and reports everything it finds.
func Check(read Reader, path string, overrides []Override) *Report {
	c := &compiler{read: read, path: path, rep: &Report{}, out: &Compiled{
		Bodies: map[string]Info{}, Joints: []string{}, Actuators: []Actuator{}, Sensors: []Sensor{}, Control: map[string]any{},
		Files: []string{}, Assumptions: []string{}, Warnings: []string{}}, friction: map[string]float64{}}
	c.run(overrides)
	c.rep.Issues, c.rep.Assumptions, c.rep.Facts = c.issues, c.assumptions, c.facts
	c.rep.Initial, c.rep.Title = c.out.Initial, c.out.Title
	if !c.blind {
		c.rep.Robot = c.robot
	}
	c.rep.Ground = c.ground != nil
	c.rep.Actuators, c.rep.Sensors = len(c.out.Actuators), len(c.out.Sensors)
	for _, o := range c.objects {
		c.rep.Objects = append(c.rep.Objects, o.body)
	}
	if c.issues.Count(Error) == 0 {
		c.rep.Compiled = c.out
	}
	return c.rep
}

func (c *compiler) run(overrides []Override) {
	data, err := c.read(c.path)
	if err != nil {
		c.fail("experiment", "", "the file cannot be read: %v", err)
		return
	}
	v, err := decodeJSON(data)
	if err != nil {
		c.fail("experiment", "", "%v", err)
		return
	}
	root, ok := v.(map[string]any)
	if !ok {
		c.fail("experiment", "", "expected a JSON object")
		return
	}
	before, after := map[string]string{}, map[string]string{}
	fileRefs(root, "", before)
	for _, o := range overrides {
		if err := override(root, o); err != nil {
			c.fail("overrides", "names are dotted paths; list items go by name", "%v", err)
		}
	}
	fileRefs(root, "", after)
	same := len(before) == len(after)
	for k, f := range before {
		same = same && after[k] == f
	}
	if !same {
		c.fail("overrides", "make a second experiment file", "an override cannot change which files are read or which controller runs")
		return
	}
	o := c.object("", root)
	if f := o.str("format"); f != Format {
		c.fail("format", "", "expected %q, got %q", Format, clip(f, 60))
		if f != "" { // another version may mean other things
			return
		}
	}
	c.out.Title = o.str("title")
	if c.out.Title == "" {
		c.out.Title = strings.TrimSuffix(path.Base(c.path), path.Ext(c.path))
	}
	o.str("description")
	if v, ok := o.raw("parameters"); ok {
		c.parameters(v)
	}
	c.readMaterials(o.sub("materials"))
	c.loadModel(o.sub("model"))
	c.world(o.sub("world"))
	assume := o.list("assume", maxItems)
	actuators := o.list("actuators", maxItems)
	sensors := o.list("sensors", maxItems)
	control, initial, simulation := o.sub("control"), o.sub("initial"), o.sub("simulation")
	o.done()
	c.simulation(simulation)
	if c.robot == nil {
		c.robot, c.blind = &Robot{}, true
	}
	c.assumptionsOf(assume)
	c.actuators(actuators)
	c.control(control)
	c.sensors(sensors)
	c.robot.checkInertials()
	c.robot.checkJoints()
	c.initial(initial)
	c.issues = append(c.issues, c.robot.Issues...)
	if !c.blind {
		c.contacts()
	}
	c.account()
	for _, i := range c.issues {
		if i.Severity == Warning {
			c.out.Warnings = append(c.out.Warnings, i.Where+": "+i.Message)
		}
	}
	if c.issues.Count(Error) > 0 {
		return
	}
	for _, b := range c.robot.Bodies {
		if b.Info.MassSource == "" {
			b.Info.MassSource = "none given; it does not move by itself"
			if b.Mass == nil && len(b.Geoms) == 0 {
				b.Info.MassSource = "none; a coordinate frame"
			}
		}
		c.out.Bodies[b.Name] = b.Info
	}
	for _, o := range c.objects {
		c.out.Bodies[o.body.Name] = o.body.Info
	}
	for _, j := range c.robot.Movable() {
		c.out.Joints = append(c.out.Joints, j.Name)
	}
	for _, f := range append(slices.Clone(c.robot.Files), c.files...) {
		c.out.Files = append(c.out.Files, f)
	}
	c.out.Files = append([]string{c.robot.File}, c.out.Files...)
	slices.Sort(c.out.Files[1:])
	c.out.Files = slices.Compact(c.out.Files)
	if c.robot.Format == "mjcf" {
		c.out.MJCF, err = c.extendMJCF()
	} else {
		c.out.MJCF, err = c.emit()
	}
	if err != nil {
		c.fail("model", "", "%v", err)
	}
	c.out.Assumptions = c.assumptions
	if c.out.Assumptions == nil {
		c.out.Assumptions = []string{}
	}
}

// file resolves a project path and records it as an input.
func (c *compiler) file(where, name string, ext ...string) (string, []byte, bool) {
	f, err := within(".", name)
	if err != nil {
		c.fail(where, "", "%v", err)
		return "", nil, false
	}
	if len(ext) > 0 && !slices.Contains(ext, strings.ToLower(path.Ext(f))) {
		c.fail(where, "", "%q is not a %s file", clip(f, 120), strings.Join(ext, " or "))
		return "", nil, false
	}
	data, err := c.read(f)
	if err != nil {
		c.fail(where, "", "%s cannot be read: %v", f, err)
		return "", nil, false
	}
	return f, data, true
}

type material struct {
	density *float64
	source  string
	broken  bool
}

func (c *compiler) readMaterials(o *object) {
	c.materials = map[string]material{}
	if o == nil {
		return
	}
	var names []string
	for k := range o.m {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		m := o.sub(k)
		if m == nil {
			c.fail(o.at(k), "", "expected an object")
			continue
		}
		x := material{}
		if m.has("density") {
			if d := m.value("density", positive, "kg/m^3"); d > 0 {
				x.density = &d
			} else {
				x.broken = true // reported
			}
		}
		for _, f := range [][2]string{{"youngs_modulus", "Pa"}, {"yield_strength", "Pa"}, {"ultimate_strength", "Pa"}, {"thermal_conductivity", "W/(m*K)"}, {"specific_heat", "J/(kg*K)"}, {"thermal_expansion", "1/K"}} {
			m.value(f[0], positive, f[1])
		}
		if p := m.qty("poisson", ""); p != nil && !(*p > -1 && *p < 0.5) {
			c.fail(m.at("poisson"), "", "must be between -1 and 0.5")
		}
		if x.source = m.str("source"); x.source == "" {
			c.issues.add(Issue{Severity: Note, Where: m.path, Message: "says no source for its values", Fix: `add "source"`, File: c.path})
		}
		m.done()
		c.materials[k] = x
	}
}

func (c *compiler) densityOf(where, name string) (float64, bool) {
	m, ok := c.materials[name]
	if !ok {
		c.fail(where, "declare it under \"materials\"", "there is no material %q", clip(name, 60))
		return 0, false
	}
	if m.density == nil {
		if !m.broken {
			c.lacks(where, "add a density to it", "the material %q has no density", name)
		}
		return 0, false
	}
	return *m.density, true
}

var modelExt = []string{".urdf", ".sdf", ".xml", ".mjcf", ".xacro"}

func (c *compiler) loadModel(o *object) {
	if o == nil {
		c.fail("model", "", "is required")
		return
	}
	defer o.done()
	name := o.need("file")
	fixed := o.boolean("fixed_base")
	pos, rpy := o.vec("pos", 3, "m"), o.vec("rpy", 3, "rad")
	c.selfCollide = o.boolean("self_collision")
	if o.has("friction") {
		f := o.value("friction", notNegative, "")
		c.frictionAll = &f
	}
	if name == "" {
		return
	}
	f, err := within(".", name)
	if err != nil {
		c.fail(o.at("file"), "", "%v", err)
		return
	}
	if !slices.Contains(modelExt, strings.ToLower(path.Ext(f))) {
		c.fail(o.at("file"), "", "%q is not a URDF, SDF or MJCF file (.urdf, .sdf, .xml, .mjcf)", clip(f, 120))
		return
	}
	r, err := load(c.read, f)
	if err != nil {
		c.fail("model", "", "%v", err)
		return
	}
	c.robot = r
	if r.Format == "mjcf" {
		for _, k := range []string{"fixed_base", "pos", "rpy", "self_collision", "friction"} {
			if o.has(k) {
				c.fail(o.at(k), "change the MJCF file", "an MJCF model says this itself")
			}
		}
		c.selfCollide, c.frictionAll = nil, nil
		return
	}
	if pos != nil || rpy != nil {
		p := BodyPose{pos, rpy}.pose(Pose{Quat: identity})
		c.placed = &p
	}
	var roots []*Body
	for _, b := range r.Bodies {
		if b.Parent < 0 {
			roots = append(roots, b)
			if c.placed != nil {
				b.Pose = c.placed.Mul(b.Pose)
			}
		}
	}
	if fixed != nil && *fixed {
		if free := slices.DeleteFunc(slices.Clone(roots), func(b *Body) bool { return b.Welded || len(b.Joints) > 0 }); len(free) > 1 {
			c.fail(o.at("fixed_base"), "fix the links to \"world\" in the SDF", "the model has %d loose root links, so it is not clear which to fix", len(free))
		}
	}
	for _, b := range roots {
		if b.Name == worldLink && fixed != nil && !*fixed {
			c.fail(o.at("fixed_base"), "rename the root link, or set fixed_base to true", "the root link of the model is called world, which fixes it")
		}
		if b.Welded || len(b.Joints) > 0 {
			continue
		}
		if fixed != nil && *fixed {
			b.Welded = true
			continue
		}
		if fixed == nil {
			c.assume(byCrimson, "The base %q floats: neither the model nor the experiment fixes it (model.fixed_base).", b.Name)
		}
		b.Joints = []*Joint{{Name: "free:" + b.Name, Type: "free"}}
	}
	if c.selfCollide == nil {
		c.selfCollide = r.SelfCollide
	}
	if c.selfCollide == nil {
		yes := true
		c.selfCollide = &yes
		c.assume(byCrimson, "Links of the model collide with each other unless a joint connects them directly.")
	}
}

// standardGravity is the conventional value, used when none is declared.
const standardGravity = 9.80665

func (c *compiler) world(o *object) {
	if o == nil {
		o = c.object("world", nil)
	}
	if g := o.vec("gravity", 3, "m/s^2"); g != nil {
		c.gravity = &Vec{g[0], g[1], g[2]}
	} else if !o.has("gravity") && (c.robot == nil || c.robot.Format != "mjcf") {
		c.gravity = &Vec{0, 0, -standardGravity}
		c.assume(byCrimson, "Gravity is the standard 9.80665 m/s^2 along -z; the experiment does not say.")
	}
	if g := o.sub("ground"); g != nil {
		c.ground = &groundPlane{}
		if g.has("friction") {
			f := g.value("friction", notNegative, "")
			c.ground.friction = &f
		} else {
			c.lacks(g.at("friction"), "give the sliding friction coefficient", "is required")
		}
		g.done()
	}
	for _, x := range o.list("objects", maxItems) {
		c.object3(x)
	}
	if a := o.sub("air"); a != nil && c.robot != nil {
		c.air(a)
	}
	o.done()
}

// air reads the drag on bodies and the wind, which acts only through it.
func (c *compiler) air(o *object) {
	a := &Air{Wind: o.vec("wind", 3, "m/s"), From: o.value("from", notNegative, "s"), Until: o.value("until", positive, "s")}
	a.Density = o.must("density", "1.225 kg/m^3 is the standard atmosphere at sea level", positive, "kg/m^3")
	if a.Wind == nil {
		a.Wind = []float64{0, 0, 0}
		if o.has("from") || o.has("until") {
			c.fail(o.at("wind"), "", "is required with a start or an end")
		}
	}
	if a.Until > 0 && a.Until <= a.From {
		c.fail(o.at("until"), "", "must be after from")
	}
	seen := map[string]bool{}
	for _, x := range o.list("drag", maxItems) {
		b := c.bodyRef(x)
		d := Drag{Coefficient: x.must("coefficient", "about 1 for a blunt body", positive, ""), Area: x.must("area", "the silhouette that the coefficient refers to", positive, "m^2")}
		x.done()
		if b == nil {
			continue
		}
		if seen[b.Name] {
			c.fail(x.at("body"), "", "the body %q is listed twice", b.Name)
		}
		i := slices.Index(c.robot.Bodies, b)
		if i >= 0 && !c.robot.Moves(i) || i < 0 && len(b.Joints) == 0 {
			c.fail(x.at("body"), "", "%q cannot move, so drag on it does nothing", b.Name)
		}
		seen[b.Name], d.Body = true, b.Name
		a.Drag = append(a.Drag, d)
		c.assume(byCrimson, "Air drag on %q is 1/2 rho C A u^2 against its speed u relative to the wind, at its centre of mass: the same from every side, without lift or torque.", b.Name)
	}
	if len(a.Drag) == 0 && !o.broken("drag") {
		c.fail(o.at("drag"), `give [{"body": ..., "coefficient": ..., "area": ...}]`, "is required: wind acts only on bodies with a drag")
	}
	if m := c.robot.mjcf; m != nil {
		for _, n := range m.root.all("option") {
			for _, name := range []string{"density", "viscosity"} {
				if v := m.one(n, "main", "option", name); v != nil && *v != 0 {
					c.fail(o.path, "remove one of them", "the model already has air of its own (option %s)", name)
				}
			}
		}
	}
	o.done()
	c.out.Air = a
}

// object3 is a thing in the world that is not part of the model.
type object3 struct {
	body     *Body
	friction *float64
	fixed    bool
}

func (c *compiler) object3(o *object) {
	defer o.done()
	b := &Body{Name: o.need("name"), Parent: -1, Pose: Pose{Quat: identity}}
	g := &Geom{Pose: Pose{Quat: identity}, Scale: Vec{1, 1, 1}, Role: "both", RGBA: []float64{0.6, 0.6, 0.65, 1}}
	x := &object3{body: b}
	if f := o.boolean("fixed"); f != nil {
		x.fixed = *f
	}
	switch g.Type = o.pick("type", "", "box", "sphere", "cylinder", "capsule"); g.Type {
	case "box":
		if s := o.vec("size", 3, "m"); s != nil {
			g.Size = []float64{s[0] / 2, s[1] / 2, s[2] / 2}
			if !(min(s[0], s[1], s[2]) > 0) {
				c.fail(o.at("size"), "", "edge lengths must be greater than zero")
			}
		} else if !o.has("size") {
			c.lacks(o.at("size"), "", "a box needs its three edge lengths")
		}
	case "sphere":
		g.Size = []float64{o.must("radius", "", positive, "m")}
	case "cylinder", "capsule":
		g.Size = []float64{o.must("radius", "", positive, "m"), o.must("length", "", positive, "m") / 2}
	default:
		if !o.has("type") {
			c.lacks(o.at("type"), "", "is required: box, sphere, cylinder or capsule")
		}
		for _, k := range []string{"size", "radius", "length"} {
			o.has(k)
		}
	}
	// A shape without a size has no volume, but the rest is still checked.
	shaped := len(g.Size) > 0
	for _, s := range g.Size {
		shaped = shaped && s > 0
	}
	if shaped {
		b.Geoms = []*Geom{g}
	}
	if !o.has("pos") {
		c.lacks(o.at("pos"), "", "is required")
	}
	b.Pose = BodyPose{o.vec("pos", 3, "m"), o.vec("rpy", 3, "rad")}.pose(b.Pose)
	if s := o.str("color"); s != "" {
		rgba, err := parseColor(s)
		if err != nil {
			c.fail(o.at("color"), "", "%v", err)
		} else {
			g.RGBA = rgba
		}
	}
	if o.has("friction") {
		f := o.value("friction", notNegative, "")
		x.friction = &f
	}
	c.objectMass(o, b, g, x.fixed, shaped)
	if b.Name == "" || !shaped {
		return
	}
	if b.Name == "world" || b.Name == "ground" || c.robot != nil && c.robot.Body(b.Name) != nil ||
		slices.ContainsFunc(c.objects, func(y *object3) bool { return y.body.Name == b.Name }) {
		c.fail(o.at("name"), "", "the name %q is taken", b.Name)
		return
	}
	if !x.fixed {
		b.Joints = []*Joint{{Name: "free:" + b.Name, Type: "free"}}
	}
	c.objects = append(c.objects, x)
}

func (c *compiler) objectMass(o *object, b *Body, g *Geom, fixed, shaped bool) {
	var s solid
	if shaped {
		s, _ = g.solid()
	}
	mat := o.str("material")
	density, hasDensity := 0.0, false
	if o.has("density") {
		density, hasDensity = o.value("density", positive, "kg/m^3"), true
		b.Info.MassSource = "volume times the density declared in the experiment"
	}
	if mat != "" {
		if hasDensity {
			c.fail(o.at("density"), "", "give either a density or a material")
		}
		density, hasDensity = c.densityOf(o.at("material"), mat)
		b.Info = Info{MassSource: "volume times the density of " + mat, Material: mat}
	}
	var mass float64
	switch {
	case o.has("mass"):
		mass = o.value("mass", positive, "kg")
		if hasDensity && shaped {
			if want := s.mass * density; math.Abs(mass-want) > 0.01*want {
				c.fail(o.at("mass"), "give one of them", "%s kg contradicts volume times density, %.4g kg", num(mass), want)
			}
		}
		b.Info.MassSource = "declared in the experiment"
	case hasDensity:
		mass = s.mass * density
	case fixed:
		b.Info.MassSource = "none; it is fixed to the world"
		return
	default:
		if mat == "" { // a material that does not work has been reported
			c.lacks(o.at("mass"), "give a mass, a density or a material, or set fixed to true", "is required for an object that can move")
		}
		o.has("inertia")
		return
	}
	if !shaped || !(mass > 0) {
		o.has("inertia")
		return
	}
	b.Mass = &mass
	if i := o.vec("inertia", 3, "kg*m^2"); i != nil {
		m := diag(Vec{i[0], i[1], i[2]})
		b.Inertia = &m
		probe := &Robot{File: c.path, Bodies: []*Body{b}}
		probe.checkInertia(b, o.path, Error)
		c.issues = append(c.issues, probe.Issues...)
		return
	}
	m := s.scaled(mass / s.mass).inertia
	b.Inertia = &m
	if !fixed {
		c.assume(byCrimson, "The mass of %q is spread evenly over its volume.", b.Name)
	}
}

func parseColor(s string) ([]float64, error) {
	hex := strings.TrimPrefix(s, "#")
	if hex == s || len(hex) != 6 && len(hex) != 8 {
		return nil, fmt.Errorf("a color is written #rrggbb or #rrggbbaa")
	}
	out := []float64{0, 0, 0, 1}
	for i := 0; i < len(hex); i += 2 {
		var v int
		for _, ch := range hex[i : i+2] {
			d := strings.IndexRune("0123456789abcdef", ch|0x20)
			if d < 0 {
				return nil, fmt.Errorf("a color is written #rrggbb or #rrggbbaa")
			}
			v = v*16 + d
		}
		out[i/2] = math.Round(float64(v)/255*1e4) / 1e4
	}
	return out, nil
}

// assumptionsOf fills in values that the model lacks. Each needs a reason and
// none may replace what the model says.
func (c *compiler) assumptionsOf(list []*object) {
	seen := map[string]bool{}
	for _, o := range list {
		body, joint := o.str("body"), o.str("joint")
		if body == "" && joint == "" || body != "" && joint != "" {
			c.fail(o.path, "", "name either a body or a joint")
			continue
		}
		key := "body " + body
		if joint != "" {
			key = "joint " + joint
		}
		if seen[key] {
			c.fail(o.path, "", "%s has two entries", key)
		}
		seen[key] = true
		reason := o.need("reason")
		if joint != "" {
			c.assumeJoint(o, joint, reason)
		} else {
			c.assumeBody(o, body, reason)
		}
		o.done()
	}
}

func (c *compiler) assumeBody(o *object, name, reason string) {
	b := c.robot.Body(name)
	if b == nil {
		if !c.blind {
			c.fail(o.at("body"), "", "the model has no body %q%s", clip(name, 60), among(c.bodyNames()))
		}
		for k := range o.m {
			o.used[k] = true
		}
		return
	}
	var said []string
	note := func(format string, a ...any) { said = append(said, fmt.Sprintf(format, a...)) }
	if o.has("friction") {
		f := o.value("friction", notNegative, "")
		c.friction[name] = f
		note("friction %s", num(f))
	}
	density, have := 0.0, false
	if o.has("density") {
		density, have = o.value("density", positive, "kg/m^3"), true
		b.Info.Material = ""
	}
	mat := o.str("material")
	if mat != "" {
		if have {
			c.fail(o.at("density"), "", "give either a density or a material")
		}
		if density, have = c.densityOf(o.at("material"), mat); have {
			b.Info.Material = mat
		}
	}
	com := o.vec("com", 3, "m")
	var inertia *Mat
	if v, ok := o.raw("inertia"); ok {
		if l, ok := v.([]any); ok && len(l) == 6 {
			if i := o.vec("inertia", 6, "kg*m^2"); i != nil {
				inertia = &Mat{{i[0], i[3], i[4]}, {i[3], i[1], i[5]}, {i[4], i[5], i[2]}}
			}
		} else if i := o.vec("inertia", 3, "kg*m^2"); i != nil {
			m := diag(Vec{i[0], i[1], i[2]})
			inertia = &m
		}
	}
	hasMass := o.has("mass")
	mass := o.value("mass", notNegative, "kg")
	known := b.Mass != nil && !b.massless
	if c.robot.Format == "mjcf" && (have || hasMass || inertia != nil || com != nil) {
		if err := c.robot.mjcf.assumable(b); err != nil {
			c.fail(o.path, "", "%v", err)
			return
		}
	}
	switch {
	case (have || hasMass) && known:
		c.fail(o.path, "change the model, or remove the assumption", "the model already gives %q a mass of %s kg", name, num(*b.Mass))
		return
	case inertia != nil && known && b.Inertia != nil:
		c.fail(o.at("inertia"), "change the model, or remove the assumption", "the model already gives %q an inertia", name)
		return
	case com != nil && known && b.Inertia != nil:
		c.fail(o.at("com"), "", "the model already gives the centre of mass of %q", name)
		return
	}
	if have {
		m, center, i, err := c.massFrom(b, density)
		if err != nil {
			c.fail(o.path, "give mass and inertia instead", "cannot compute the mass of %q from its density: %v", name, err)
			return
		}
		if hasMass {
			// The density then only spreads the declared mass.
			c.fail(o.at("mass"), "", "give either a mass or a density")
			return
		}
		b.Mass, b.Inertia = &m, &i
		b.COM = center
		note("%.6g kg and its inertia from the density %s kg/m^3 and the volume of its shapes", m, num(density))
	}
	if hasMass {
		b.Mass, b.massless = &mass, mass == 0
		note("mass %s kg", num(mass))
		if mass > 0 && inertia == nil && b.Inertia == nil {
			c.lacks(o.at("inertia"), "give [ixx, iyy, izz] about the centre of mass, or a density or material instead of the mass", "is required with a mass")
		}
	}
	if inertia != nil {
		b.Inertia = inertia
		note("its inertia")
	}
	if com != nil {
		b.COM = Vec{com[0], com[1], com[2]}
		note("its centre of mass")
	} else if hasMass && mass > 0 {
		note("centre of mass at the origin of the body")
	}
	if len(said) == 0 {
		c.fail(o.path, "", "assumes nothing: give a mass and inertia, a density, a material or a friction")
		return
	}
	// What the reader found missing is given now, or checkInertials says so.
	c.robot.Issues = slices.DeleteFunc(c.robot.Issues, func(i Issue) bool { return i.Missing && i.Where == "body "+name })
	if have || hasMass {
		b.Undeclared = nil
		b.Info.MassSource = assumedBy + reason
		if c.robot.Format == "mjcf" {
			c.robot.mjcf.assumed[b.Name] = true
		}
	}
	c.assume(byExperiment, "Body %q: %s. Reason given: %s", name, strings.Join(said, ", "), reason)
}

func (c *compiler) massFrom(b *Body, density float64) (float64, Vec, Mat, error) {
	if m := c.robot.mjcf; m != nil {
		s, _, err := m.sum(b, &density)
		if err == nil && s.mass == 0 {
			err = errors.New("it has no shape to take a volume from")
		}
		return s.mass, s.com, s.inertia, err
	}
	return b.massOf(density)
}

func (c *compiler) assumeJoint(o *object, name, reason string) {
	j, _ := c.robot.Joint(name)
	if j == nil || j.Type != "hinge" && j.Type != "slide" {
		if !c.blind {
			c.fail(o.at("joint"), "", "the model has no movable joint %q%s", clip(name, 60), among(c.jointNames()))
		}
		for k := range o.m {
			o.used[k] = true
		}
		return
	}
	u := jointUnits(j)
	var said []string
	set := func(field string, dst **float64, accept ...string) {
		if !o.has(field) {
			return
		}
		v := o.value(field, notNegative, accept...)
		if *dst != nil {
			c.fail(o.at(field), "change the model, or remove the assumption", "the model already gives %q a %s of %s", name, field, num(**dst))
			return
		}
		*dst, j.declared = &v, true
		said = append(said, fmt.Sprintf("%s %s %s", field, num(v), accept[0]))
	}
	set("damping", &j.Damping, u.damping...)
	set("friction", &j.Friction, u.force)
	set("effort", &j.Effort, u.force)
	set("velocity", &j.Velocity, u.speed)
	if len(said) == 0 {
		c.fail(o.path, "", "assumes nothing: give damping, friction, effort or velocity")
		return
	}
	c.assume(byExperiment, "Joint %q: %s. Reason given: %s", name, strings.Join(said, ", "), reason)
}

type jointUnit struct {
	pos, speed, force string
	damping           []string
}

func jointUnits(j *Joint) jointUnit {
	if j == nil { // the model cannot be read: accept what either kind takes
		return jointUnit{"rad", "rad/s", "N*m", []string{"N*m*s/rad", "N*m*s", "N*s/m"}}
	}
	if j.Type == "slide" {
		return jointUnit{"m", "m/s", "N", []string{"N*s/m"}}
	}
	return jointUnit{"rad", "rad/s", "N*m", []string{"N*m*s/rad", "N*m*s"}}
}

func (c *compiler) bodyNames() []string {
	var out []string
	for _, b := range c.robot.Bodies {
		out = append(out, b.Name)
	}
	return out
}

func (c *compiler) jointNames() []string {
	var out []string
	for _, j := range c.robot.Movable() {
		out = append(out, j.Name)
	}
	return out
}

// among lists what could have been meant.
func among(have []string) string {
	if len(have) == 0 {
		return ""
	}
	more := ""
	if len(have) > 12 {
		have, more = have[:12], ", …"
	}
	return " (it has " + strings.Join(have, ", ") + more + ")"
}

// reference checks the name of a body or joint used by o.
func (c *compiler) bodyRef(o *object) *Body {
	name := o.need("body")
	if name == "" {
		return nil
	}
	b := c.robot.Body(name)
	if b == nil {
		for _, x := range c.objects {
			if x.body.Name == name {
				return x.body
			}
		}
		if !c.blind {
			c.fail(o.at("body"), "", "the model has no body %q%s", clip(name, 60), among(c.bodyNames()))
		}
	}
	return b
}

func (c *compiler) jointRef(o *object) *Joint {
	name := o.need("joint")
	if name == "" {
		return nil
	}
	j, _ := c.robot.Joint(name)
	if j == nil || j.Type != "hinge" && j.Type != "slide" {
		if c.blind {
			return nil
		}
		fix := ""
		for _, b := range c.robot.Bodies {
			if b.Name == name {
				fix = "that is a body, not a joint"
			}
		}
		c.fail(o.at("joint"), fix, "the model has no movable joint %q%s", clip(name, 60), among(c.jointNames()))
		return nil
	}
	return j
}

func (c *compiler) unique(o *object, seen map[string]bool) string {
	name := o.need("name")
	if name != "" && seen[name] {
		c.fail(o.at("name"), "", "the name %q is used twice", name)
	}
	seen[name] = true
	return name
}

func (c *compiler) initial(o *object) {
	c.out.Initial = Initial{Joints: map[string]float64{}, Bodies: map[string]BodyPose{}}
	in := &c.out.Initial
	if o != nil {
		if js := o.sub("joints"); js != nil {
			for _, name := range slices.Sorted(maps.Keys(js.m)) {
				j, _ := c.robot.Joint(name)
				if j == nil || j.Type != "hinge" && j.Type != "slide" {
					js.used[name] = true
					if !c.blind {
						c.fail(js.at(clip(name, 60)), "", "the model has no movable joint of this name%s", among(c.jointNames()))
					}
					continue
				}
				if v := js.qty(name, jointUnits(j).pos); v != nil {
					in.Joints[name] = *v
				}
			}
		}
		if bs := o.sub("bodies"); bs != nil {
			for _, name := range slices.Sorted(maps.Keys(bs.m)) {
				free := c.blind
				for _, b := range slices.Concat(c.robot.Bodies, c.objectBodies()) {
					free = free || b.Name == name && len(b.Joints) == 1 && b.Joints[0].Type == "free"
				}
				p := bs.sub(name)
				if p == nil {
					continue
				}
				pose := BodyPose{Pos: p.vec("pos", 3, "m"), RPY: p.vec("rpy", 3, "rad")}
				p.done()
				if !free {
					c.fail(p.path, "", "there is no free body of this name; the start of other bodies follows from the joints")
					continue
				}
				if pose.Pos == nil {
					at := c.startOf(name)
					pose.Pos = at.Pos[:]
				}
				in.Bodies[name] = pose
			}
		}
		o.done()
	}
	for _, j := range c.robot.Movable() {
		if j.Mimic == nil {
			continue
		}
		want, ok := c.robot.Follow(in.Joints)[j.Name]
		if led, given := in.Joints[j.Name]; given && ok && math.Abs(led-want) > 1e-6 {
			c.fail("initial.joints."+j.Name, "", "follows %q, which puts it at %.5g, not %.5g", j.Mimic.Joint, want, led)
		}
	}
	in.Joints = c.robot.Follow(in.Joints)
	for _, j := range c.robot.Movable() {
		q, given := in.Joints[j.Name]
		if !given {
			q = j.Ref
		}
		if j.Range != nil && (q < j.Range[0]-1e-9 || q > j.Range[1]+1e-9) {
			how := "starts at"
			if !given {
				how = "starts, unless told otherwise, at"
			}
			c.fail("initial.joints."+j.Name, "give a start position within the limits", "%s %.5g, outside its limits %.5g to %.5g", how, q, j.Range[0], j.Range[1])
		}
	}
}

func (c *compiler) objectBodies() []*Body {
	var out []*Body
	for _, x := range c.objects {
		out = append(out, x.body)
	}
	return out
}

func (c *compiler) startOf(name string) Pose {
	for _, b := range slices.Concat(c.robot.Bodies, c.objectBodies()) {
		if b.Name == name {
			return b.Pose
		}
	}
	return Pose{Quat: identity}
}

func (c *compiler) simulation(o *object) {
	s := Simulation{Timestep: 1e-3, RecordHz: 50, Seed: 1, Integrator: "implicitfast"}
	defer func() { c.out.Simulation = s }()
	if o == nil {
		c.fail("simulation", "", "is required, with at least a duration")
		return
	}
	s.Duration = o.must("duration", "", positive, "s")
	if s.Duration > 86400 {
		c.fail(o.at("duration"), "", "is longer than a day")
	}
	if o.has("timestep") {
		s.Timestep = o.value("timestep", positive, "s")
		if s.Timestep > 0.05 {
			c.fail(o.at("timestep"), "1 ms is usual", "%s s is too coarse for a rigid-body simulation", num(s.Timestep))
		}
		if s.Timestep > 0 && s.Duration/s.Timestep > 5e7 {
			c.fail(o.at("timestep"), "", "the run would take %.3g steps, more than 50 million", s.Duration/s.Timestep)
		}
	} else {
		c.assume(byCrimson, "The time step is 1 ms, the default.")
	}
	if o.has("record_rate") {
		s.RecordHz = o.value("record_rate", positive, "Hz")
	}
	if s.Timestep > 0 && s.RecordHz*s.Timestep > 1 {
		c.warn(o.at("record_rate"), "", "is faster than the time step; every step is recorded")
		s.RecordHz = 1 / s.Timestep
	}
	if f := o.qty("seed", ""); f != nil {
		if *f != math.Trunc(*f) || *f < 0 || *f > 1<<53 {
			c.fail(o.at("seed"), "", "must be a whole number from 0")
		}
		s.Seed = int64(*f)
	}
	s.Integrator = o.pick("integrator", s.Integrator, "Euler", "RK4", "implicit", "implicitfast")
	if !o.has("integrator") {
		c.assume(byCrimson, "The integrator is implicitfast, the default; RK4 keeps the energy better in long swings without friction.")
	}
	if o.has("contact_time") {
		if s.ContactTime = o.value("contact_time", positive, "s"); s.ContactTime > 0 && s.ContactTime < 2*s.Timestep*(1-1e-9) {
			c.fail(o.at("contact_time"), "", "must be at least two time steps (%s s)", num(2*s.Timestep))
		}
	}
	o.done()
}

// contacts states how the robot's contacts get their friction.
func (c *compiler) contacts() {
	if c.robot.Format == "mjcf" {
		c.adaptMJCF()
		return
	}
	collides, mesh := false, false
	var bare []string
	for _, b := range c.robot.Bodies {
		has := false
		for _, g := range b.Geoms {
			if g.Role == "visual" {
				continue
			}
			has = has || g.Friction == nil
			collides = true
			mesh = mesh || g.Type == "mesh"
		}
		if _, ok := c.friction[b.Name]; has && !ok && c.frictionAll == nil {
			bare = append(bare, b.Name)
		}
	}
	if !collides && len(c.objects) == 0 {
		return
	}
	if collides && len(bare) > 0 {
		more := ""
		if len(bare) > 8 {
			more = fmt.Sprintf(" and %d more", len(bare)-8)
			bare = bare[:8]
		}
		c.assume(byCrimson, "No friction is given for %s%s, so a contact uses the friction of the other surface, or none when neither gives one (model.friction sets one).", strings.Join(bare, ", "), more)
	}
	for _, o := range c.objects {
		if o.friction == nil {
			c.assume(byCrimson, "No friction is given for the object %q, so a contact uses the friction of the other surface.", o.body.Name)
		}
	}
	c.assume(byMuJoCo, "Where both surfaces of a contact give a friction, the larger one counts.")
	stiff := "its default stiffness (solref 0.02 1)"
	if t := c.out.Simulation.ContactTime; t > 0 {
		stiff = "a time constant of " + num(t) + " s (simulation.contact_time)"
	}
	c.assume(byMuJoCo, "Contacts and joint limits are MuJoCo's soft constraints with %s; rolling and torsional friction are not modelled.", stiff)
	if mesh {
		c.assume(byMuJoCo, "Collision meshes are replaced by their convex hulls.")
	}
}

// plain converts every quantity of a control object to a number in SI. code
// says that the user's own controller reads it, which may want any text.
func (c *compiler) plain(v any, where string, code bool) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for _, k := range slices.Sorted(maps.Keys(x)) {
			out[k] = c.plain(x[k], joinPath(where, k), code)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = c.plain(item, fmt.Sprintf("%s[%d]", where, i), code)
		}
		return out
	case string:
		if expr, ok := strings.CutPrefix(strings.TrimSpace(x), "="); ok {
			t, err := c.expression(expr)
			if err != nil {
				c.fail(where, "", "%v", err)
			}
			return t.v
		}
		q, err := units.Split(x)
		if err != nil || q.Unit == "" {
			return x
		}
		u, err := units.ParseUnit(q.Unit)
		if err != nil {
			if fix := "write it with a known unit, such as N*m or deg"; code {
				c.warn(where, fix, "%q looks like a quantity, but %v; the controller gets it as text", clip(x, 40), err)
			} else if !strings.HasSuffix(where, ".name") && !strings.HasSuffix(where, ".title") {
				c.fail(where, fix, "%q looks like a quantity, but %v", clip(x, 40), err)
			}
			return x
		}
		if q.Unit == "degC" || q.Unit == "°C" {
			return q.Value
		}
		return u.ToSI(q.Value)
	}
	return v
}

// Controllers that come with Crimson. python runs the user's own.
var controllers = []string{"none", "hold", "joint-trajectory", "diff-drive", "quadrotor", "python"}

func (c *compiler) control(o *object) {
	if o == nil {
		c.assume(byCrimson, "There is no controller: every actuator stays off (a motor coasts).")
		o = c.object("control", map[string]any{"type": "none"})
	}
	typ := o.need("type")
	if typ != "" && !slices.Contains(controllers, typ) {
		c.fail(o.at("type"), "", "%q is not one of %s", clip(typ, 40), strings.Join(controllers, ", "))
	}
	if typ == "python" {
		if f := o.need("file"); f != "" {
			if f, _, ok := c.file(o.at("file"), f, ".py"); ok {
				c.files = append(c.files, f)
			}
		}
	} else if o.has("file") {
		c.fail(o.at("file"), "use the type python", "only a python controller has a file")
	}
	step := 1 / c.out.Simulation.Timestep
	c.out.ControlHz = step
	if o.has("rate") {
		if r := o.value("rate", positive, "Hz"); r > 0 {
			c.out.ControlHz = r
			if r > step*(1+1e-9) {
				c.fail(o.at("rate"), "", "%s Hz is faster than the simulation's %s steps per second", num(r), num(step))
			} else if n := step / r; math.Abs(n-math.Round(n)) > 1e-6*n {
				c.warn(o.at("rate"), "choose a rate that divides the steps per second", "%s Hz is not a whole number of time steps apart", num(r))
			}
		}
	} else if typ != "none" {
		c.assume(byCrimson, "The controller runs at every time step; no rate is given.")
	}
	if !c.blind {
		for _, k := range slices.Sorted(maps.Keys(o.m)) {
			c.names(o.at(k), k, o.m[k])
		}
	}
	c.out.Control, _ = c.plain(o.m, "control", typ == "python").(map[string]any)
	if c.out.Control == nil {
		c.out.Control = map[string]any{}
	}
	if s, ok := o.m["state"].(string); ok && s == "truth" {
		c.assume(byExperiment, "The controller reads the true state instead of the sensors (control.state is truth).")
	}
}

// names checks the joints and actuators a controller's settings mention.
func (c *compiler) names(where, key string, v any) {
	check := func(s string) {
		switch key {
		case "joint", "joints":
			if j, _ := c.robot.Joint(s); j == nil {
				c.fail(where, "", "the model has no joint %q%s", clip(s, 60), among(c.jointNames()))
			}
		case "actuator", "actuators":
			if !slices.ContainsFunc(c.out.Actuators, func(a Actuator) bool { return a.Name == s }) {
				c.fail(where, "", "there is no actuator %q", clip(s, 60))
			}
		}
	}
	switch x := v.(type) {
	case string:
		check(x)
	case []any:
		for _, item := range x {
			if s, ok := item.(string); ok {
				check(s)
			}
		}
	case map[string]any:
		if key == "joints" || key == "actuators" {
			for k := range x {
				check(k)
			}
		}
	}
}
