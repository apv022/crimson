package model

import (
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
)

// mjcfModel keeps the user's own XML, with includes expanded and file paths
// made project-relative, next to what was understood of it.
type mjcfModel struct {
	r       *Robot
	root    *node
	dir     string
	radian  bool
	eulers  string
	auto    bool // autolimits
	inertia string
	groups  [2]float64
	// classes holds the resolved defaults: class, element, attribute.
	classes map[string]*mjcfClass
	meshes  map[string]*node
	rgba    map[string][]float64
	parts   map[*Body][]massPart
	names   map[string]bool
	assumed map[string]bool // bodies whose mass the experiment gives
	added   map[*node]string
	counter map[string]int // of generated names
}

// mjcfClass is one <default>. It starts from the values its parent had when
// it was defined; a lookup goes up the chain.
type mjcfClass struct {
	parent *mjcfClass
	attrs  map[string]map[string]string // element, attribute
}

func (c *mjcfClass) get(element, name string) (string, bool) {
	for ; c != nil; c = c.parent {
		if v, ok := c.attrs[element][name]; ok {
			return v, true
		}
	}
	return "", false
}

// massPart is what a geom adds to its body's mass.
type massPart struct {
	geom     *Geom
	node     *node
	mass     *float64
	density  *float64
	excluded bool
}

const (
	maxIncludes = 100
	maxDefaults = 100 // times that a default class is reopened
)

// unsupportedMJCF are elements that make bodies or run code, so leaving them
// to MuJoCo would hide them from every check.
var unsupportedMJCF = map[string]string{
	"plugin":     "plugins are compiled code and are never loaded",
	"composite":  "it generates bodies that cannot be checked",
	"flexcomp":   "it generates bodies that cannot be checked",
	"replicate":  "write the copies out",
	"attach":     "copy the other model's elements into this file, or include them",
	"deformable": "soft bodies are not supported",
}

func parseMJCF(read Reader, file string, root *node, count *int) (*Robot, error) {
	r := &Robot{Name: root.attr("model"), Format: "mjcf", File: file}
	m := &mjcfModel{r: r, root: root, dir: path.Dir(file), eulers: "xyz", auto: true, inertia: "auto", groups: [2]float64{0, 5},
		classes: map[string]*mjcfClass{}, counter: map[string]int{}, meshes: map[string]*node{}, rgba: map[string][]float64{},
		parts: map[*Body][]massPart{}, names: map[string]bool{"body world": true}, assumed: map[string]bool{}, added: map[*node]string{}}
	r.mjcf = m
	budget := maxXMLBytes
	if err := m.include(read, root, map[string]bool{file: true}, &budget, count); err != nil {
		return nil, err
	}
	root.walk(func(n *node) {
		if why, bad := unsupportedMJCF[n.Name]; bad {
			r.note(Error, n, "model", "remove it", "<%s> is not supported: %s", n.Name, why)
		}
		if n.Name == "model" && n != root {
			r.note(Error, n, "model", "copy the elements into this file, or include them", "<model> assets are not supported")
		}
	})
	m.bounds()
	if err := m.compiler(); err != nil {
		return nil, err
	}
	m.defaults()
	m.assets(read)
	m.sections()
	for _, w := range root.all("worldbody") {
		if err := m.children(read, w, nil, -1, Pose{Quat: identity}, "main"); err != nil {
			return nil, err
		}
	}
	m.masses()
	return r, nil
}

// maxReserved is how many numbers a few words of a model may make MuJoCo set
// aside. A texture of 2048 by 2048 takes 12.6 million.
const maxReserved = 32e6

// bounds refuses what MuJoCo would take as it stands: sizes that fill the
// memory before anything runs, and numbers that are not numbers.
func (m *mjcfModel) bounds() {
	total := 0.0
	m.root.walk(func(n *node) {
		for _, a := range n.Attrs {
			if a.Name == "name" || a.Name == "class" || a.Name == "childclass" {
				continue
			}
			for _, w := range strings.Fields(a.Value) {
				if strings.EqualFold(strings.TrimLeft(w, "+-"), "nan") {
					m.r.note(Error, n, n.Name, "", "%s=%q is not a number", a.Name, clip(a.Value, 40))
					break
				}
			}
		}
		size := func(name string, other float64) float64 {
			v, err := parseFloats(n.attr(name))
			if err != nil || len(v) == 0 {
				return other
			}
			p := 1.0
			for _, x := range v {
				p *= math.Abs(x)
			}
			return p
		}
		need := 0.0
		switch n.Name {
		case "texture":
			if n.attr("builtin") != "" && n.attr("builtin") != "none" {
				need = size("width", 0) * max(size("height", 0), size("width", 0)) * size("nchannel", 3)
				if n.attr("type") != "2d" {
					need *= 6 // a cube's faces
				}
			}
		case "hfield":
			need = size("nrow", 0) * size("ncol", 0)
		case "numeric":
			need = size("size", 0)
		case "user":
			need = size("dim", 0)
		case "camera":
			need = size("resolution", 0)
		case "size":
			need = size("nuserdata", 0)
			for _, a := range n.Attrs {
				if strings.HasPrefix(a.Name, "nuser_") {
					need += size(a.Name, 0) * 1000
				}
			}
		}
		need *= max(1, size("nsample", 1)) // a history of readings
		before := total
		if total += need; total > maxReserved && !(before > maxReserved) {
			m.r.note(Error, n, n.Name, "make it smaller", "with this <%s> the model asks for %.3g numbers of memory; at most %.3g are allowed", n.Name, total, maxReserved)
		}
	})
}

