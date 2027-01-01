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

// Issue is one finding, with what to do about it. Missing marks a value that
// neither the files nor the experiment give, as opposed to one that is wrong.
type Issue struct {
	Severity string `json:"severity"`
	Where    string `json:"where"`
	Message  string `json:"message"`
	Fix      string `json:"fix,omitempty"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Missing  bool   `json:"missing,omitempty"`
}

// Issues is a list of findings.
type Issues []Issue

// maxIssues bounds the findings of each severity, so that many small ones
// cannot push an error off the list.
const maxIssues = 300

func (l *Issues) add(i Issue) {
	n := l.Count(i.Severity)
	if n == maxIssues {
		i = Issue{Severity: i.Severity, Where: "check", Message: fmt.Sprintf("more than %d findings of this kind; the rest are not listed", maxIssues)}
	}
	if n <= maxIssues {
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
	found  map[string]string // mesh references already looked up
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
	// Volume of the shapes that the mass was compared with, in m^3; 0 when
	// unknown.
	Volume float64
	// NoGravity marks a link that the file exempts from gravity.
	NoGravity bool
	// Welded marks a root that the file or the experiment fixes to the world.
	Welded bool

	// Undeclared names the shapes whose mass would come from a solver's
	// default density.
	Undeclared []string

	massless bool  // declared to have no mass
	node     *node // the element it was read from; nil for an object of the experiment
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

// At is the file and line of the body's element.
func (b *Body) At() (string, int) { return b.node.at() }

// At is the file and line of the joint's element.
func (j *Joint) At() (string, int) { return j.node.at() }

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

// Position reads a position of the joint: a number in rad or m, or text with a
// unit.
func (j *Joint) Position(v any) (float64, error) {
	return new(compiler).quantity(v, jointUnits(j).pos)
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

// groups gives, for each body, the one that it is rigidly attached to: the
// nearest one with a joint of its own, or -1 for the world.
func (r *Robot) groups() []int {
	out := make([]int, len(r.Bodies))
	for i, b := range r.Bodies {
		switch {
		case len(b.Joints) > 0:
			out[i] = i
		case b.Parent >= 0:
			out[i] = out[b.Parent]
		default:
			out[i] = -1
		}
	}
	return out
}

// Follow adds the positions of mimic joints to q, which gives the others.
// Joints that follow each other in a circle are left out (checkJoints reports
// them).
func (r *Robot) Follow(q map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for k, v := range q {
		out[k] = v
	}
	lead := map[string]*Joint{}
	for _, j := range r.Movable() {
		lead[j.Name] = j
	}
	for _, j := range r.Movable() {
		if j.Mimic == nil {
			continue
		}
		// q = k*x + c along the chain of leaders.
		k, c, x := 1.0, 0.0, j
		for n := 0; x != nil && x.Mimic != nil; n++ {
			if n > len(lead) {
				x = nil
				break
			}
			c += k * x.Mimic.Offset
			k *= x.Mimic.Multiplier
			x = lead[x.Mimic.Joint]
		}
		if x == nil {
			continue
		}
		at, ok := q[x.Name]
		if !ok {
			at = x.Ref
		}
		out[j.Name] = k*at + c
	}
	return out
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

// Composite adds up the known masses in the given poses: the total, its centre
// and its inertia about that centre, in world axes. whole is false when a body
// that has a mass lacks its inertia, which then counts as a point.
func (r *Robot) Composite(poses []Pose) (mass float64, com Vec, inertia Mat, whole bool) {
	var parts []solid
	whole = true
	for i, b := range r.Bodies {
		if b.Mass == nil || !(*b.Mass > 0) {
			continue
		}
		s := solid{mass: *b.Mass, com: b.COM}
		if b.Inertia != nil {
			s.inertia = *b.Inertia
		} else {
			whole = false
		}
		parts = append(parts, s.placed(poses[i]))
	}
	if len(parts) == 0 {
		return 0, com, inertia, false
	}
	s := merge(parts)
	return s.mass, s.com, s.inertia, whole
}

// Place returns the placement, keeping what is absent from def.
func (b BodyPose) Place(def Pose) Pose { return b.pose(def) }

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

// note records a finding about the model file.
func (r *Robot) note(severity string, n *node, where, fix, format string, a ...any) {
	r.Issues.add(r.issue(severity, n, where, fix, format, a...))
}

func (r *Robot) issue(severity string, n *node, where, fix, format string, a ...any) Issue {
	i := Issue{Severity: severity, Where: where, Message: fmt.Sprintf(format, a...), Fix: fix, File: r.File}
	if n != nil {
		i.Line = n.Line
		if n.File != "" { // an included file
			i.File = n.File
		}
	}
	return i
}

// lacks records a value that the model needs and does not give.
func (r *Robot) lacks(severity string, n *node, where, fix, format string, a ...any) {
	i := r.issue(severity, n, where, fix, format, a...)
	i.Missing = true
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
		return nil, fmt.Errorf("the mesh %s %w: %w", file, errUnreadable, err)
	}
	m, err := readMesh(file, data)
	if err != nil {
		return nil, fmt.Errorf("the mesh %s: %w", file, err)
	}
	r.meshes[file] = m
	return m, nil
}

// checkInertials flags missing and impossible masses and inertias, one finding
// for each body at most says that something is missing. It runs after the
// experiment's assumptions are applied.
func (r *Robot) checkInertials() {
	fixAssume := "add an <inertial> with the mass and inertia to the model, or declare them under \"assume\" in the experiment"
	groups := r.groups()
	// A joint needs inertia behind it, which a rigidly attached child can give.
	carried := make([]bool, len(r.Bodies))
	for k, c := range r.Bodies {
		if g := groups[k]; g >= 0 && g != k && c.Mass != nil && *c.Mass > 0 && c.Inertia != nil {
			carried[g] = true
		}
	}
	for i, b := range r.Bodies {
		where := "body " + b.Name
		moves := groups[i] >= 0
		own := len(b.Joints) > 0
		sev := Error
		if !moves {
			sev = Warning // nothing depends on it
		}
		missing := func(severity, fix, format string, a ...any) {
			if slices.ContainsFunc(r.Issues, func(i Issue) bool { return i.Missing && i.Severity == Error && i.Where == where }) {
				return // the reader has said what is missing
			}
			r.lacks(severity, b.node, where, fix, format, a...)
		}
		switch {
		case b.Mass != nil && *b.Mass < 0:
			r.noteBody(Error, b, where, "", "has a negative mass, %s kg", num(*b.Mass))
			continue
		case b.Mass != nil && *b.Mass > 0 && b.Inertia == nil:
			missing(sev, fixAssume, "has a mass but no inertia, which decides how it turns")
			continue
		case b.Mass != nil && *b.Mass > 0:
			r.checkInertia(b, where, sev)
			r.checkPlausible(b, where)
			continue
		case b.Inertia != nil && *b.Inertia != (Mat{}):
			missing(sev, "give the mass that the inertia belongs to", "has an inertia but no mass")
			continue
		case !moves:
			if b.Parent < 0 && !b.Welded && len(r.Movable()) > 0 && r.Format != "mjcf" {
				r.noteBody(Note, b, where, "set model.fixed_base to true in an experiment, or give it a mass and inertia", "is the base and has no mass, so it can only stand still")
			}
			continue
		case len(b.Undeclared) > 0:
			missing(Error, "give mass or density on the geoms, an <inertial>, or a mass or material under \"assume\" in the experiment",
				"its mass would come from MuJoCo's default density of 1000 kg/m^3 (no mass or density on %s)", clip(strings.Join(b.Undeclared, ", "), 200))
			continue
		}
		// From here on the body moves and has no mass.
		switch {
		case b.massless && !own:
		case own && !carried[i] && b.Joints[0].Type == "free" && b.Parent < 0 && r.Format != "mjcf":
			missing(Error, fixAssume+"; set model.fixed_base to true if it is bolted down", "floats freely but has no mass and inertia, so its motion is undetermined")
		case own && !carried[i]:
			missing(Error, fixAssume, "moves but has no mass and inertia, so its motion is undetermined")
		case own && len(b.Geoms) > 0 && !b.massless:
			missing(Error, fixAssume, "has a shape but no mass; say so (mass 0) if the mass is counted in the link attached to it")
		case own:
		case len(b.Geoms) > 0:
			missing(Error, fixAssume+"; mass 0 is allowed for a rigidly attached link whose mass is counted elsewhere", "has a shape and moves with the model but has no mass")
		default:
			r.noteBody(Note, b, where, "", "has no shape and no mass; read as a coordinate frame")
		}
	}
}

func (r *Robot) noteBody(severity string, b *Body, where, fix, format string, a ...any) {
	r.note(severity, b.node, where, fix, format, a...)
}

// minInertia is the smallest mass or principal inertia MuJoCo accepts.
const minInertia = 1e-15

// checkInertia looks for inertias that no body can have.
func (r *Robot) checkInertia(b *Body, where, sev string) {
	e, _ := eigen(*b.Inertia)
	lo, hi := min(e[0], e[1], e[2]), max(e[0], e[1], e[2])
	mid := e[0] + e[1] + e[2] - lo - hi
	text := fmt.Sprintf("principal values %.4g, %.4g, %.4g kg*m^2", lo, mid, hi)
	switch {
	case !(lo > minInertia):
		r.noteBody(sev, b, where, "recompute the inertia in the CAD program; check the signs of ixy, ixz and iyz", "the inertia is not positive definite (%s); no real body has it", text)
	case hi > (lo+mid)*(1+1e-6):
		r.noteBody(sev, b, where, "recompute the inertia about the centre of mass in the CAD program", "the inertia breaks the triangle inequality (%s: the largest must not exceed the sum of the other two); no real body has it", text)
	default:
		// The largest radius of gyration cannot exceed the size of the body.
		if size := b.extent(); size > 0 {
			if g := math.Sqrt(hi / *b.Mass); g > 3*size {
				r.noteBody(Warning, b, where, "check the units of the inertia (kg*m^2) and of the mass (kg)", "the inertia is far too large for its shape: radius of gyration %.3g m, shape within %.3g m of the centre of mass", g, size)
			} else if g < size/300 {
				r.noteBody(Warning, b, where, "check the units of the inertia (kg*m^2) and of the mass (kg)", "the inertia is far too small for its shape: radius of gyration %.3g m, shape up to %.3g m from the centre of mass", g, size)
			}
		}
	}
}

// Densities outside this range, in kg/m^3, belong to no solid part: osmium,
// the densest element, has 22590, and a hollow or foam part rarely less than
// 5 over the volume of its outline.
const minDensity, maxDensity = 5, 22600

// checkPlausible compares the mass with the volume of the shapes, and the
// centre of mass with where they are. Both catch wrong units.
func (r *Robot) checkPlausible(b *Body, where string) {
	fix := "check the units of the mass (kg) and of the shapes (m), and the scale of meshes"
	if v, _, _, err := b.massOf(1); err == nil && v > 0 {
		b.Volume = v
		if d := *b.Mass / v; d > maxDensity {
			r.noteBody(Warning, b, where, fix, "its mass is out of proportion to its shapes: %.4g kg in %.4g m^3 is %.4g kg/m^3, and osmium, the densest element, has 22590", *b.Mass, v, d)
		} else if d < minDensity {
			r.noteBody(Warning, b, where, fix, "its mass is out of proportion to its shapes: %.4g kg in %.4g m^3 is only %.3g kg/m^3", *b.Mass, v, d)
		}
	}
	if lo, hi, ok := b.bounds(); ok {
		out := Vec{}
		for k := range out {
			out[k] = max(lo[k]-b.COM[k], b.COM[k]-hi[k], 0)
		}
		if size := norm(sub(hi, lo)); norm(out) > size {
			r.noteBody(Warning, b, where, "check the unit (m) and the frame of the centre of mass", "its centre of mass is %.3g m outside its shapes, which are %.3g m across", norm(out), size)
		}
	}
}

// bounds is a box around the body's shapes in its own frame. ok is false when
// it has none or one of them has no known size.
func (b *Body) bounds() (lo, hi Vec, ok bool) {
	for i, g := range b.Geoms {
		var half, mid Vec
		switch g.Type {
		case "box", "ellipsoid":
			half = Vec{g.Size[0], g.Size[1], g.Size[2]}
		case "sphere":
			half = Vec{g.Size[0], g.Size[0], g.Size[0]}
		case "capsule":
			half = Vec{g.Size[0], g.Size[0], g.Size[0] + g.Size[1]}
		case "cylinder":
			half = Vec{g.Size[0], g.Size[0], g.Size[1]}
		case "mesh":
			if g.Mesh == nil {
				return lo, hi, false
			}
			for k := range 3 {
				half[k] = math.Abs(g.Mesh.hi[k]-g.Mesh.lo[k]) / 2 * math.Abs(g.Scale[k])
				mid[k] = (g.Mesh.hi[k] + g.Mesh.lo[k]) / 2 * g.Scale[k]
			}
		default:
			return lo, hi, false
		}
		m := toMat(g.Pose.Quat)
		at := add(g.Pose.Pos, rotate(g.Pose.Quat, mid))
		for k := range 3 {
			h := math.Abs(m[k][0])*half[0] + math.Abs(m[k][1])*half[1] + math.Abs(m[k][2])*half[2]
			if i == 0 {
				lo[k], hi[k] = at[k]-h, at[k]+h
			} else {
				lo[k], hi[k] = min(lo[k], at[k]-h), max(hi[k], at[k]+h)
			}
		}
	}
	return lo, hi, len(b.Geoms) > 0
}

// extent is how far the body's shapes reach from its centre of mass, at most,
// or 0 when that is unknown.
func (b *Body) extent() float64 {
	lo, hi, ok := b.bounds()
	if !ok {
		return 0
	}
	var far Vec
	for k := range far {
		far[k] = max(math.Abs(lo[k]-b.COM[k]), math.Abs(hi[k]-b.COM[k]))
	}
	return norm(far)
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

// Solid is a mass with its centre and its inertia about that centre, in the
// body's axes.
type Solid struct {
	Mass    float64
	COM     Vec
	Inertia Mat
}

// Measure works out what the body would weigh if its shapes were filled with
// density. It changes nothing: whoever wants the values has to declare them.
// from says which shapes were measured.
func (b *Body) Measure(density float64) (s Solid, from string, err error) {
	from = "collision shapes"
	if !b.collides() {
		from = "visual shapes"
	}
	m, com, i, err := b.massOf(density)
	return Solid{m, com, i}, from, err
}

func (b *Body) collides() bool {
	return slices.ContainsFunc(b.Geoms, func(g *Geom) bool { return g.Role != "visual" })
}

// Principal is the diagonal inertia of the body and its axes.
func (b *Body) Principal() (Vec, Quat) {
	if b.Inertia == nil {
		return Vec{}, identity
	}
	return principal(*b.Inertia)
}

// massOf integrates density over the collision shapes of b, or over its
// visual shapes when it has no others.
func (b *Body) massOf(density float64) (mass float64, com Vec, inertia Mat, err error) {
	collides := b.collides()
	var parts []solid
	for _, g := range b.Geoms {
		if collides && g.Role == "visual" {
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
