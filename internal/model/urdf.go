package model

import (
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
)

// Inspect reads a model file and everything it names, and checks it. The
// error is for a file that cannot be read as a model at all; what is wrong
// with a readable one is in Issues.
func Inspect(read Reader, file string) (*Robot, error) {
	r, err := load(read, file)
	if err != nil {
		return nil, err
	}
	r.checkInertials()
	r.checkJoints()
	r.checkMeshes()
	return r, nil
}

// checkMeshes says which meshes cannot give a volume. It matters to whoever
// wants a mass from them, not to a simulation.
func (r *Robot) checkMeshes() {
	for _, file := range r.Files {
		if m := r.meshes[file]; m != nil && !m.Closed {
			r.Issues.add(Issue{Severity: Warning, Where: "mesh " + file, File: file, Message: "is not closed (its triangles do not enclose a volume), so no volume, mass or inertia can be worked out from it",
				Fix: "export the part as one watertight solid"})
		}
	}
}

// load parses by file type without the physical checks.
func load(read Reader, file string) (*Robot, error) {
	data, err := read(file)
	if err != nil {
		return nil, fmt.Errorf("the model %s cannot be read: %w", file, err)
	}
	r, err := parseModel(read, file, data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if len(r.Bodies) == 0 {
		return nil, fmt.Errorf("%s: the model has no links", file)
	}
	return r, nil
}

func parseModel(read Reader, file string, data []byte) (*Robot, error) {
	if strings.HasSuffix(strings.ToLower(file), ".xacro") {
		return nil, errXacro
	}
	count := 0
	root, err := parseXML(file, data, &count)
	if err != nil {
		return nil, err
	}
	xacro := false
	root.walk(func(n *node) {
		xacro = xacro || strings.Contains(n.Space, "xacro")
		if root.Name == "robot" {
			for _, a := range n.Attrs {
				xacro = xacro || strings.Contains(a.Value, "${") || strings.Contains(a.Value, "$(")
			}
		}
	})
	if xacro {
		return nil, errXacro
	}
	switch root.Name {
	case "robot":
		return parseURDF(read, file, root)
	case "sdf":
		return parseSDF(read, file, root)
	case "mujoco":
		return parseMJCF(read, file, root, &count)
	case "mujocoinclude":
		return nil, fmt.Errorf("this file is a part that another MJCF file includes; open that one")
	}
	return nil, fmt.Errorf("the root element is <%s>, not <robot> (URDF), <sdf> or <mujoco>", clip(root.Name, 40))
}

var errXacro = fmt.Errorf("this is a xacro template, which is a program that writes URDF; expand it first: xacro model.urdf.xacro > model.urdf")

// numbers reads an attribute or text as exactly n finite numbers. A bad value
// is an issue and gives ok = false; an absent one gives def.
func (r *Robot) numbers(n *node, where, name, text string, present bool, count int, def []float64) ([]float64, bool) {
	if !present {
		return def, def != nil
	}
	v, err := parseFloats(text)
	if err == nil && len(v) != count {
		err = fmt.Errorf("expected %d numbers, got %d", count, len(v))
	}
	if err != nil {
		r.note(Error, n, where, "", "%s: %v", name, err)
		return def, false
	}
	return v, true
}

func (r *Robot) attrNums(n *node, where, name string, count int, def []float64) ([]float64, bool) {
	s, ok := n.get(name)
	return r.numbers(n, where, "<"+nodeName(n)+" "+name+">", s, ok, count, def)
}

func nodeName(n *node) string {
	if n == nil {
		return "?"
	}
	return n.Name
}

// scalar reads an optional number; nil when absent or bad.
func (r *Robot) scalar(n *node, where, name string) *float64 {
	s, ok := n.get(name)
	if !ok {
		return nil
	}
	v, ok := r.numbers(n, where, "<"+n.Name+" "+name+">", s, true, 1, nil)
	if !ok {
		return nil
	}
	return &v[0]
}

func (r *Robot) origin(parent *node, where string) Pose {
	p := Pose{Quat: identity}
	o := parent.child("origin")
	if o == nil {
		return p
	}
	if v, ok := r.attrNums(o, where, "xyz", 3, []float64{0, 0, 0}); ok {
		p.Pos = Vec{v[0], v[1], v[2]}
	}
	if v, ok := r.attrNums(o, where, "rpy", 3, []float64{0, 0, 0}); ok {
		p.Quat = fromRPY(v[0], v[1], v[2])
	}
	if v, ok := o.get("rpy"); ok {
		r.turns(o, where, "rpy", v)
	}
	if _, ok := o.get("quat_xyzw"); ok {
		r.note(Error, o, where, "use rpy", "the quat_xyzw attribute is not supported")
	}
	return p
}

// turns warns about angles of more than a full turn, which are degrees where
// the format wants radians.
func (r *Robot) turns(n *node, where, name, text string) {
	v, _ := parseFloats(text)
	for _, a := range v[max(0, len(v)-3):] {
		if math.Abs(a) > 2*math.Pi+0.01 {
			r.note(Warning, n, where, "angles are in rad", "the angle %s in %s is more than a full turn; it looks like degrees", num(a), name)
			return
		}
	}
}

// skip lists children that the reader does not use, and those given twice of
// which it uses the first.
func (r *Robot) skip(n *node, where string, known ...string) {
	seen := map[string]bool{}
	for _, c := range n.Children {
		if slices.Contains(known, c.Name) {
			if seen[c.Name] && c.Name != "visual" && c.Name != "collision" {
				r.note(Warning, c, where, "keep one", "<%s> is given twice; the first one is used", c.Name)
			}
			seen[c.Name] = true
			continue
		}
		r.note(Warning, c, where, "", "<%s> is not supported and was not used", c.Name)
	}
}

func parseURDF(read Reader, file string, root *node) (*Robot, error) {
	r := &Robot{Name: root.attr("name"), Format: "urdf", File: file}
	colors := map[string][]float64{}
	for _, m := range root.all("material") {
		if c := m.child("color"); c != nil {
			if v, ok := r.attrNums(c, "material "+m.attr("name"), "rgba", 4, nil); ok {
				colors[m.attr("name")] = v
			}
		}
	}
	links := map[string]*Body{}
	for _, n := range root.all("link") {
		name := n.attr("name")
		if err := nameOK("link", name, n); err != nil {
			return nil, err
		}
		if links[name] != nil {
			r.note(Error, n, "body "+name, "give every link its own name", "two links are called %q; the second one was left out", name)
			continue
		}
		if len(links) >= maxBodies {
			return nil, fmt.Errorf("more than %d links", maxBodies)
		}
		b := &Body{Name: name, Parent: -1, Pose: Pose{Quat: identity}, node: n}
		links[name] = b
		r.Bodies = append(r.Bodies, b)
		where := "body " + name
		r.skip(n, where, "inertial", "visual", "collision")
		if in := n.child("inertial"); in != nil {
			r.urdfInertial(b, in, where)
		}
		for _, v := range n.Children {
			if v.Name != "visual" && v.Name != "collision" {
				continue
			}
			r.skip(v, where, "origin", "geometry", "material", "verbose", "contact_coefficients")
			g := r.urdfGeom(read, v, where)
			if g == nil {
				continue
			}
			g.Pose, g.Role, g.Name, g.node = r.origin(v, where), v.Name, v.attr("name"), v
			if m := v.child("material"); m != nil {
				if c := m.child("color"); c != nil {
					if rgba, ok := r.attrNums(c, where, "rgba", 4, nil); ok {
						g.RGBA = rgba
					}
				} else if rgba := colors[m.attr("name")]; rgba != nil {
					g.RGBA = rgba
				}
				if m.child("texture") != nil {
					r.note(Note, m, where, "", "textures are not drawn")
				}
			}
			b.Geoms = append(b.Geoms, g)
		}
	}
	parent := map[string]string{}
	joints := map[string]bool{}
	broken := false // a joint was left out, so links may hang loose
	for _, n := range root.all("joint") {
		name := n.attr("name")
		if err := nameOK("joint", name, n); err != nil {
			return nil, err
		}
		where := "joint " + name
		from, to := n.child("parent").attr("link"), n.child("child").attr("link")
		p, hangs := parent[to]
		why, fix := "", ""
		switch {
		case joints[name]:
			why, fix = fmt.Sprintf("two joints are called %q", name), "give every joint its own name"
		case links[from] == nil || links[to] == nil:
			why = fmt.Sprintf("connects %q to %q, and both must be links of this file", clip(from, 60), clip(to, 60))
		case from == to:
			why = "connects a link to itself"
		case hangs:
			why = fmt.Sprintf("its child %q already hangs on %q, and URDF cannot describe closed loops", to, p)
		case to == worldLink:
			why, fix = "moves the link called world, which by convention is the world itself", "swap parent and child"
		}
		if why != "" {
			r.note(Error, n, where, fix, "%s; this joint was left out", why)
			broken = true
			continue
		}
		joints[name] = true
		parent[to] = from
		b := links[to]
		b.Pose = r.origin(n, where)
		if j := r.urdfJoint(n, name, where); j != nil {
			b.Joints = []*Joint{j}
		}
	}
	for _, n := range root.Children {
		switch n.Name {
		case "link", "joint", "material":
		case "gazebo":
			r.gazebo(n)
		case "transmission":
			r.note(Warning, n, "transmission "+n.attr("name"), "give the gear ratio in the experiment's actuator", "a ros_control transmission is not applied")
		case "mujoco":
			r.note(Warning, n, r.File, "set simulation options in the experiment", "the <mujoco> extension of this URDF is not applied")
		default:
			r.note(Warning, n, r.File, "", "<%s> is not supported and was not used", n.Name)
		}
	}
	if err := r.tree(parent); err != nil {
		return nil, err
	}
	var roots []string
	for _, b := range r.Bodies {
		if b.Parent < 0 {
			roots = append(roots, b.Name)
		}
		if b.Name == worldLink && b.Parent < 0 {
			b.Welded = true
			r.note(Note, b.node, "body "+b.Name, "", "a root link called world is the world itself, so what hangs on it is fixed there")
		}
	}
	if len(roots) > 1 && !broken {
		r.note(Error, root, "model", "connect them with joints", "a URDF has one root link, this one has %d: %s", len(roots), clip(strings.Join(roots, ", "), 200))
	}
	return r, nil
}

func nameOK(kind, name string, n *node) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("line %d: a %s has no name", n.Line, kind)
	}
	if name == "world" && kind != "link" || len(name) > 200 {
		return fmt.Errorf("line %d: the %s name %q cannot be used", n.Line, kind, clip(name, 60))
	}
	return nil
}