// include replaces <include> by the content of the file it names. As in
// MuJoCo the path is relative to the main file, or else to the file that
// includes it, and a file is included once.
func (m *mjcfModel) include(read Reader, n *node, seen map[string]bool, budget, count *int) error {
	var out []*node
	for _, c := range n.Children {
		if c.Name != "include" {
			if err := m.include(read, c, seen, budget, count); err != nil {
				return err
			}
			out = append(out, c)
			continue
		}
		if len(c.Children) > 0 {
			return fmt.Errorf("line %d: an <include> must be empty", c.Line)
		}
		f, err := within(m.dir, c.attr("file"))
		if err == nil && path.Dir(c.File) != m.dir && !readable(read, f) {
			f, err = within(path.Dir(c.File), c.attr("file"))
		}
		if err != nil {
			return fmt.Errorf("line %d: include: %w", c.Line, err)
		}
		if seen[f] {
			return fmt.Errorf("line %d: %s is included twice, which MuJoCo refuses", c.Line, f)
		}
		if seen[f] = true; len(seen) > maxIncludes {
			return fmt.Errorf("more than %d included files", maxIncludes)
		}
		data, err := read(f)
		if err != nil {
			return fmt.Errorf("line %d: the included file %s cannot be read: %w", c.Line, f, err)
		}
		if *budget -= len(data); *budget < 0 {
			return fmt.Errorf("the included files are larger than %d MB together", maxXMLBytes>>20)
		}
		sub, err := parseXML(f, data, count)
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		if sub.Name != "mujocoinclude" && sub.Name != "mujoco" {
			return fmt.Errorf("%s: an included file starts with <mujocoinclude>, not <%s>", f, clip(sub.Name, 40))
		}
		m.r.link(f)
		if err := m.include(read, sub, seen, budget, count); err != nil {
			return err
		}
		out = append(out, sub.Children...)
	}
	n.Children = out
	return nil
}

// compiler reads the settings that change what the file means, and turns
// file names into project paths.
func (m *mjcfModel) compiler() error {
	r := m.r
	meshdir, texdir, strip := "", "", false
	for _, n := range m.root.all("compiler") {
		for _, a := range n.Attrs {
			switch a.Name {
			case "angle":
				m.radian = a.Value == "radian"
			case "eulerseq":
				if len(a.Value) != 3 || strings.Trim(a.Value, "xyzXYZ") != "" {
					return fmt.Errorf("line %d: eulerseq %q is not three of xyzXYZ", n.Line, clip(a.Value, 20))
				}
				m.eulers = a.Value
			case "autolimits":
				m.auto = a.Value != "false"
			case "coordinate":
				if a.Value != "local" {
					return fmt.Errorf("line %d: global coordinates are no longer supported by MuJoCo", n.Line)
				}
			case "inertiafromgeom":
				m.inertia = a.Value
			case "inertiagrouprange":
				if v, err := parseFloats(a.Value); err == nil && len(v) == 2 {
					m.groups = [2]float64{v[0], v[1]}
				}
			case "assetdir":
				meshdir, texdir = a.Value, a.Value
			case "strippath":
				strip = a.Value == "true"
			case "settotalmass", "boundmass", "boundinertia":
				if v, err := parseFloats(a.Value); err != nil || len(v) != 1 || v[0] > 0 {
					r.note(Error, n, "compiler", "remove it and give each body its real mass", "%s changes the masses of the model and of the objects in the world without saying so", a.Name)
				}
			case "balanceinertia":
				if a.Value == "true" {
					r.note(Warning, n, "compiler", "correct the inertias", "balanceinertia replaces impossible inertias by invented ones; they are errors here")
				}
			}
		}
		// assetdir comes first whatever the order of the attributes.
		if v, ok := n.get("meshdir"); ok {
			meshdir = v
		}
		if v, ok := n.get("texturedir"); ok {
			texdir = v
		}
		n.del("assetdir", "meshdir", "texturedir", "strippath", "fusestatic", "discardvisual", "balanceinertia")
	}
	var bad error
	m.root.walk(func(n *node) {
		for i, a := range n.Attrs {
			if !strings.HasPrefix(a.Name, "file") {
				continue
			}
			dir := meshdir
			if n.Name == "texture" {
				dir = texdir
			}
			name := a.Value
			if strip {
				name = path.Base(name)
			}
			if strings.HasPrefix(dir, "/") {
				bad = errors.Join(bad, fmt.Errorf("line %d: the asset folder %q is an absolute path; files must be inside the project", n.Line, clip(dir, 120)))
				continue
			}
			f, err := within(path.Join(m.dir, dir), name)
			if err != nil {
				bad = errors.Join(bad, fmt.Errorf("line %d: <%s %s>: %w", n.Line, n.Name, a.Name, err))
				continue
			}
			n.Attrs[i].Value = f
			r.link(f)
		}
	})
	return bad
}

