package model

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// maxFrameDepth bounds a chain of frames that are defined by one another.
const maxFrameDepth = 1000

// sdfUnlimited is where SDF writers put a limit that means none.
const sdfUnlimited = 1e15

// sdfFrames resolves the named frames of an SDF model.
type sdfFrames struct {
	r     *Robot
	of    map[string]sdfFrame
	done  map[string]Pose
	depth int
}

type sdfFrame struct {
	node *node  // holds <pose>
	base string // frame that the pose is relative to when it does not say
	name string
}

func parseSDF(read Reader, file string, root *node) (*Robot, error) {
	// 1.10 comes after 1.9, so a version is two whole numbers.
	major, minor, _ := strings.Cut(strings.TrimSpace(root.attr("version")), ".")
	a, err := strconv.Atoi(major)
	b, err2 := strconv.Atoi(minor)
	if err != nil || err2 != nil {
		return nil, errors.New("the <sdf> element has no version such as 1.9")
	}
	if a != 1 || b < 5 || b > 12 {
		return nil, fmt.Errorf("SDF %s is not supported (1.5 to 1.12); older files can be converted with: gz sdf -p file.sdf", clip(root.attr("version"), 20))
	}
	models := root.all("model")
	for _, w := range root.all("world") {
		models = append(models, w.all("model")...)
	}
	r := &Robot{Format: "sdf", File: file}
	if len(models) != 1 {
		return nil, fmt.Errorf("the file holds %d models; keep one robot per file and describe the rest of the world in the experiment", len(models))
	}
	for _, w := range root.all("world") {
		for _, c := range w.Children {
			if c.Name != "model" {
				r.extension(c, "world")
			}
		}
	}
	mn := models[0]
	r.Name = mn.attr("name")
	static := mn.child("static") != nil && truth(mn.child("static").Text)
	if c := mn.child("self_collide"); c != nil {
		v := truth(c.Text)
		r.SelfCollide = &v
	} else {
		no := false
		r.SelfCollide = &no // the default that SDF documents
	}
	frames := &sdfFrames{r: r, of: map[string]sdfFrame{}, done: map[string]Pose{}}
	frames.done["__model__"] = Pose{Quat: identity}
	frames.done[""] = Pose{Quat: identity}
	links := map[string]*Body{}
	left := map[*node]bool{} // left out, with an error
	for _, n := range mn.Children {
		name := n.attr("name")
		switch n.Name {
		case "link", "joint", "frame":
			if err := nameOK(n.Name, name, n); err != nil {
				return nil, err
			}
			if _, dup := frames.of[name]; dup {
				r.note(Error, n, n.Name+" "+name, "links, joints and frames of a model share one set of names", "the name %q is used twice; this <%s> was left out", clip(name, 60), n.Name)
				left[n] = true
				continue
			}
			if name == "world" || strings.HasPrefix(name, "__") {
				return nil, fmt.Errorf("line %d: the name %q is reserved", n.Line, clip(name, 60))
			}
			f := sdfFrame{node: n, name: name}
			switch n.Name {
			case "joint":
				f.base = text(n, "child")
			case "frame":
				f.base = n.attr("attached_to")
			}
			frames.of[name] = f
		case "static", "self_collide":
		case "pose":
			r.note(Note, n, "model", "place the robot with model.pos and model.rpy in the experiment", "the pose of the model in its world is not used")
		case "include", "model":
			r.note(Error, n, "model", "merge the models into one file", "a nested <%s> is not supported", n.Name)
		default:
			r.extension(n, "model")
		}
	}
	for _, n := range mn.all("link") {
		if left[n] {
			continue
		}
		if len(r.Bodies) >= maxBodies {
			return nil, fmt.Errorf("more than %d links", maxBodies)
		}
		b := &Body{Name: n.attr("name"), Parent: -1, node: n}
		links[b.Name] = b
		r.Bodies = append(r.Bodies, b)
		r.sdfLink(read, b, n)
	}
	parent := map[string]string{}
	byChild := map[string]*node{} // the joint above each link
	for _, n := range mn.all("joint") {
		if left[n] {
			continue
		}
		name, from, to := n.attr("name"), text(n, "parent"), text(n, "child")
		why, fix := "", ""
		switch old := byChild[to]; {
		case to == "world":
			why, fix = "has the world as its child", "swap parent and child"
		case links[to] == nil || from != "world" && links[from] == nil:
			why = fmt.Sprintf("connects %q to %q, and both must be links of this model, or the parent the world", clip(from, 60), clip(to, 60))
		case from == to:
			why = "connects a link to itself"
		case old != nil:
			why = fmt.Sprintf("its child %q already hangs on the joint %q, and closed loops are not supported", to, old.attr("name"))
		}
		if why != "" {
			r.note(Error, n, "joint "+name, fix, "%s; this joint was left out", why)
			if _, ok := frames.of[to]; !ok { // its frame hangs on nothing
				delete(frames.of, name)
			}
			continue
		}
		byChild[to] = n
		if from != "world" {
			parent[to] = from
		}
	}
	poses := map[string]Pose{}
	for _, name := range slices.Sorted(maps.Keys(frames.of)) {
		p, err := frames.pose(name)
		if err != nil {
			return nil, err
		}
		poses[name] = p
	}
	for _, b := range r.Bodies {
		b.Pose = poses[b.Name]
		if p := parent[b.Name]; p != "" {
			b.Pose = poses[p].Inv().Mul(b.Pose)
		}
		if h, ok := byChild[b.Name]; ok {
			j := r.sdfJoint(h, frames, poses, b.Name)
			if j != nil {
				b.Joints = []*Joint{j}
			} else if text(h, "parent") == "world" {
				b.Welded = true
			}
		}
		b.Welded = b.Welded || static
	}
	if err := r.tree(parent); err != nil {
		return nil, err
	}
	if static && len(r.Movable()) > 0 {
		r.note(Error, mn, "model", "remove <static>", "the model is static but has movable joints")
	}
	return r, nil
}