func (r *Robot) urdfInertial(b *Body, n *node, where string) {
	o := r.origin(n, where)
	b.COM = o.Pos
	if m := n.child("mass"); m != nil {
		b.Mass = r.scalar(m, where, "value")
		b.massless = b.Mass != nil && *b.Mass == 0
	}
	if b.Mass != nil { // checkInertials reports a missing one
		b.Info.MassSource = "declared in " + r.File
	}
	i := n.child("inertia")
	if i == nil {
		return
	}
	var v [6]float64
	var missing []string
	for k, name := range []string{"ixx", "iyy", "izz", "ixy", "ixz", "iyz"} {
		x := r.scalar(i, where, name)
		if x == nil {
			missing = append(missing, name)
			continue
		}
		v[k] = *x
	}
	if slices.ContainsFunc(missing, func(s string) bool { return s[1] == s[2] }) {
		r.lacks(Error, i, where, "give all of ixx, iyy and izz", "its inertia lacks %s", strings.Join(missing, ", "))
		return
	}
	if len(missing) > 0 {
		r.note(Warning, i, where, "", "its inertia lacks %s, read as 0", strings.Join(missing, ", "))
	}
	m := turn(o.Quat, Mat{{v[0], v[3], v[4]}, {v[3], v[1], v[5]}, {v[4], v[5], v[2]}})
	if o.Quat == identity { // keep the declared digits
		m = Mat{{v[0], v[3], v[4]}, {v[3], v[1], v[5]}, {v[4], v[5], v[2]}}
	}
	b.Inertia = &m
}