// defaults reads the default classes. The outermost is called main.
func (m *mjcfModel) defaults() {
	reopened := 0
	var read func(n *node, parent *mjcfClass, top bool)
	read = func(n *node, parent *mjcfClass, top bool) {
		name := n.attr("class")
		if top {
			if name != "" && name != "main" {
				m.r.note(Error, n, "default", "put it inside <default>", "the outermost default class cannot be called %q; MuJoCo refuses the file", clip(name, 60))
			}
			name = "main"
		}
		if name == "" {
			m.r.note(Error, n, "default", "", "a nested default class has no name")
			return
		}
		if old := m.classes[name]; old != nil {
			if reopened++; reopened > maxDefaults {
				if reopened == maxDefaults+1 {
					m.r.note(Error, n, "default", "", "default classes are opened again more than %d times", maxDefaults)
				}
				return
			}
			parent = old
		}
		class := &mjcfClass{parent: parent, attrs: map[string]map[string]string{}}
		m.classes[name] = class
		for _, c := range n.Children {
			if c.Name == "default" {
				continue
			}
			if class.attrs[c.Name] == nil {
				class.attrs[c.Name] = map[string]string{}
			}
			for _, a := range c.Attrs {
				class.attrs[c.Name][a.Name] = a.Value
			}
		}
		for _, c := range n.all("default") {
			read(c, class, false)
		}
	}
	for _, n := range m.root.all("default") {
		read(n, nil, true)
	}
	if m.classes["main"] == nil {
		m.classes["main"] = &mjcfClass{}
	}
}

// get looks an attribute up on the element, then in its class.
func (m *mjcfModel) get(n *node, class, name string) (string, bool) {
	if v, ok := n.get(name); ok {
		return v, true
	}
	if c, ok := n.get("class"); ok {
		class = c
	}
	if m.classes[class] == nil {
		if m.added[n] == "" {
			m.added[n] = "class"
			m.r.note(Error, n, "default", "", "there is no default class %q", clip(class, 60))
		}
		return "", false
	}
	return m.classes[class].get(n.Name, name)
}

// floats reads up to max numbers, nil when absent.
func (m *mjcfModel) floats(n *node, class, where, name string, least, most int) []float64 {
	s, ok := m.get(n, class, name)
	if !ok {
		return nil
	}
	v, err := parseFloats(s)
	if err == nil && (len(v) < least || len(v) > most) {
		err = fmt.Errorf("expected %d to %d numbers, got %d", least, most, len(v))
	}
	if err != nil {
		m.r.note(Error, n, where, "", "<%s %s>: %v", n.Name, name, err)
		return nil
	}
	return v
}

func (m *mjcfModel) one(n *node, class, where, name string) *float64 {
	if v := m.floats(n, class, where, name, 1, 8); v != nil {
		return &v[0]
	}
	return nil
}

func (m *mjcfModel) angle(v float64) float64 {
	if m.radian {
		return v
	}
	return v * math.Pi / 180
}

// place reads pos and whichever way the orientation is written.
func (m *mjcfModel) place(n *node, class, where string) Pose {
	p := Pose{Quat: identity}
	if v := m.floats(n, class, where, "pos", 3, 3); v != nil {
		p.Pos = Vec{v[0], v[1], v[2]}
	}
	bad := func() { m.r.note(Error, n, where, "", "its orientation has no direction") }
	given := 0
	if v := m.floats(n, class, where, "quat", 4, 4); v != nil {
		given++
		q, ok := qnorm(Quat{v[0], v[1], v[2], v[3]})
		if !ok {
			bad()
		}
		p.Quat = q
	}
	if v := m.floats(n, class, where, "axisangle", 4, 4); v != nil {
		given++
		a, ok := unit(Vec{v[0], v[1], v[2]})
		if !ok {
			bad()
		} else {
			p.Quat = axisAngle(a, m.angle(v[3]))
		}
	}
	if v := m.floats(n, class, where, "euler", 3, 3); v != nil {
		given++
		q := identity
		for i, ch := range m.eulers {
			var axis Vec
			axis[(ch|0x20)-'x'] = 1
			turn := axisAngle(axis, m.angle(v[i]))
			if ch >= 'x' { // lower case: about the axes that turn along
				q = qmul(q, turn)
			} else {
				q = qmul(turn, q)
			}
		}
		p.Quat = q
	}
	if v := m.floats(n, class, where, "xyaxes", 6, 6); v != nil {
		given++
		x, ok := unit(Vec{v[0], v[1], v[2]})
		y := Vec{v[3], v[4], v[5]}
		y, ok2 := unit(sub(y, scale(x, dot(x, y))))
		if !ok || !ok2 {
			bad()
		} else {
			z := cross(x, y)
			p.Quat = fromMat(Mat{{x[0], y[0], z[0]}, {x[1], y[1], z[1]}, {x[2], y[2], z[2]}})
		}
	}
	if v := m.floats(n, class, where, "zaxis", 3, 3); v != nil {
		given++
		z := Vec{v[0], v[1], v[2]}
		if _, ok := unit(z); !ok {
			bad()
		}
		p.Quat = fromZ(z)
	}
	if given > 1 {
		m.r.note(Error, n, where, "", "<%s> gives its orientation in more than one way", n.Name)
	}
	return p
}