func truth(s string) bool { s = strings.ToLower(strings.TrimSpace(s)); return s == "true" || s == "1" }

func text(n *node, name string) string {
	if c := n.child(name); c != nil {
		return strings.TrimSpace(c.Text)
	}
	return ""
}

// pose returns a frame's pose in the model.
func (f *sdfFrames) pose(name string) (Pose, error) {
	if p, ok := f.done[name]; ok {
		return p, nil
	}
	x, ok := f.of[name]
	if !ok {
		return Pose{}, fmt.Errorf("there is no frame %q", clip(name, 60))
	}
	if f.depth++; f.depth > maxFrameDepth {
		return Pose{}, fmt.Errorf("the frame %q is defined relative to itself, or through more than %d others", clip(name, 60), maxFrameDepth)
	}
	defer func() { f.depth-- }()
	base := x.base
	pn := x.node.child("pose")
	if v, ok := pn.get("relative_to"); ok && v != "" {
		base = v
	}
	p, err := f.pose(base)
	if err != nil {
		return Pose{}, fmt.Errorf("line %d: %q: %w", x.node.Line, name, err)
	}
	p = p.Mul(f.r.sdfPose(pn, x.node.Name+" "+name))
	f.done[name] = p
	return p, nil
}

func (r *Robot) sdfPose(n *node, where string) Pose {
	p := Pose{Quat: identity}
	if n == nil || strings.TrimSpace(n.Text) == "" {
		return p
	}
	if v := n.attr("frame"); v != "" {
		r.note(Error, n, where, "save the model as SDF 1.7 or newer (gz sdf -p), which writes relative_to", "a pose with the old attribute frame=%q is not supported", clip(v, 60))
	}
	quat := n.attr("rotation_format") == "quat_xyzw"
	count := 6
	if quat {
		count = 7
	}
	v, ok := r.numbers(n, where, "<pose>", n.Text, true, count, nil)
	if !ok {
		return p
	}
	p.Pos = Vec{v[0], v[1], v[2]}
	if quat {
		q, ok := qnorm(Quat{v[6], v[3], v[4], v[5]})
		if !ok {
			r.note(Error, n, where, "", "its rotation has no direction")
		}
		p.Quat = q
		return p
	}
	f := 1.0
	if truth(n.attr("degrees")) {
		f = math.Pi / 180
	} else {
		r.turns(n, where, "<pose>", n.Text)
	}
	p.Quat = fromRPY(v[3]*f, v[4]*f, v[5]*f)
	return p
}