func (r *Robot) urdfGeom(read Reader, v *node, where string) *Geom {
	gn := v.child("geometry")
	if gn == nil || len(gn.Children) == 0 {
		r.note(Error, v, where, "", "a <%s> has no geometry", v.Name)
		return nil
	}
	s := gn.Children[0]
	g := &Geom{Scale: Vec{1, 1, 1}}
	size := func(name string, count int) ([]float64, bool) {
		x, ok := r.attrNums(s, where, name, count, nil)
		if !ok {
			r.note(Error, s, where, "", "a %s needs a valid %s", s.Name, name)
			return nil, false
		}
		for _, d := range x {
			if !(d > 0) {
				r.note(Error, s, where, "", "the %s of a %s must be greater than zero", name, s.Name)
				return nil, false
			}
		}
		return x, true
	}
	switch s.Name {
	case "box":
		x, ok := size("size", 3)
		if !ok {
			return nil
		}
		g.Type, g.Size = "box", []float64{x[0] / 2, x[1] / 2, x[2] / 2}
	case "sphere":
		x, ok := size("radius", 1)
		if !ok {
			return nil
		}
		g.Type, g.Size = "sphere", x
	case "cylinder", "capsule":
		x, ok := size("radius", 1)
		h, ok2 := size("length", 1)
		if !ok || !ok2 {
			return nil
		}
		g.Type, g.Size = s.Name, []float64{x[0], h[0] / 2}
	case "mesh":
		if x, ok := r.attrNums(s, where, "scale", 3, []float64{1, 1, 1}); ok {
			g.Scale = Vec{x[0], x[1], x[2]}
		}
		name := s.attr("filename")
		if !r.loadMesh(read, g, s, v.Name, where, name) {
			return nil
		}
	default:
		sev := Error
		if v.Name == "visual" {
			sev = Warning
		}
		r.note(sev, s, where, "", "the shape <%s> is not supported", s.Name)
		return nil
	}
	return g
}