func (m *mjcfModel) assets(read Reader) {
	for _, as := range m.root.all("asset") {
		for _, n := range as.Children {
			switch n.Name {
			case "mesh":
				name := n.attr("name")
				if name == "" {
					base := path.Base(n.attr("file"))
					name = strings.TrimSuffix(base, path.Ext(base))
				}
				m.meshes[name] = n
			case "material":
				if v, ok := n.get("rgba"); ok {
					if c, err := parseFloats(v); err == nil && len(c) == 4 {
						m.rgba[n.attr("name")] = c
					}
				}
			}
			for _, a := range n.Attrs {
				if strings.HasPrefix(a.Name, "file") && !readable(read, a.Value) {
					m.r.note(Error, n, "asset "+n.Name, "copy the file into the project", "the file %s cannot be read", a.Value)
				}
			}
		}
	}
}

// sections says what happens to the parts of the file that the reader does
// not look into.
func (m *mjcfModel) sections() {
	for _, n := range m.root.Children {
		switch n.Name {
		case "compiler", "option", "size", "visual", "statistic", "default", "asset", "worldbody", "custom", "extension":
		case "contact", "tendon", "equality", "sensor":
			m.r.note(Note, n, n.Name, "", "the <%s> section (%d elements) is kept as written and not checked", n.Name, len(n.Children))
		case "actuator":
			m.r.note(Warning, n, "actuator", "describe them under \"actuators\" in the experiment", "the %d actuators of the file are not used in an experiment", len(n.Children))
		case "keyframe":
			m.r.note(Warning, n, "keyframe", "give the start under \"initial\" in the experiment", "the keyframes of the file are not used in an experiment")
		default:
			m.r.note(Warning, n, n.Name, "", "the section <%s> is not known here; it is passed to MuJoCo as written", clip(n.Name, 40))
		}
	}
	m.root.walk(func(n *node) {
		if n.Name == "flag" {
			for _, a := range n.Attrs {
				m.r.note(Note, n, "option", "", "the flag %s=%q stays in force", a.Name, clip(a.Value, 20))
			}
		}
	})
}

// fresh returns the name of an element and gives it one when it has none.
func (m *mjcfModel) fresh(kind string, n *node) string {
	name := n.attr("name")
	if name != "" && !m.names[kind+" "+name] {
		m.names[kind+" "+name] = true
		return name
	}
	if name != "" {
		m.r.note(Error, n, kind+" "+name, "give every "+kind+" its own name", "the name %q is used twice", clip(name, 60))
	}
	for name = ""; name == "" || m.names[kind+" "+name]; {
		m.counter[kind]++
		name = fmt.Sprintf("unnamed_%s_%d", kind, m.counter[kind])
	}
	m.names[kind+" "+name] = true
	n.set("name", name)
	return name
}

// children reads the content of a body, or of the world when b is nil. parent
// is its index, and at the pose of the enclosing frames in the body.
func (m *mjcfModel) children(read Reader, n *node, b *Body, parent int, at Pose, class string) error {
	r := m.r
	where := "world"
	if b != nil {
		where = "body " + b.Name
	}
	for _, c := range n.Children {
		switch c.Name {
		case "body":
			if len(r.Bodies) >= maxBodies {
				return fmt.Errorf("more than %d bodies", maxBodies)
			}
			name := m.fresh("body", c)
			x := &Body{Name: name, Parent: parent, node: c}
			x.Pose = at.Mul(m.place(c, class, "body "+name))
			if v := m.one(c, class, "body "+name, "gravcomp"); v != nil && *v != 0 {
				x.NoGravity = *v == 1
				r.note(Warning, c, "body "+name, "remove gravcomp if the body should have its weight", "gravity compensation %s: a force that no part of the model makes holds %s %% of its weight", num(*v), num(100**v))
			}
			inner := class
			if v, ok := c.get("childclass"); ok {
				inner = v
			}
			r.Bodies = append(r.Bodies, x)
			if in := c.child("inertial"); in != nil {
				m.inertial(x, in, inner)
			}
			if err := m.children(read, c, x, len(r.Bodies)-1, Pose{Quat: identity}, inner); err != nil {
				return err
			}
		case "frame":
			inner := class
			if v, ok := c.get("childclass"); ok {
				inner = v
			}
			if err := m.children(read, c, b, parent, at.Mul(m.place(c, class, where)), inner); err != nil {
				return err
			}
		case "joint", "freejoint":
			if b == nil {
				return fmt.Errorf("line %d: the world cannot have a joint", c.Line)
			}
			if j := m.joint(c, class, at); j != nil {
				b.Joints = append(b.Joints, j)
			}
		case "geom":
			g := m.geom(read, c, class, where)
			if g == nil {
				continue
			}
			g.Pose = at.Mul(g.Pose)
			if b == nil {
				r.World = append(r.World, g)
				continue
			}
			b.Geoms = append(b.Geoms, g)
			m.part(b, g, c, class, where)
		}
	}
	return nil
}

