package model

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Groups tell the page which shapes to show: 0 is drawn and collides, 1 is
// only drawn, 3 only collides.
const (
	groupBoth      = "0"
	groupVisual    = "1"
	groupCollision = "3"
)

// Contact bits. The model collides with the world always, and with itself
// when the bits allow it.
const (
	worldType, worldAffinity = "2", "3"
	robotType                = "1"
)

const (
	maxInlineTriangles = 50_000
	maxExcludes        = 100_000
)

// worldLink is the URDF convention for a root link that is the world itself.
const worldLink = "world"

func pos(v Vec) string { return nums(v[:]...) }

func (n *node) pose(p Pose) *node {
	n.set("pos", pos(p.Pos))
	if p.Quat != identity {
		n.set("quat", nums(p.Quat[:]...))
	}
	return n
}

func flag(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (c *compiler) options(n *node) {
	s := c.out.Simulation
	n.set("timestep", num(s.Timestep))
	if c.gravity != nil {
		n.set("gravity", pos(*c.gravity))
	}
	n.set("integrator", s.Integrator)
}

// emit writes the MJCF of a URDF or SDF model, with every value spelled out.
func (c *compiler) emit() (string, error) {
	r := c.robot
	root := &node{Name: "mujoco"}
	root.set("model", c.out.Title)
	root.add("compiler", "angle", "radian", "autolimits", "false", "inertiafromgeom", "false", "balanceinertia", "false",
		"boundmass", "0", "boundinertia", "0", "fusestatic", "false", "discardvisual", "false")
	c.options(root.add("option", "density", "0", "viscosity", "0", "cone", "elliptic", "impratio", "10")) // stiffer dry friction: a tenth of the creep
	asset := root.add("asset")
	world := root.add("worldbody")
	contact := root.add("contact")
	equality := root.add("equality")

	meshes := map[string]string{}
	nodes := make([]*node, len(r.Bodies))
	affinity := "3"
	if c.selfCollide != nil && !*c.selfCollide {
		affinity = "2"
	}
	for i, b := range r.Bodies {
		at := world
		if b.Parent >= 0 {
			at = nodes[b.Parent]
		}
		if b.Name == worldLink { // MuJoCo has a body of this name already
			nodes[i] = at.add("frame").pose(b.Pose)
		} else {
			nodes[i] = at.add("body", "name", b.Name).pose(b.Pose)
		}
		n := nodes[i]
		if b.NoGravity {
			n.set("gravcomp", "1")
		}
		if b.Mass != nil && *b.Mass > 0 && b.Inertia != nil && b.Name != worldLink {
			e, q := principal(*b.Inertia)
			if min(e[0], e[1], e[2]) > minInertia {
				n.add("inertial", "pos", pos(b.COM), "mass", num(*b.Mass), "diaginertia", pos(e), "quat", nums(q[:]...))
			}
		}
		for _, j := range b.Joints {
			emitJoint(n, j)
		}
		bothRoles := map[string]bool{}
		for _, g := range b.Geoms {
			bothRoles[g.Role] = true
		}
		for k, g := range b.Geoms {
			x := n.add("geom", "name", fmt.Sprintf("%s:%s:%d", b.Name, g.Role, k), "type", g.Type).pose(g.Pose)
			if g.Type == "mesh" {
				key := g.File + " " + pos(g.Scale)
				name, ok := meshes[key]
				if !ok {
					name = fmt.Sprintf("mesh%d:%s", len(meshes), path.Base(g.File))
					meshes[key] = name
					if err := emitMesh(asset, name, g); err != nil {
						return "", err
					}
				}
				x.set("mesh", name)
			} else {
				x.set("size", nums(g.Size...))
			}
			if g.Type == "plane" { // the third number only spaces its grid
				x.set("size", nums(g.Size[0], g.Size[1], 1))
			}
			rgba := g.RGBA
			if rgba == nil {
				rgba = []float64{0.7, 0.7, 0.72, 1}
			}
			x.set("rgba", nums(rgba...))
			if g.Role == "visual" {
				x.set("contype", "0")
				x.set("conaffinity", "0")
				x.set("group", groupVisual)
				continue
			}
			x.set("contype", robotType)
			x.set("conaffinity", affinity)
			x.set("condim", "3")
			x.set("group", groupCollision)
			if g.Role == "both" || !bothRoles["visual"] {
				x.set("group", groupBoth)
			}
			c.emitFriction(x, b.Name, g)
		}
	}
	// A joint's two sides overlap by design. MuJoCo excludes them itself
	// except next to the world, so name every pair.
	groups := r.groups()
	collides := map[int][]string{} // by group
	for i, b := range r.Bodies {
		if slices.ContainsFunc(b.Geoms, func(g *Geom) bool { return g.Role != "visual" }) {
			collides[groups[i]] = append(collides[groups[i]], b.Name)
		}
	}
	for i, b := range r.Bodies {
		if len(b.Joints) == 0 || b.Parent < 0 {
			continue
		}
		for _, inner := range collides[i] {
			for _, outer := range collides[groups[b.Parent]] {
				if len(contact.Children) >= maxExcludes {
					return "", fmt.Errorf("more than %d pairs of links meet at joints", maxExcludes)
				}
				contact.add("exclude", "body1", outer, "body2", inner)
			}
		}
	}
	for _, j := range r.Movable() {
		if m := j.Mimic; m != nil {
			equality.add("joint", "joint1", j.Name, "joint2", m.Joint, "polycoef", nums(m.Offset, m.Multiplier, 0, 0, 0))
			c.assume(byMuJoCo, "Joint %q follows %q through a soft constraint, as MuJoCo does for gears and mimic joints.", j.Name, m.Joint)
		}
	}
	c.emitWorld(world, worldType, worldAffinity)
	index := map[string]*node{}
	for i, b := range r.Bodies {
		index[b.Name] = nodes[i]
	}
	c.emitSites(world, index)
	for i := 0; i < len(root.Children); {
		if n := root.Children[i]; len(n.Children) == 0 && len(n.Attrs) == 0 {
			root.Children = append(root.Children[:i], root.Children[i+1:]...)
		} else {
			i++
		}
	}
	return root.String(), nil
}

func emitJoint(n *node, j *Joint) {
	if j.Type == "free" {
		n.add("freejoint", "name", j.Name)
		return
	}
	x := n.add("joint", "name", j.Name, "type", j.Type, "pos", pos(j.Pos))
	if j.Type != "ball" {
		x.set("axis", pos(j.Axis))
	}
	x.set("limited", flag(j.Range != nil))
	if j.Range != nil {
		x.set("range", nums(j.Range[0], j.Range[1]))
	}
	value := func(v *float64) string {
		if v == nil {
			return "0"
		}
		return num(*v)
	}
	x.set("damping", value(j.Damping))
	x.set("frictionloss", value(j.Friction))
	x.set("armature", num(j.Armature))
	x.set("stiffness", num(j.Stiffness))
	if j.Stiffness != 0 {
		x.set("springref", num(j.SpringRef))
	}
}

func emitMesh(asset *node, name string, g *Geom) error {
	// The inertia attribute only affects how MuJoCo centres the mesh, and
	// shell accepts surfaces that are not closed. Masses are all explicit.
	m := asset.add("mesh", "name", name, "inertia", "shell")
	if g.Scale != (Vec{1, 1, 1}) {
		m.set("scale", pos(g.Scale))
	}
	if !g.Mesh.Text {
		m.set("file", g.File)
		return nil
	}
	// MuJoCo reads only binary STL, so a text one travels inside the model.
	if len(g.Mesh.Tris) > maxInlineTriangles {
		return fmt.Errorf("the text STL %s has %d triangles; save it as binary STL (at most %d as text)", g.File, len(g.Mesh.Tris), maxInlineTriangles)
	}
	var v, f strings.Builder
	for _, p := range g.Mesh.Points {
		v.WriteString(pos(p) + " ")
	}
	for _, t := range g.Mesh.Tris {
		fmt.Fprintf(&f, "%d %d %d ", t[0], t[1], t[2])
	}
	m.set("vertex", strings.TrimSpace(v.String()))
	m.set("face", strings.TrimSpace(f.String()))
	return nil
}

// emitFriction writes the sliding friction of a shape. MuJoCo uses the larger
// value of two surfaces, so an undeclared one is 0. Friction declared for one
// body in the experiment has a higher priority and decides the contact.
func (c *compiler) emitFriction(x *node, body string, g *Geom) {
	f, priority := 0.0, "0"
	if g.Friction != nil {
		f = *g.Friction
	} else if c.frictionAll != nil {
		f = *c.frictionAll
	}
	if v, ok := c.friction[body]; ok {
		f, priority = v, "1"
	}
	x.set("friction", nums(f, 0, 0))
	x.set("priority", priority)
}

// emitWorld adds the ground and the objects. Every attribute that a model's
// own defaults could change is written out.
func (c *compiler) emitWorld(world *node, contype, conaffinity string) {
	plain := func(x *node, friction *float64, rgba []float64) {
		f := 0.0
		if friction != nil {
			f = *friction
		}
		for _, kv := range [][2]string{{"contype", contype}, {"conaffinity", conaffinity}, {"condim", "3"}, {"group", groupBoth}, {"priority", "0"},
			{"friction", nums(f, 0, 0)}, {"solmix", "1"}, {"solref", "0.02 1"}, {"solimp", "0.9 0.95 0.001 0.5 2"}, {"margin", "0"}, {"gap", "0"}, {"rgba", nums(rgba...)}} {
			x.set(kv[0], kv[1])
		}
	}
	if c.ground != nil {
		g := world.add("geom", "name", "ground", "type", "plane", "pos", "0 0 0", "size", "0 0 1")
		plain(g, c.ground.friction, []float64{0.55, 0.57, 0.6, 1})
	}
	for _, o := range c.objects {
		b := o.body
		n := world.add("body", "name", b.Name).pose(b.Pose)
		if b.Mass != nil && b.Inertia != nil {
			e, q := principal(*b.Inertia)
			n.add("inertial", "pos", "0 0 0", "mass", num(*b.Mass), "diaginertia", pos(e), "quat", nums(q[:]...))
		}
		for _, j := range b.Joints {
			emitJoint(n, j)
		}
		for _, g := range b.Geoms {
			x := n.add("geom", "name", b.Name+":shape", "type", g.Type, "size", nums(g.Size...), "pos", "0 0 0", "mass", "0")
			plain(x, o.friction, g.RGBA)
		}
	}
}

func (c *compiler) emitSites(world *node, index map[string]*node) {
	for _, b := range world.all("body") {
		if name := b.attr("name"); index[name] == nil {
			index[name] = b
		}
	}
	for _, s := range c.sites {
		if n := index[s.body]; n != nil {
			n.add("site", "name", s.name, "type", "sphere", "size", "0.005", "group", "4", "rgba", "0.9 0.5 0.1 1").pose(s.pose)
		}
	}
}