// loadMesh resolves and reads the mesh of a URDF or SDF shape. A mesh that
// can only be drawn may be missing from the picture; one that collides may
// not. It returns false when the shape has to be left out.
func (r *Robot) loadMesh(read Reader, g *Geom, n *node, role, where, name string) bool {
	g.Type = "mesh"
	if name == "" {
		r.note(Error, n, where, "", "a mesh has no file name")
		return false
	}
	if g.Scale[0] == 0 || g.Scale[1] == 0 || g.Scale[2] == 0 {
		r.note(Error, n, where, "", "the scale of the mesh %s has a zero", clip(name, 120))
		return false
	}
	file, err := r.lookup(read, name)
	if err != nil {
		r.note(Error, n, where, "copy the file into the project next to the model", "%s mesh: %v", role, err)
		return false
	}
	r.link(file)
	g.File = file
	m, err := r.mesh(read, file)
	if err != nil {
		sev, fix := Error, "collisions need a closed STL or OBJ, or a box, sphere, cylinder or capsule"
		if role == "visual" {
			sev, fix = Warning, "it is only drawn, so the simulation runs without it; export it as STL or OBJ to see it"
			if errors.Is(err, errUnreadable) {
				sev, fix = Error, "copy the file into the project next to the model"
			}
		}
		if err != errSeen { // once for each file
			r.note(sev, n, where, fix, "%v", err)
		}
		return false
	}
	g.Mesh = m
	if !m.Text && strings.HasSuffix(strings.ToLower(file), ".stl") && len(m.Tris) > muJoCoFaces {
		r.note(Error, n, where, "simplify the mesh", "%s has %d triangles; MuJoCo reads at most %d", file, len(m.Tris), muJoCoFaces)
		return false
	}
	if role == "collision" && m.Flat {
		r.note(Error, n, where, "use a thin box", "the collision mesh %s is flat", file)
		return false
	}
	if far := m.reach(g.Scale); far > 50 {
		r.note(Warning, n, where, "STL has no units; for a file in millimetres use scale=\"0.001 0.001 0.001\"", "the mesh %s reaches %.4g m from its origin", file, far)
	}
	return true
}

func readable(read Reader, file string) bool {
	_, err := read(file)
	return err == nil
}

// lookup is find, once for each name.
func (r *Robot) lookup(read Reader, name string) (string, error) {
	if f, ok := r.found[name]; ok {
		return f, nil
	}
	f, err := r.find(read, name)
	if err == nil {
		if r.found == nil {
			r.found = map[string]string{}
		}
		r.found[name] = f
	}
	return f, err
}