func (m *mjcfModel) inertial(b *Body, n *node, class string) {
	where := "body " + b.Name
	if m.inertia == "true" {
		m.r.note(Warning, n, where, "", "its <inertial> is ignored, because the compiler setting inertiafromgeom is true")
		return
	}
	p := m.place(n, class, where)
	b.COM = p.Pos
	b.Mass = m.one(n, class, where, "mass")
	if b.Mass == nil {
		m.r.note(Error, n, where, "", "its <inertial> has no mass")
		return
	}
	b.massless = *b.Mass == 0
	b.Info.MassSource = "declared in " + m.r.File
	if v := m.floats(n, class, where, "fullinertia", 6, 6); v != nil {
		i := Mat{{v[0], v[3], v[4]}, {v[3], v[1], v[5]}, {v[4], v[5], v[2]}}
		if p.Quat != identity {
			i = turn(p.Quat, i)
		}
		b.Inertia = &i
	} else if v := m.floats(n, class, where, "diaginertia", 3, 3); v != nil {
		i := diag(Vec{v[0], v[1], v[2]})
		if p.Quat != identity {
			i = turn(p.Quat, i)
		}
		b.Inertia = &i
	}
}

func (m *mjcfModel) joint(n *node, class string, at Pose) *Joint {
	j := &Joint{Name: m.fresh("joint", n), Type: "free", Axis: Vec{0, 0, 1}, node: n}
	where := "joint " + j.Name
	if n.Name == "freejoint" {
		return j
	}
	j.Type = "hinge"
	if v, ok := m.get(n, class, "type"); ok {
		j.Type = v
	}
	if !slices.Contains([]string{"hinge", "slide", "ball", "free"}, j.Type) {
		m.r.note(Error, n, where, "", "the joint type %q is not known", clip(j.Type, 40))
		return nil
	}
	if j.Type == "free" {
		return j
	}
	if v := m.floats(n, class, where, "pos", 3, 3); v != nil {
		j.Pos = Vec{v[0], v[1], v[2]}
	}
	if v := m.floats(n, class, where, "axis", 3, 3); v != nil {
		m.r.axis(j, n, where, Vec{v[0], v[1], v[2]})
	}
	j.Pos, j.Axis = add(at.Pos, rotate(at.Quat, j.Pos)), rotate(at.Quat, j.Axis)
	angle := func(v float64) float64 {
		if j.Type == "slide" {
			return v
		}
		return m.angle(v)
	}
	lim := m.floats(n, class, where, "range", 2, 2)
	limited, ok := m.get(n, class, "limited")
	if !ok || limited == "auto" {
		limited = flag(m.auto && lim != nil)
		if !m.auto && lim != nil {
			m.r.note(Error, n, where, "set limited, or autolimits", "has a range but does not say whether it is limited")
		}
	}
	if limited == "true" {
		if lim == nil {
			m.r.note(Error, n, where, "", "is limited but has no range")
		} else {
			m.r.limits(j, n, where, [2]float64{angle(lim[0]), angle(lim[1])})
		}
	}
	if v := m.floats(n, class, where, "actuatorfrcrange", 2, 2); v != nil {
		e := max(math.Abs(v[0]), math.Abs(v[1]))
		j.Effort = &e
	}
	j.Damping, j.Friction = m.one(n, class, where, "damping"), m.one(n, class, where, "frictionloss")
	m.r.positive(j, n, where)
	if v := m.one(n, class, where, "armature"); v != nil {
		j.Armature = *v
	}
	if v := m.one(n, class, where, "stiffness"); v != nil {
		j.Stiffness = *v
	}
	if v := m.one(n, class, where, "ref"); v != nil {
		j.Ref = angle(*v)
	}
	if v := m.one(n, class, where, "springref"); v != nil {
		j.SpringRef = angle(*v)
	}
	return j
}

var geomSizes = map[string]int{"plane": 2, "sphere": 1, "capsule": 2, "cylinder": 2, "ellipsoid": 3, "box": 3, "mesh": 0, "hfield": 0}

