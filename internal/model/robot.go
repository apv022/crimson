package model

import (
	"fmt"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/safepath"
)

// Severity of an Issue.
const (
	Error   = "error"   // the model or experiment cannot be simulated honestly
	Warning = "warning" // works, but probably not what was meant, or worth knowing
	Note    = "info"    // what was read, skipped or kept
)

// Issue is one finding, with what to do about it.
type Issue struct {
	Severity string `json:"severity"`
	Where    string `json:"where"`
	Message  string `json:"message"`
	Fix      string `json:"fix,omitempty"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
}

// Issues is a list of findings.
type Issues []Issue

const maxIssues = 500

func (l *Issues) add(i Issue) {
	if len(*l) == maxIssues {
		i = Issue{Severity: Warning, Where: "check", Message: fmt.Sprintf("more than %d findings; the rest are not listed", maxIssues)}
	}
	if len(*l) <= maxIssues {
		*l = append(*l, i)
	}
}

// Count returns how many findings have a severity.
func (l Issues) Count(severity string) int {
	n := 0
	for _, i := range l {
		if i.Severity == severity {
			n++
		}
	}
	return n
}

// Robot is a model read from URDF, SDF or MJCF: a tree of bodies. Bodies are
// in order, parents first. Everything is in SI units.
type Robot struct {
	Name   string
	Format string // urdf, sdf, mjcf
	File   string
	Bodies []*Body
	Issues Issues
	// Files are the meshes, textures and included files the model names.
	Files []string
	// World holds shapes that belong to no body (MJCF).
	World []*Geom
	// SelfCollide is what the file says about collisions between its links.
	SelfCollide *bool

	meshes map[string]*Mesh
	mjcf   *mjcfModel
}

// Body is a link with its pose in its parent, its joints and its shapes.
type Body struct {
	Name   string
	Parent int  // index, -1 for the world
	Pose   Pose // in the parent's frame, at zero joint positions
	Joints []*Joint
	Geoms  []*Geom

	Mass    *float64
	COM     Vec
	Inertia *Mat // about the centre of mass, in the body's axes
	Info    Info
	// NoGravity marks a link that the file exempts from gravity.
	NoGravity bool
	// Welded marks a root that the file or the experiment fixes to the world.
	Welded bool
	Line   int

	// Undeclared names the shapes whose mass would come from a solver's
	// default density.
	Undeclared []string

	massless bool // declared to have no mass
	node     *node
}

// Joint types are hinge, slide, ball and free.
type Joint struct {
	Name string
	Type string
	Pos  Vec // in the body's frame
	Axis Vec // in the body's frame, a unit vector
	// Range is nil when the joint has no limits.
	Range     *[2]float64
	Effort    *float64
	Velocity  *float64
	Damping   *float64
	Friction  *float64
	Armature  float64
	Stiffness float64
	SpringRef float64
	Ref       float64 // position the joint reads in the pose the file describes
	Mimic     *Mimic
	Line      int

	declared bool // the experiment gives some of its values
	node     *node
}

// Mimic makes a joint follow another: q = Multiplier*q(Joint) + Offset.
type Mimic struct {
	Joint              string
	Multiplier, Offset float64
}

// Geom is a shape on a body. Size follows MuJoCo's half sizes.
type Geom struct {
	Name     string
	Type     string // box, sphere, capsule, cylinder, ellipsoid, plane, mesh
	Size     []float64
	Pose     Pose
	RGBA     []float64
	Role     string // visual, collision, both
	Friction *float64
	File     string // mesh file
	Scale    Vec
	Mesh     *Mesh // nil when it could not be read for drawing

	normal *Vec // of an SDF plane
	node   *node
}

// Body returns the body called name, or nil.
func (r *Robot) Body(name string) *Body {
	i := slices.IndexFunc(r.Bodies, func(b *Body) bool { return b.Name == name })
	if i < 0 {
		return nil
	}
	return r.Bodies[i]
}

// Joint returns the joint called name and its body, or nil.
func (r *Robot) Joint(name string) (*Joint, *Body) {
	for _, b := range r.Bodies {
		for _, j := range b.Joints {
			if j.Name == name {
				return j, b
			}
		}
	}
	return nil, nil
}

// Movable lists the hinge and slide joints.
func (r *Robot) Movable() []*Joint {
	var out []*Joint
	for _, b := range r.Bodies {
		for _, j := range b.Joints {
			if j.Type == "hinge" || j.Type == "slide" {
				out = append(out, j)
			}
		}
	}
	return out
}

// DOF counts the degrees of freedom.
func (r *Robot) DOF() int {
	n := 0
	for _, b := range r.Bodies {
		for _, j := range b.Joints {
			n += map[string]int{"hinge": 1, "slide": 1, "ball": 3, "free": 6}[j.Type]
		}
	}
	return n
}

// TotalMass sums the known masses.
func (r *Robot) TotalMass() float64 {
	m := 0.0
	for _, b := range r.Bodies {
		if b.Mass != nil {
			m += *b.Mass
		}
	}
	return m
}

// Moves reports whether body i can move.
func (r *Robot) Moves(i int) bool {
	for ; i >= 0; i = r.Bodies[i].Parent {
		if len(r.Bodies[i].Joints) > 0 {
			return true
		}
	}
	return false
}

// group returns the body that i is rigidly attached to: the nearest one with
// a joint of its own, or -1 for the world.
func (r *Robot) group(i int) int {
	for ; i >= 0; i = r.Bodies[i].Parent {
		if len(r.Bodies[i].Joints) > 0 {
			return i
		}
	}
	return -1
}

// Poses returns the world pose of every body. q gives joint positions in rad
// or m (absent: the position the file describes) and free places free bodies.
func (r *Robot) Poses(q map[string]float64, free map[string]BodyPose) []Pose {
	out := make([]Pose, len(r.Bodies))
	for i, b := range r.Bodies {
		p := Pose{Quat: identity}
		if b.Parent >= 0 {
			p = out[b.Parent]
		}
		p = p.Mul(b.Pose)
		for _, j := range b.Joints {
			v := 0.0
			if x, ok := q[j.Name]; ok {
				v = x - j.Ref
			}
			switch j.Type {
			case "free":
				if f, ok := free[b.Name]; ok {
					p = f.pose(p)
				}
			case "hinge":
				anchor := add(p.Pos, rotate(p.Quat, j.Pos))
				p.Quat = qmul(p.Quat, axisAngle(j.Axis, v))
				p.Pos = sub(anchor, rotate(p.Quat, j.Pos))
			case "slide":
				p.Pos = add(p.Pos, scale(rotate(p.Quat, j.Axis), v))
			}
		}
		out[i] = p
	}
	return out
}

// pose returns the placement, keeping what is absent from def.
func (b BodyPose) pose(def Pose) Pose {
	if len(b.Pos) == 3 {
		def.Pos = Vec{b.Pos[0], b.Pos[1], b.Pos[2]}
	}
	if len(b.RPY) == 3 {
		def.Quat = fromRPY(b.RPY[0], b.RPY[1], b.RPY[2])
	}
	return def
}

// tree orders bodies parents first and rejects loops. parent names a body's
// parent ("" for the world).
func (r *Robot) tree(parent map[string]string) error {
	byName := map[string]*Body{}
	for _, b := range r.Bodies {
		byName[b.Name] = b
	}
	index := map[string]int{}
	var order []*Body
	children := map[string][]*Body{}
	for _, b := range r.Bodies {
		children[parent[b.Name]] = append(children[parent[b.Name]], b)
	}
	queue := slices.Clone(children[""])
	for len(queue) > 0 {
		b := queue[0]
		queue = queue[1:]
		b.Parent = -1
		if p := parent[b.Name]; p != "" {
			b.Parent = index[p]
		}
		index[b.Name] = len(order)
		order = append(order, b)
		queue = append(queue, children[b.Name]...)
	}
	if len(order) != len(r.Bodies) {
		for _, b := range r.Bodies {
			if _, ok := index[b.Name]; !ok {
				return fmt.Errorf("link %q is part of a loop of joints with no root", b.Name)
			}
		}
	}
	r.Bodies = order
	return nil
}

// fail and friends record findings about the model file.
func (r *Robot) note(severity string, n *node, where, fix, format string, a ...any) {
	i := Issue{Severity: severity, Where: where, Message: fmt.Sprintf(format, a...), Fix: fix, File: r.File}
	if n != nil {
		i.Line = n.Line
	}
	r.Issues.add(i)
}

// within joins a path named in a file to that file's folder and refuses to
// leave the project.
func within(dir, rel string) (string, error) {
	if strings.ContainsAny(rel, "\\:\x00") {
		return "", fmt.Errorf("%q is not a plain project path", clip(rel, 120))
	}
	if strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("%q is an absolute path; files must be inside the project", clip(rel, 120))
	}
	p := path.Join(dir, rel)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", fmt.Errorf("%q leads out of the project", clip(rel, 120))
	}
	return safepath.Clean(p)
}

// link records a file the model needs.
func (r *Robot) link(file string) {
	if !slices.Contains(r.Files, file) {
		r.Files = append(r.Files, file)
	}
}

// mesh loads a mesh once.
func (r *Robot) mesh(read Reader, file string) (*Mesh, error) {
	if m, ok := r.meshes[file]; ok {
		if m == nil {
			return nil, errSeen
		}
		return m, nil
	}
	if r.meshes == nil {
		r.meshes = map[string]*Mesh{}
	}
	r.meshes[file] = nil
	data, err := read(file)
	if err != nil {
		return nil, fmt.Errorf("the mesh %s cannot be read: %w", file, err)
	}
	m, err := readMesh(file, data)
	if err != nil {
		return nil, fmt.Errorf("the mesh %s: %w", file, err)
	}
	r.meshes[file] = m
	return m, nil
}

// checkInertials flags missing and impossible masses and inertias. It runs
// after the experiment's assumptions are applied.
func (r *Robot) checkInertials() {
	fixAssume := "add an <inertial> with the mass and inertia to the model, or declare them under \"assume\" in the experiment"
	for i, b := range r.Bodies {
		where := "body " + b.Name
		moves := r.Moves(i)
		own := len(b.Joints) > 0
		if b.Mass != nil && *b.Mass < 0 {
			r.noteBody(Error, b, where, "", "has a negative mass, %s kg", num(*b.Mass))
			continue
		}
		if b.Mass != nil && *b.Mass > 0 && b.Inertia == nil {
			sev := Error
			if !moves {
				sev = Warning
			}
			r.noteBody(sev, b, where, fixAssume, "has a mass but no inertia, which decides how it turns")
			continue
		}
		if b.Inertia != nil {
			r.checkInertia(b, where, moves)
		}
		if !moves || b.Mass != nil && *b.Mass > 0 {
			continue
		}
		if len(b.Undeclared) > 0 {
			r.noteBody(Error, b, where, "give mass or density on the geoms, an <inertial>, or a mass or material under \"assume\" in the experiment",
				"its mass would come from MuJoCo's default density of 1000 kg/m^3 (no mass or density on %s)", clip(strings.Join(b.Undeclared, ", "), 200))
			continue
		}
		// From here on the body moves and has no mass.
		switch {
		case b.massless && !own:
		case own:
			// A joint needs inertia behind it. A rigidly attached child can
			// provide it.
			carried := false
			for k, c := range r.Bodies {
				carried = carried || k != i && r.group(k) == i && c.Mass != nil && *c.Mass > 0 && c.Inertia != nil
			}
			switch {
			case !carried:
				r.noteBody(Error, b, where, fixAssume, "moves but has no mass and inertia, so its motion is undetermined")
			case len(b.Geoms) > 0 && !b.massless:
				r.noteBody(Error, b, where, fixAssume, "has a shape but no mass; say so (mass 0) if the mass is counted in the link attached to it")
			}
		case len(b.Geoms) > 0:
			r.noteBody(Error, b, where, fixAssume+"; mass 0 is allowed for a rigidly attached link whose mass is counted elsewhere", "has a shape and moves with the model but has no mass")
		default:
			r.noteBody(Note, b, where, "", "has no shape and no mass; read as a coordinate frame")
		}
	}
}

func (r *Robot) noteBody(severity string, b *Body, where, fix, format string, a ...any) {
	r.Issues.add(Issue{Severity: severity, Where: where, Message: fmt.Sprintf(format, a...), Fix: fix, File: r.File, Line: b.Line})
}

// minInertia is the smallest mass or principal inertia MuJoCo accepts.
const minInertia = 1e-15

func (r *Robot) checkInertia(b *Body, where string, moves bool) {
	sev := Error
	if !moves {
		sev = Warning
	}
	if b.Mass == nil || *b.Mass == 0 {
		if *b.Inertia != (Mat{}) {
			r.noteBody(sev, b, where, "give the mass that the inertia belongs to", "has an inertia but no mass")
		}
		return
	}
	e, _ := eigen(*b.Inertia)
	lo, hi := min(e[0], e[1], e[2]), max(e[0], e[1], e[2])
	mid := e[0] + e[1] + e[2] - lo - hi
	text := fmt.Sprintf("principal values %.4g, %.4g, %.4g kg*m^2", lo, mid, hi)
	switch {
	case !(lo > minInertia):
		r.noteBody(sev, b, where, "recompute the inertia in the CAD program; check the signs of ixy, ixz and iyz", "the inertia is not positive definite (%s); no real body has it", text)
		return
	case hi > (lo+mid)*(1+1e-6):
		r.noteBody(sev, b, where, "recompute the inertia about the centre of mass in the CAD program", "the inertia breaks the triangle inequality (%s: the largest must not exceed the sum of the other two); no real body has it", text)
		return
	}
	// The largest radius of gyration cannot exceed the size of the body.
	if size := b.extent(); size > 0 {
		if g := math.Sqrt(hi / *b.Mass); g > 3*size {
			r.noteBody(Warning, b, where, "check the units of the inertia (kg*m^2) and of the mass (kg)", "the inertia is far too large for its shape: radius of gyration %.3g m, shape within %.3g m of the centre of mass", g, size)
		} else if g < size/300 {
			r.noteBody(Warning, b, where, "check the units of the inertia (kg*m^2) and of the mass (kg)", "the inertia is far too small for its shape: radius of gyration %.3g m, shape up to %.3g m from the centre of mass", g, size)
		}
	}
}

// extent is the largest distance from the centre of mass to the body's
// shapes, or 0 when that is unknown.
func (b *Body) extent() float64 {
	far := 0.0
	for _, g := range b.Geoms {
		var rad float64
		at := g.Pose.Pos
		switch g.Type {
		case "box", "ellipsoid":
			rad = norm(Vec{g.Size[0], g.Size[1], g.Size[2]})
		case "sphere":
			rad = g.Size[0]
		case "capsule":
			rad = g.Size[0] + g.Size[1]
		case "cylinder":
			rad = math.Hypot(g.Size[0], g.Size[1])
		case "mesh":
			if g.Mesh == nil {
				return 0
			}
			for _, p := range g.Mesh.Points {
				p = Vec{p[0] * g.Scale[0], p[1] * g.Scale[1], p[2] * g.Scale[2]}
				far = max(far, norm(sub(add(g.Pose.Pos, rotate(g.Pose.Quat, p)), b.COM)))
			}
			continue
		default:
			return 0
		}
		far = max(far, norm(sub(at, b.COM))+rad)
	}
	return far
}

// principal returns the diagonal inertia and its axes, with rounding of the
// declared digits taken out so that the triangle inequality holds exactly.
func principal(m Mat) (Vec, Quat) {
	if m[0][1] == 0 && m[0][2] == 0 && m[1][2] == 0 {
		return settle(Vec{m[0][0], m[1][1], m[2][2]}), identity
	}
	e, v := eigen(m)
	return settle(e), fromMat(v)
}

func settle(e Vec) Vec {
	for i := range 3 {
		if sum := e[(i+1)%3] + e[(i+2)%3]; e[i] > sum {
			e[i] = sum * (1 - 1e-12)
		}
	}
	return e
}

// massOf integrates density over the collision shapes of b, or over its
// visual shapes when it has no others.
func (b *Body) massOf(density float64) (mass float64, com Vec, inertia Mat, err error) {
	role := "visual"
	for _, g := range b.Geoms {
		if g.Role != "visual" {
			role = "collision"
		}
	}
	var parts []solid
	for _, g := range b.Geoms {
		if role == "collision" && g.Role == "visual" {
			continue
		}
		s, err := g.solid()
		if err != nil {
			return 0, com, inertia, err
		}
		parts = append(parts, s.scaled(density).placed(g.Pose))
	}
	if len(parts) == 0 {
		return 0, com, inertia, fmt.Errorf("it has no shape to take a volume from")
	}
	s := merge(parts)
	return s.mass, s.com, s.inertia, nil
}

// solid is a mass with its centre and its inertia about that centre.
type solid struct {
	mass    float64
	com     Vec
	inertia Mat
}

func (s solid) scaled(f float64) solid {
	s.mass *= f
	for i := range 3 {
		for j := range 3 {
			s.inertia[i][j] *= f
		}
	}
	return s
}

func (s solid) placed(p Pose) solid {
	s.com = add(p.Pos, rotate(p.Quat, s.com))
	s.inertia = turn(p.Quat, s.inertia)
	return s
}

func merge(parts []solid) solid {
	if len(parts) == 1 {
		return parts[0]
	}
	var out solid
	for _, p := range parts {
		out.mass += p.mass
		out.com = add(out.com, scale(p.com, p.mass))
	}
	if out.mass == 0 {
		return solid{}
	}
	out.com = scale(out.com, 1/out.mass)
	for _, p := range parts {
		m := shift(p.inertia, p.mass, sub(p.com, out.com))
		for i := range 3 {
			for j := range 3 {
				out.inertia[i][j] += m[i][j]
			}
		}
	}
	return out
}

// solid measures a shape at density 1 in its own frame.
func (g *Geom) solid() (solid, error) {
	switch g.Type {
	case "box":
		a, b, c := g.Size[0], g.Size[1], g.Size[2]
		m := 8 * a * b * c
		return solid{mass: m, inertia: diag(Vec{m / 3 * (b*b + c*c), m / 3 * (a*a + c*c), m / 3 * (a*a + b*b)})}, nil
	case "sphere":
		r := g.Size[0]
		m := 4.0 / 3 * math.Pi * r * r * r
		i := 0.4 * m * r * r
		return solid{mass: m, inertia: diag(Vec{i, i, i})}, nil
	case "ellipsoid":
		a, b, c := g.Size[0], g.Size[1], g.Size[2]
		m := 4.0 / 3 * math.Pi * a * b * c
		return solid{mass: m, inertia: diag(Vec{m / 5 * (b*b + c*c), m / 5 * (a*a + c*c), m / 5 * (a*a + b*b)})}, nil
	case "cylinder":
		r, h := g.Size[0], 2*g.Size[1]
		m := math.Pi * r * r * h
		i := m * (3*r*r + h*h) / 12
		return solid{mass: m, inertia: diag(Vec{i, i, m * r * r / 2})}, nil
	case "capsule":
		r, h := g.Size[0], 2*g.Size[1]
		mc, ms := math.Pi*r*r*h, 4.0/3*math.Pi*r*r*r
		i := mc*(h*h/12+r*r/4) + ms*(0.4*r*r+h*h/4+3*h*r/8)
		return solid{mass: mc + ms, inertia: diag(Vec{i, i, mc*r*r/2 + ms*0.4*r*r})}, nil
	case "mesh":
		if g.Mesh == nil {
			return solid{}, fmt.Errorf("the mesh %s could not be read", g.File)
		}
		return g.Mesh.solid(g.Scale)
	}
	return solid{}, fmt.Errorf("a %s has no volume", g.Type)
}