// find turns a mesh reference into a project path. package:// and model://
// names are looked up where such folders usually sit in a project.
func (r *Robot) find(read Reader, name string) (string, error) {
	dir := path.Dir(r.File)
	for _, scheme := range []string{"package://", "model://"} {
		rest, ok := strings.CutPrefix(name, scheme)
		if !ok {
			continue
		}
		_, inner, ok := strings.Cut(rest, "/")
		if !ok {
			return "", fmt.Errorf("%q names no file", clip(name, 120))
		}
		var tried []string
		for d := dir; ; d = path.Dir(d) {
			for _, c := range []string{rest, inner} {
				p, err := within(d, c)
				if err != nil {
					return "", err
				}
				if slices.Contains(tried, p) {
					continue
				}
				tried = append(tried, p)
				if readable(read, p) {
					return p, nil
				}
			}
			if d == "." {
				break
			}
		}
		return "", fmt.Errorf("%q was not found in the project (looked for %s)", clip(name, 120), strings.Join(tried[:min(len(tried), 4)], ", "))
	}
	name = strings.TrimPrefix(name, "file://")
	return within(dir, name)
}

func (r *Robot) urdfJoint(n *node, name, where string) *Joint {
	r.skip(n, where, "origin", "parent", "child", "axis", "limit", "dynamics", "mimic", "calibration", "safety_controller")
	typ := n.attr("type")
	j := &Joint{Name: name, node: n, Axis: Vec{1, 0, 0}}
	switch typ {
	case "fixed":
		return nil
	case "revolute", "continuous":
		j.Type = "hinge"
	case "prismatic":
		j.Type = "slide"
	default:
		r.note(Error, n, where, "model it as several joints with small links between them", "the joint type %q is not supported (revolute, continuous, prismatic, fixed)", clip(typ, 40))
		return nil
	}
	if a := n.child("axis"); a != nil {
		if v, ok := r.attrNums(a, where, "xyz", 3, []float64{1, 0, 0}); ok {
			r.axis(j, n, where, Vec{v[0], v[1], v[2]})
		}
	} else {
		r.note(Warning, n, where, "write the axis", "has no <axis>; URDF then means x")
	}
	l := n.child("limit")
	if l != nil {
		lo, hi := r.scalar(l, where, "lower"), r.scalar(l, where, "upper")
		j.Effort, j.Velocity = r.scalar(l, where, "effort"), r.scalar(l, where, "velocity")
		if typ != "continuous" {
			if lo == nil && hi == nil {
				r.note(Error, l, where, "give lower and upper, or use a continuous joint", "its <limit> has no lower and upper; URDF would read both as 0")
			} else {
				var v [2]float64
				for k, x := range []*float64{lo, hi} {
					if x != nil {
						v[k] = *x
						continue
					}
					r.note(Warning, l, where, "write it", "its <limit> has no %s, which URDF reads as 0", []string{"lower", "upper"}[k])
				}
				r.limits(j, l, where, v)
			}
		}
	} else if typ != "continuous" {
		r.lacks(Error, n, where, "add <limit lower upper effort velocity>, or use a continuous joint", "a %s joint needs limits", typ)
	}
	if d := n.child("dynamics"); d != nil {
		j.Damping, j.Friction = r.scalar(d, where, "damping"), r.scalar(d, where, "friction")
		r.positive(j, d, where)
	}
	if m := n.child("mimic"); m != nil {
		k := &Mimic{Joint: m.attr("joint"), Multiplier: 1}
		if v := r.scalar(m, where, "multiplier"); v != nil {
			k.Multiplier = *v
		}
		if v := r.scalar(m, where, "offset"); v != nil {
			k.Offset = *v
		}
		j.Mimic = k
	}
	if n.child("safety_controller") != nil {
		r.note(Note, n, where, "", "its safety_controller is not applied")
	}
	return j
}

func (r *Robot) axis(j *Joint, n *node, where string, a Vec) {
	u, ok := unit(a)
	if !ok {
		r.note(Error, n, where, "", "its axis has no direction")
		return
	}
	j.Axis = u
}