func (m *mjcfModel) geom(read Reader, n *node, class, where string) *Geom {
	g := &Geom{Name: n.attr("name"), Type: "sphere", Scale: Vec{1, 1, 1}, Role: "both", node: n}
	if v, ok := m.get(n, class, "type"); ok {
		g.Type = v
	}
	need, known := geomSizes[g.Type]
	if !known {
		m.r.note(Error, n, where, "", "the geom type %q is not supported", clip(g.Type, 40))
		return nil
	}
	g.Pose = m.place(n, class, where)
	size := m.floats(n, class, where, "size", 1, 3)
	if v := m.floats(n, class, where, "fromto", 6, 6); v != nil && need >= 2 && g.Type != "plane" {
		a, b := Vec{v[0], v[1], v[2]}, Vec{v[3], v[4], v[5]}
		if size == nil || norm(sub(a, b)) < 1e-12 {
			m.r.note(Error, n, where, "", "a geom with fromto needs two different points and a size")
			return nil
		}
		half := norm(sub(a, b)) / 2
		g.Pose = Pose{scale(add(a, b), 0.5), fromZ(sub(a, b))}
		size = []float64{size[0], half}
		if need == 3 {
			size = []float64{size[0], size[0], half}
		}
	}
	mesh, hasMesh := m.get(n, class, "mesh")
	if g.Type != "mesh" && hasMesh {
		m.r.note(Error, n, where, "write the size of the shape", "fitting a %s to a mesh is not supported", g.Type)
		return nil
	}
	if len(size) < need {
		m.r.note(Error, n, where, "", "a %s needs %d sizes", g.Type, need)
		return nil
	}
	g.Size = size[:min(len(size), need)]
	for _, s := range g.Size {
		if s < 0 || s == 0 && g.Type != "plane" {
			m.r.note(Error, n, where, "", "the size of a %s must be greater than zero", g.Type)
			return nil
		}
	}
	if g.Type == "mesh" {
		a := m.meshes[mesh]
		if a == nil {
			m.r.note(Error, n, where, "", "there is no mesh %q", clip(mesh, 60))
			return nil
		}
		m.mesh(read, g, a, where)
	}
	if g.Type == "hfield" {
		m.r.note(Note, n, where, "", "the height field is simulated but not drawn")
	}
	if v := m.floats(n, class, where, "rgba", 4, 4); v != nil {
		g.RGBA = v
	} else if v, ok := m.get(n, class, "material"); ok {
		g.RGBA = m.rgba[v]
	}
	bits := func(name string) bool {
		v := m.one(n, class, where, name)
		return v == nil || *v != 0
	}
	if !bits("contype") && !bits("conaffinity") {
		g.Role = "visual"
	} else if v := m.one(n, class, where, "group"); v != nil && *v > 2 {
		g.Role = "collision" // MuJoCo itself shows groups 0 to 2 only
	}
	g.Friction = m.one(n, class, where, "friction")
	return g
}

func (m *mjcfModel) mesh(read Reader, g *Geom, a *node, where string) {
	class := "main"
	if v := m.floats(a, class, where, "scale", 3, 3); v != nil {
		g.Scale = Vec{v[0], v[1], v[2]}
	}
	_, pos := a.get("refpos")
	_, quat := a.get("refquat")
	_, built := a.get("builtin")
	if file := a.attr("file"); file != "" && !pos && !quat {
		g.File = file
		x, err := m.r.mesh(read, file)
		switch {
		case err == nil && x.Text:
			if m.added[a] == "" {
				m.added[a] = "text"
				m.r.note(Error, a, where, "save it as binary STL", "%s is a text STL file, which MuJoCo does not read", file)
			}
		case err == nil:
			g.Mesh = x
		case err != errSeen:
			sev := Warning
			if !readable(read, file) {
				sev = Error
			}
			m.r.note(sev, a, where, "", "%v", err)
		}
		return
	}
	if v := m.floats(a, class, where, "vertex", 9, 3*maxMeshTriangles); v != nil && !pos && !quat && !built {
		f := m.floats(a, class, where, "face", 3, 3*maxMeshTriangles)
		if f == nil || len(v)%3 != 0 || len(f)%3 != 0 {
			m.r.note(Note, a, where, "", "a mesh given only by its points is not drawn")
			return
		}
		x := &Mesh{}
		for i := 0; i < len(v); i += 3 {
			x.Points = append(x.Points, Vec{v[i], v[i+1], v[i+2]})
		}
		for i := 0; i < len(f); i += 3 {
			t := [3]int{int(f[i]), int(f[i+1]), int(f[i+2])}
			for _, k := range t {
				if k < 0 || k >= len(x.Points) {
					m.r.note(Error, a, where, "", "a face names a vertex that does not exist")
					return
				}
			}
			x.Tris = append(x.Tris, t)
		}
		g.Mesh = x
		return
	}
	m.r.note(Note, a, where, "", "the mesh %q is not drawn (it is generated or has its own frame)", clip(a.attr("name"), 60))
}

// part records how a geom would count towards the mass of its body.
func (m *mjcfModel) part(b *Body, g *Geom, n *node, class, where string) {
	p := massPart{geom: g, node: n}
	p.mass = m.one(n, class, where, "mass")
	p.density = m.one(n, class, where, "density")
	if v := m.one(n, class, where, "group"); v != nil && (*v < m.groups[0] || *v > m.groups[1]) {
		p.excluded = true
	}
	if v, _ := m.get(n, class, "shellinertia"); v == "true" && b.Mass == nil {
		m.r.note(Error, n, where, "give an <inertial>", "shellinertia is not supported")
	}
	for _, v := range []*float64{p.mass, p.density} {
		if v != nil && *v < 0 {
			m.r.note(Error, n, where, "", "a geom has a negative mass or density")
		}
	}
	m.parts[b] = append(m.parts[b], p)
}