// local reads the pose of something inside a link. A frame of its own would
// need the whole graph, which is not supported there.
func (r *Robot) local(n *node, where string, link string) Pose {
	pn := n.child("pose")
	if v := pn.attr("relative_to"); v != "" && v != link {
		r.note(Error, pn, where, "give the pose in the frame of its link", "a pose relative to %q is not supported here", clip(v, 60))
	}
	return r.sdfPose(pn, where)
}

// value reads the number in a child element, nil when absent or bad.
func (r *Robot) value(n *node, where, name string) *float64 {
	c := n.child(name)
	if c == nil {
		return nil
	}
	v, ok := r.numbers(c, where, "<"+name+">", c.Text, true, 1, nil)
	if !ok {
		return nil
	}
	return &v[0]
}

func (r *Robot) sdfLink(read Reader, b *Body, n *node) {
	where := "body " + b.Name
	for _, c := range n.Children {
		switch c.Name {
		case "pose", "inertial", "visual", "collision":
		case "gravity":
			b.NoGravity = !truth(c.Text)
			if b.NoGravity {
				r.note(Warning, c, where, "", "gravity is switched off for this link")
			}
		case "self_collide", "must_be_base_link", "kinematic", "enable_wind":
			r.note(Note, c, where, "", "<%s> is not applied", c.Name)
		default:
			r.extension(c, where)
		}
	}
	for _, v := range n.Children {
		if v.Name != "visual" && v.Name != "collision" {
			continue
		}
		g := r.sdfGeom(read, v, where)
		if g == nil {
			continue
		}
		g.Pose, g.Role = r.local(v, where, b.Name), v.Name
		if g.Type == "plane" {
			if z := g.normal; z != nil {
				g.Pose.Quat = qmul(g.Pose.Quat, fromZ(*z))
			}
		}
		if m := v.child("material"); m != nil {
			if c := m.child("diffuse"); c != nil {
				if f, err := parseFloats(c.Text); err == nil && len(f) >= 3 {
					g.RGBA = append(f[:3:3], 1)
					if len(f) > 3 {
						g.RGBA[3] = f[3]
					}
				}
			}
		}
		if s := v.child("surface"); s != nil {
			r.surface(s, g, where)
		}
		b.Geoms = append(b.Geoms, g)
	}
	if in := n.child("inertial"); in != nil {
		r.sdfInertial(b, in, n, where)
	}
}

func (r *Robot) surface(s *node, g *Geom, where string) {
	if s.child("bounce") != nil {
		r.note(Warning, s, where, "", "the bounce of a surface is not applied")
	}
	f := s.child("friction")
	for _, engine := range []string{"ode", "bullet", "dart"} {
		e := f.child(engine)
		if e == nil {
			continue
		}
		name := "mu"
		if engine == "bullet" {
			name = "friction"
		}
		if v := r.value(e, where, name); v != nil && g.Friction == nil {
			if *v < 0 {
				r.note(Error, e, where, "", "a friction coefficient is negative")
			} else {
				g.Friction = v
			}
		}
		if v := r.value(e, where, "mu2"); v != nil && g.Friction != nil && *v != *g.Friction {
			r.note(Warning, e, where, "", "friction that depends on the direction (mu2) is not applied; mu is used")
		}
	}
	if f.child("torsional") != nil {
		r.note(Warning, f, where, "", "torsional friction is not applied")
	}
}