func (r *Robot) limits(j *Joint, n *node, where string, v [2]float64) {
	if !(v[0] < v[1]) {
		r.note(Error, n, where, "", "its lower limit %s is not below its upper limit %s", num(v[0]), num(v[1]))
		return
	}
	j.Range = &v
}

func (r *Robot) positive(j *Joint, n *node, where string) {
	for i, v := range []*float64{j.Damping, j.Friction} {
		if v != nil && *v < 0 {
			r.note(Error, n, where, "", "its %s is negative", []string{"damping", "friction"}[i])
		}
	}
}

// gazebo lists what a <gazebo> extension holds. None of it is applied, and
// its plugins are code that is never run.
func (r *Robot) gazebo(n *node) {
	where := "gazebo"
	if ref := n.attr("reference"); ref != "" {
		where += " " + ref
	}
	for _, c := range n.Children {
		r.extension(c, where)
	}
}

func (r *Robot) extension(c *node, where string) {
	switch c.Name {
	case "plugin":
		r.note(Warning, c, where, "describe its sensor, actuator or controller in the experiment", "the plugin %q (%s) is code and is never run", clip(c.attr("name"), 60), clip(c.attr("filename"), 80))
	case "sensor":
		r.note(Warning, c, where, "describe it under \"sensors\" in the experiment", "the sensor %q of type %q is not imported", clip(c.attr("name"), 60), clip(c.attr("type"), 40))
		for _, p := range c.all("plugin") {
			r.extension(p, where)
		}
	case "mu1", "mu2":
		r.note(Warning, c, where, "declare the friction in the experiment", "the friction %s = %s is not applied", c.Name, clip(c.Text, 20))
	default:
		r.note(Note, c, where, "", "the extension <%s> is not applied", c.Name)
	}
}

// checkJoints flags missing joint properties. It runs after the experiment
// has filled in what it declares.
func (r *Robot) checkJoints() {
	lead := map[string]*Joint{}
	for _, j := range r.Movable() {
		lead[j.Name] = j
	}
	for _, j := range r.Movable() {
		where := "joint " + j.Name
		at := func(sev, fix, format string, a ...any) { r.note(sev, j.node, where, fix, format, a...) }
		lacks := func(fix, format string, a ...any) { r.lacks(Warning, j.node, where, fix, format, a...) }
		unit := map[string][2]string{"hinge": {"N*m", "rad/s"}, "slide": {"N", "m/s"}}[j.Type]
		if r.Format != "mjcf" {
			if j.Effort == nil || *j.Effort <= 0 {
				lacks("give <limit effort> in "+unit[0], "has no effort limit")
			}
			if j.Velocity == nil || *j.Velocity <= 0 {
				lacks("give <limit velocity> in "+unit[1], "has no velocity limit")
			}
		}
		if j.Range == nil {
			at(Note, "", "has no position limits")
		}
		if j.Damping == nil {
			lacks("give it in the model, as the actuator's viscous_friction, or under \"assume\"", "has no damping; the simulation uses 0")
		}
		if j.Friction == nil {
			lacks("give it in the model, as the actuator's coulomb_friction, or under \"assume\"", "has no friction; the simulation uses 0")
		}
		if j.Mimic != nil {
			if l := lead[j.Mimic.Joint]; l == nil {
				at(Error, "", "follows the joint %q, which is not a movable joint of the model", clip(j.Mimic.Joint, 60))
			} else {
				for n := 0; l != nil && l.Mimic != nil; n++ {
					if l == j || n > len(lead) {
						at(Error, "let one of them move freely", "follows itself, through %q", clip(j.Mimic.Joint, 60))
						break
					}
					l = lead[l.Mimic.Joint]
				}
			}
		}
		if j.Range == nil || j.Type != "hinge" {
			continue
		}
		far := max(math.Abs(j.Range[0]), math.Abs(j.Range[1]))
		if far > 20*math.Pi {
			at(Warning, "limits are in rad", "its limits reach %.4g rad; they look like degrees", far)
		}
		if r.mjcf != nil && !r.mjcf.radian && far < 2*math.Pi*math.Pi/180 {
			at(Warning, `write the limits in degrees, or add <compiler angle="radian"/>`, "its limits reach only %.3g degrees; they look like rad, but MJCF reads degrees unless the compiler setting angle says otherwise", far*180/math.Pi)
		}
	}
}