// masses gives each body without an <inertial> the mass of its geoms, as
// long as every one of them declares it.
func (m *mjcfModel) masses() {
	for _, b := range m.r.Bodies {
		if b.Mass != nil {
			continue
		}
		if m.inertia == "false" {
			// Geoms do not count, unless they all say that they weigh nothing.
			if p := m.parts[b]; len(p) > 0 && !slices.ContainsFunc(p, func(p massPart) bool { return p.mass == nil || *p.mass != 0 }) {
				b.Mass, b.massless = new(float64), true
			}
			continue
		}
		s, defaults, err := m.sum(b, nil)
		if len(defaults) > 0 {
			b.Undeclared = defaults
			continue
		}
		if err != nil {
			m.r.noteBody(Error, b, "body "+b.Name, "give an <inertial>", "its mass cannot be worked out: %v", err)
			continue
		}
		if len(m.parts[b]) == 0 {
			continue
		}
		b.Mass, b.massless = &s.mass, s.mass == 0
		if s.mass > 0 {
			b.COM, b.Inertia = s.com, &s.inertia
			b.Info.MassSource = "the masses and densities of its geoms in " + m.r.File
		}
	}
}

// sum adds up the geoms of b. Geoms with neither a mass nor a density get
// density, or are named when that is nil.
func (m *mjcfModel) sum(b *Body, density *float64) (solid, []string, error) {
	var parts []solid
	var missing []string
	for i, p := range m.parts[b] {
		if p.excluded || p.geom.Type == "plane" || p.geom.Type == "hfield" {
			continue
		}
		d := p.density
		if p.mass == nil && d == nil {
			if d = density; d == nil {
				name := p.geom.Name
				if name == "" {
					name = fmt.Sprintf("%s %d", p.geom.Type, i+1)
				}
				missing = append(missing, name)
				continue
			}
		}
		if p.mass != nil && *p.mass == 0 || p.mass == nil && *d == 0 {
			continue
		}
		s, err := p.geom.solid()
		if err != nil {
			return solid{}, missing, err
		}
		if p.geom.Type == "mesh" {
			if a := m.meshes[firstOf(m.get(p.node, "main", "mesh"))]; a != nil {
				if v, _ := m.get(a, "main", "inertia"); v == "convex" || v == "shell" {
					return solid{}, missing, fmt.Errorf("the mesh inertia setting %q is not supported", v)
				}
			}
		}
		if p.mass != nil {
			s = s.scaled(*p.mass / s.mass)
		} else {
			s = s.scaled(*d)
		}
		parts = append(parts, s.placed(p.geom.Pose))
	}
	if len(parts) == 0 {
		return solid{}, missing, nil
	}
	return merge(parts), missing, nil
}

func firstOf(s string, _ bool) string { return s }

// assumable says whether the experiment can give b its mass.
func (m *mjcfModel) assumable(b *Body) error {
	if m.inertia == "true" {
		return fmt.Errorf("the compiler setting inertiafromgeom is true, so MuJoCo would ignore an assumed mass; set it to auto")
	}
	if b.node.child("inertial") != nil && b.Inertia == nil && b.Mass != nil {
		return fmt.Errorf("add the inertia to the <inertial> of %q in the model", b.Name)
	}
	return nil
}

// adapt prepares an MJCF model for an experiment: what the runtime replaces
// is taken out, and the experiment's settings win over the file's.
func (c *compiler) adaptMJCF() {
	m := c.robot.mjcf
	var keep []*node
	for _, n := range m.root.Children {
		switch n.Name {
		case "actuator", "keyframe":
			continue
		case "sensor":
			n.Children = slices.DeleteFunc(n.Children, func(s *node) bool { _, ok := s.get("actuator"); return ok })
		}
		keep = append(keep, n)
	}
	m.root.Children = keep
	var fileGravity []float64
	off := map[string]bool{}
	for _, n := range m.root.all("option") {
		if v := m.floats(n, "main", "option", "gravity", 3, 3); v != nil {
			fileGravity = v
		}
		if v, ok := n.get("timestep"); ok {
			if x, err := parseFloats(v); err == nil && len(x) == 1 && math.Abs(x[0]-c.out.Simulation.Timestep) > 1e-12 {
				c.assume(byExperiment, "The experiment's time step %s s replaces the model's %s s.", num(c.out.Simulation.Timestep), clip(v, 20))
			}
		}
		n.del("timestep", "gravity", "integrator")
		for _, f := range n.Children {
			for _, a := range f.Attrs {
				if what := physicsFlags[a.Name]; f.Name == "flag" && a.Value == "disable" && what != "" {
					off[a.Name] = true
					c.warn("model", "remove the flag from the model", "the model switches %s off", what)
				}
			}
			if f.Name == "flag" && f.attr("sensor") == "disable" {
				c.fail("model", "remove the flag from the model", "the model switches MuJoCo's sensors off, which Crimson measures with")
			}
		}
	}
	if c.gravity == nil {
		if fileGravity != nil {
			c.gravity = &Vec{fileGravity[0], fileGravity[1], fileGravity[2]}
		} else {
			c.gravity = &Vec{0, 0, -standardGravity}
			c.assume(byCrimson, "Gravity is the standard 9.80665 m/s^2 along -z; neither the experiment nor the model says.")
		}
	} else if fileGravity != nil && (Vec{fileGravity[0], fileGravity[1], fileGravity[2]}) != *c.gravity {
		c.assume(byExperiment, "The experiment's gravity %s m/s^2 replaces the model's %s.", pos(*c.gravity), nums(fileGravity...))
	}
	var bare []string
	collides, mesh := len(c.objects) > 0, false
	if off["contact"] || off["constraint"] {
		collides = false
	}
	for _, b := range c.robot.Bodies {
		_, given := c.friction[b.Name]
		loose := false
		for _, g := range b.Geoms {
			if g.Role == "visual" {
				continue
			}
			collides = !off["contact"] && !off["constraint"]
			mesh = mesh || g.Type == "mesh"
			if g.Friction != nil && given {
				c.fail("assume", "", "the model already gives a friction to a geom of %q", b.Name)
			}
			loose = loose || g.Friction == nil && !given && !m.frictionless(g)
		}
		if loose {
			bare = append(bare, b.Name)
		}
	}
	if len(bare) > 0 {
		more := ""
		if len(bare) > 8 {
			more = fmt.Sprintf(" and %d more", len(bare)-8)
			bare = bare[:8]
		}
		c.assume(byMuJoCo, "The model gives no friction for geoms of %s%s, so MuJoCo's default sliding friction of 1 applies there.", strings.Join(bare, ", "), more)
	}
	if collides {
		c.assume(byMuJoCo, "Contacts and joint limits are soft constraints with the stiffness that the model sets, or MuJoCo's default (solref 0.02 1).")
	}
	if mesh {
		c.assume(byMuJoCo, "Collision meshes are replaced by their convex hulls.")
	}
	for _, o := range c.objects {
		if o.friction == nil {
			c.assume(byCrimson, "No friction is given for the object %q, so a contact uses the friction of the other surface.", o.body.Name)
		}
	}
	geoms := map[string]bool{}
	m.root.walk(func(n *node) {
		if n.Name == "geom" {
			geoms[n.attr("name")] = true
		}
	})
	if c.ground != nil {
		if geoms["ground"] {
			c.fail("world.ground", "remove one of them", "the model already has a geom called \"ground\"")
		}
		for _, g := range c.robot.World {
			if g.Type == "plane" {
				c.warn("world.ground", "remove one of them", "the model has a plane of its own as well")
			}
		}
	}
}