func (r *Robot) sdfInertial(b *Body, n, link *node, where string) {
	p := r.local(n, where, b.Name)
	b.COM = p.Pos
	auto := truth(n.attr("auto"))
	b.Mass = r.value(n, where, "mass")
	if auto {
		r.autoInertial(b, n, link, where)
		return
	}
	if b.Mass == nil {
		r.lacks(Error, n, where, "add <mass> in kg", "its <inertial> has no mass; SDF would read 1 kg")
		return
	}
	b.massless = *b.Mass == 0
	b.Info.MassSource = "declared in " + r.File
	i := n.child("inertia")
	if i == nil {
		return // reported as missing; SDF would read 1 kg*m^2 on each axis
	}
	var v [6]float64
	var missing []string
	for k, name := range []string{"ixx", "iyy", "izz", "ixy", "ixz", "iyz"} {
		if x := r.value(i, where, name); x != nil {
			v[k] = *x
		} else if k < 3 {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		r.lacks(Error, i, where, "give all of ixx, iyy and izz", "its inertia lacks %s; SDF would read 1 kg*m^2", strings.Join(missing, ", "))
		return
	}
	m := Mat{{v[0], v[3], v[4]}, {v[3], v[1], v[5]}, {v[4], v[5], v[2]}}
	if p.Quat != identity {
		m = turn(p.Quat, m)
	}
	b.Inertia = &m
}

// autoInertial is <inertial auto="true">: the inertia follows from declared
// densities. SDF's default density of 1000 kg/m^3 is not used silently.
func (r *Robot) autoInertial(b *Body, n, link *node, where string) {
	total := b.Mass
	b.Mass = nil
	general := r.value(n, where, "density")
	var parts []solid
	k := 0
	for _, g := range b.Geoms {
		if g.Role != "collision" {
			continue
		}
		var c *node
		for ; k < len(link.Children); k++ {
			if x := link.Children[k]; x == g.node {
				c = x
				break
			}
		}
		d := r.value(c, where, "density")
		if d == nil {
			d = general
		}
		if d == nil {
			if total == nil {
				r.lacks(Error, n, where, "add <density>, or use a <mass> and <inertia>", "its mass would come from SDF's default density of 1000 kg/m^3")
				return
			}
			one := 1.0
			d = &one
		}
		s, err := g.solid()
		if err != nil || !(*d > 0) {
			r.note(Error, n, where, "", "its automatic inertia cannot be worked out from its collision shapes")
			return
		}
		parts = append(parts, s.scaled(*d).placed(g.Pose))
	}
	s := merge(parts)
	if len(parts) == 0 || !(s.mass > 0) {
		r.note(Error, n, where, "", "its automatic inertia needs collision shapes with a volume")
		return
	}
	if total != nil {
		s = solid{s.mass, s.com, s.inertia}.scaled(*total / s.mass)
	}
	b.Mass, b.COM, b.Inertia = &s.mass, s.com, &s.inertia
	b.Info.MassSource = "the densities of its collision shapes in " + r.File
}

func (r *Robot) sdfGeom(read Reader, v *node, where string) *Geom {
	gn := v.child("geometry")
	if gn == nil || len(gn.Children) == 0 {
		r.note(Error, v, where, "", "a <%s> has no geometry", v.Name)
		return nil
	}
	s := gn.Children[0]
	g := &Geom{Scale: Vec{1, 1, 1}, node: v}
	size := func(name string, count int) []float64 {
		c := s.child(name)
		if c == nil {
			r.note(Error, s, where, "", "a %s has no %s", s.Name, name)
			return nil
		}
		x, ok := r.numbers(c, where, "<"+name+">", c.Text, true, count, nil)
		if !ok {
			return nil
		}
		for _, d := range x {
			if !(d > 0) {
				r.note(Error, c, where, "", "the %s of a %s must be greater than zero", name, s.Name)
				return nil
			}
		}
		return x
	}
	switch s.Name {
	case "box":
		x := size("size", 3)
		if x == nil {
			return nil
		}
		g.Type, g.Size = "box", []float64{x[0] / 2, x[1] / 2, x[2] / 2}
	case "sphere":
		if g.Type, g.Size = "sphere", size("radius", 1); g.Size == nil {
			return nil
		}
	case "cylinder", "capsule":
		x, h := size("radius", 1), size("length", 1)
		if x == nil || h == nil {
			return nil
		}
		g.Type, g.Size = s.Name, []float64{x[0], h[0] / 2}
	case "ellipsoid":
		if g.Type, g.Size = "ellipsoid", size("radii", 3); g.Size == nil {
			return nil
		}
	case "plane":
		g.Type, g.Size = "plane", []float64{0, 0}
		if v.Name == "collision" {
			r.note(Warning, s, where, "use world.ground in the experiment", "a plane is infinite in a collision")
		}
		if c := s.child("normal"); c != nil {
			if x, ok := r.numbers(c, where, "<normal>", c.Text, true, 3, nil); ok {
				if z, ok := unit(Vec{x[0], x[1], x[2]}); ok {
					g.normal = &z
				}
			}
		}
	case "mesh":
		if c := s.child("scale"); c != nil {
			if x, ok := r.numbers(c, where, "<scale>", c.Text, true, 3, nil); ok {
				g.Scale = Vec{x[0], x[1], x[2]}
			}
		}
		if s.child("submesh") != nil {
			r.note(Warning, s, where, "export the part as its own file", "a submesh is not picked out; the whole mesh is used")
		}
		if !r.loadMesh(read, g, s, v.Name, where, text(s, "uri")) {
			return nil
		}
	default:
		sev := Error
		if v.Name == "visual" {
			sev = Warning
		}
		r.note(sev, s, where, "", "the shape <%s> is not supported", clip(s.Name, 40))
		return nil
	}
	return g
}

func (r *Robot) sdfJoint(n *node, frames *sdfFrames, poses map[string]Pose, child string) *Joint {
	name := n.attr("name")
	where := "joint " + name
	j := &Joint{Name: name, node: n, Axis: Vec{0, 0, 1}}
	for _, c := range n.Children {
		if !slices.Contains([]string{"parent", "child", "pose", "axis", "physics"}, c.Name) {
			r.extension(c, where)
		}
	}
	typ := n.attr("type")
	switch typ {
	case "fixed":
		return nil
	case "revolute", "continuous":
		j.Type = "hinge"
	case "prismatic":
		j.Type = "slide"
	case "ball":
		j.Type = "ball"
	default:
		r.note(Error, n, where, "model it as several joints with small links between them", "the joint type %q is not supported (revolute, continuous, prismatic, ball, fixed)", clip(typ, 40))
		return nil
	}
	local := poses[child].Inv().Mul(poses[name])
	j.Pos = local.Pos
	if j.Type == "ball" {
		return j
	}
	a := n.child("axis")
	if a == nil {
		r.lacks(Error, n, where, "add <axis><xyz>", "has no axis")
		return j
	}
	x := a.child("xyz")
	if x == nil {
		r.lacks(Error, a, where, "add <xyz>", "its axis has no direction; SDF would read z")
		return j
	}
	v, ok := r.numbers(x, where, "<xyz>", x.Text, true, 3, nil)
	if !ok {
		return j
	}
	in := local.Quat // the joint's own frame, unless the file says otherwise
	if f := x.attr("expressed_in"); f != "" {
		p, err := frames.pose(f)
		if err != nil {
			r.note(Error, x, where, "", "%v", err)
			return j
		}
		in = qmul(conj(poses[child].Quat), p.Quat)
	} else if truth(text(a, "use_parent_model_frame")) {
		in = conj(poses[child].Quat)
	}
	r.axis(j, x, where, rotate(in, Vec{v[0], v[1], v[2]}))
	if l := a.child("limit"); l != nil {
		lo, hi := r.value(l, where, "lower"), r.value(l, where, "upper")
		open := func(v *float64) bool { return v == nil || math.Abs(*v) >= sdfUnlimited }
		switch {
		case typ == "continuous" || open(lo) && open(hi):
		case open(lo) || open(hi):
			r.note(Error, l, where, "give both lower and upper", "is limited on one side only")
		default:
			r.limits(j, l, where, [2]float64{*lo, *hi})
		}
		for _, x := range []struct {
			name string
			dst  **float64
		}{{"effort", &j.Effort}, {"velocity", &j.Velocity}} {
			if v := r.value(l, where, x.name); v != nil && *v > 0 && *v < sdfUnlimited {
				*x.dst = v
			}
		}
	}
	for _, c := range a.Children {
		if !slices.Contains([]string{"xyz", "use_parent_model_frame", "limit", "dynamics", "mimic"}, c.Name) {
			r.extension(c, where)
		}
	}
	if m := a.child("mimic"); m != nil {
		k := &Mimic{Joint: m.attr("joint"), Multiplier: 1}
		if v := r.value(m, where, "multiplier"); v != nil {
			k.Multiplier = *v
		}
		if v := r.value(m, where, "offset"); v != nil {
			k.Offset = *v
		}
		if v := r.value(m, where, "reference"); v != nil { // q = multiplier (leader - reference) + offset
			k.Offset -= k.Multiplier * *v
		}
		j.Mimic = k
	}
	if d := a.child("dynamics"); d != nil {
		j.Damping, j.Friction = r.value(d, where, "damping"), r.value(d, where, "friction")
		r.positive(j, d, where)
		if v := r.value(d, where, "spring_stiffness"); v != nil {
			j.Stiffness = *v
		}
		if v := r.value(d, where, "spring_reference"); v != nil {
			j.SpringRef = *v
		}
	}
	return j
}