// frictionless reports contacts without tangential forces (condim 1).
// physicsFlags are the parts of the physics that a flag can switch off.
var physicsFlags = map[string]string{"gravity": "gravity", "contact": "contacts", "constraint": "contacts, joint limits and dry friction",
	"equality": "the equality constraints", "frictionloss": "the joints' dry friction", "limit": "joint limits", "passive": "springs and damping",
	"spring": "springs", "damper": "damping"}

func (m *mjcfModel) frictionless(g *Geom) bool { return g.node.attr("condim") == "1" }

// extendMJCF writes the user's model with the world, the sites and the
// experiment's values added.
func (c *compiler) extendMJCF() (string, error) {
	m := c.robot.mjcf
	c.options(m.root.add("option"))
	index := map[string]*node{}
	for _, b := range c.robot.Bodies {
		index[b.Name] = b.node
		if b.Mass != nil && b.Inertia != nil && *b.Mass > 0 {
			e, _ := eigen(*b.Inertia)
			hi := max(e[0], e[1], e[2])
			rounded := hi > e[0]+e[1]+e[2]-hi // only by rounding, or it was refused
			if m.assumed[b.Name] || rounded && b.node.child("inertial") != nil {
				b.node.Children = slices.DeleteFunc(b.node.Children, func(n *node) bool { return n.Name == "inertial" })
				e, q := principal(*b.Inertia)
				in := &node{Name: "inertial"}
				in.set("pos", pos(b.COM))
				in.set("mass", num(*b.Mass))
				in.set("diaginertia", pos(e))
				in.set("quat", nums(q[:]...))
				b.node.Children = append([]*node{in}, b.node.Children...)
			}
		} else if m.assumed[b.Name] {
			// Mass 0: nothing may fall back to the default density.
			for _, p := range m.parts[b] {
				if p.mass == nil && p.density == nil {
					p.node.set("mass", "0")
				}
			}
		}
		if f, ok := c.friction[b.Name]; ok {
			for _, g := range b.Geoms {
				if g.Role != "visual" {
					g.node.set("friction", nums(f, 0.005, 0.0001))
					g.node.set("priority", "1")
				}
			}
		}
		for _, j := range b.Joints {
			if j.Type != "hinge" && j.Type != "slide" {
				continue
			}
			for _, a := range c.out.Actuators {
				if a.Joint != j.Name || a.Type != "dc-motor" {
					continue
				}
				j.node.set("armature", num(j.Armature))
				if j.Damping != nil {
					j.node.set("damping", num(*j.Damping))
				}
				if j.Friction != nil {
					j.node.set("frictionloss", num(*j.Friction))
				}
			}
			if j.declared {
				if j.Damping != nil {
					j.node.set("damping", num(*j.Damping))
				}
				if j.Friction != nil {
					j.node.set("frictionloss", num(*j.Friction))
				}
			}
		}
	}
	world := m.root.child("worldbody")
	if world == nil {
		world = m.root.add("worldbody")
	}
	// Every bit, so that the world touches whatever the model lets collide.
	c.emitWorld(world, "2147483647", "2147483647")
	c.emitSites(world, index)
	return m.root.String(), nil
}
