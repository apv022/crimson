package lab

import (
	"fmt"
	"math"

	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/model"
	"github.com/apv022/crimson/internal/op"
)

const (
	maxTriangles = 60_000 // of all meshes that are drawn, together
	maxShapes    = 5_000
)

// drawing builds a still scene (docs/LAB.md, Scene view).
type drawing struct {
	scene   *op.Scene
	shapes  int
	skipped int
	meshes  []meshUse
}

type meshUse struct {
	mesh  *model.Mesh
	scale model.Vec
	out   *op.Mesh
}

func newDrawing() *drawing {
	s := &op.Scene{Unit: "m", Time: jsonx.Floats{0}}
	s.Bodies = []op.SceneBody{{Name: "world", Pos: jsonx.Floats{0, 0, 0}, Quat: jsonx.Floats{1, 0, 0, 0}}}
	return &drawing{scene: s}
}

// world draws the ground and nothing that moves.
func (d *drawing) world(rep *model.Report) {
	if rep.Ground {
		d.scene.Bodies[0].Geoms = append(d.scene.Bodies[0].Geoms, op.SceneGeom{Type: "plane", Size: jsonx.Floats{0, 0}, Pos: jsonx.Floats{0, 0, 0}, Quat: jsonx.Floats{1, 0, 0, 0}, RGBA: jsonx.Floats{0.55, 0.57, 0.6, 1}, Role: "both"})
	}
}

func (d *drawing) robot(r *model.Robot, poses []model.Pose, q map[string]float64) {
	w := &d.scene.Bodies[0]
	w.Geoms = append(w.Geoms, d.geoms(r.World, model.Pose{Quat: model.Quat{1, 0, 0, 0}})...)
	for i, b := range r.Bodies {
		if b.Name == w.Name { // a URDF root link that is the world
			d.scene.Bodies[0].Geoms = append(d.scene.Bodies[0].Geoms, d.geoms(b.Geoms, poses[i])...)
			continue
		}
		parent := w.Name
		if b.Parent >= 0 {
			parent = r.Bodies[b.Parent].Name
		}
		d.body(b, parent, poses[i], q)
	}
}

func (d *drawing) objects(rep *model.Report) {
	for _, b := range rep.Objects {
		at := b.Pose
		if p, ok := rep.Initial.Bodies[b.Name]; ok {
			at = p.Place(at)
		}
		d.body(b, "world", at, nil)
	}
}

func (d *drawing) body(b *model.Body, parent string, at model.Pose, q map[string]float64) {
	s := op.SceneBody{Name: b.Name, Parent: parent, Pos: at.Pos[:], Quat: at.Quat[:], Info: map[string]string{}}
	if b.Mass != nil && *b.Mass > 0 {
		s.Mass, s.COM = jsonx.Float(*b.Mass), b.COM[:]
		if b.Inertia != nil {
			e, _ := b.Principal()
			s.Inertia = e[:]
		}
	}
	switch {
	case b.Info.MassSource != "":
		s.Info["mass"] = b.Info.MassSource
	case b.Mass == nil && len(b.Geoms) > 0:
		s.Info["mass"] = "not given"
	}
	if b.Info.Material != "" {
		s.Info["material"] = b.Info.Material
	}
	s.Geoms = d.geoms(b.Geoms, model.Pose{Quat: model.Quat{1, 0, 0, 0}})
	d.scene.Bodies = append(d.scene.Bodies, s)
	for _, j := range b.Joints {
		x := op.SceneJoint{Name: j.Name, Type: j.Type, Body: b.Name, Anchor: j.Pos[:], Axis: j.Axis[:]}
		if j.Type == "hinge" || j.Type == "slide" {
			v, ok := q[j.Name]
			if !ok {
				v = j.Ref
			}
			x.Q = jsonx.Floats{v}
			if j.Range != nil {
				x.Range = j.Range[:]
			}
			if j.Effort != nil {
				x.Limit = jsonx.Float(*j.Effort)
			}
		}
		d.scene.Joints = append(d.scene.Joints, x)
	}
}

func (d *drawing) geoms(list []*model.Geom, at model.Pose) []op.SceneGeom {
	visual := false
	for _, g := range list {
		visual = visual || g.Role == "visual"
	}
	var out []op.SceneGeom
	for _, g := range list {
		if g.Type == "hfield" || g.Type == "mesh" && g.Mesh == nil || d.shapes >= maxShapes {
			d.skipped++
			continue
		}
		d.shapes++
		p := at.Mul(g.Pose)
		s := op.SceneGeom{Type: g.Type, Size: g.Size, Pos: p.Pos[:], Quat: p.Quat[:], RGBA: g.RGBA, Role: g.Role}
		if len(s.RGBA) == 0 {
			s.RGBA = jsonx.Floats{0.7, 0.7, 0.72, 1}
		}
		if s.Role != "visual" { // as the recorded scene says it
			s.Role = "collision"
			if !visual {
				s.Role = "both"
			}
		}
		if g.Type == "mesh" {
			s.Size, s.Mesh = nil, &op.Mesh{Unit: "m"}
			d.meshes = append(d.meshes, meshUse{g.Mesh, g.Scale, s.Mesh})
		}
		out = append(out, s)
	}
	return out
}

// done fills in the meshes, with fewer triangles when there are many, and
// says what is not drawn.
func (d *drawing) done(res *op.Result) *op.Scene {
	total := 0
	for _, u := range d.meshes {
		total += len(u.mesh.Tris)
	}
	if total > maxTriangles {
		res.Warnings = append(res.Warnings, fmt.Sprintf("The meshes have %d triangles; the 3-D view draws a simplified version. Masses and volumes come from the full meshes.", total))
	}
	made := map[*model.Mesh]simple{}
	for _, u := range d.meshes {
		s, ok := made[u.mesh]
		if !ok {
			s = simple{u.mesh.Points, u.mesh.Tris}
			if total > maxTriangles {
				s = simplify(s, max(12, int(float64(len(s.tris))*maxTriangles/float64(total))))
			}
			made[u.mesh] = s
		}
		for _, p := range s.points {
			for k := range p {
				u.out.Positions = append(u.out.Positions, p[k]*u.scale[k])
			}
		}
		for _, t := range s.tris {
			u.out.Triangles = append(u.out.Triangles, t[0], t[1], t[2])
		}
	}
	if d.skipped > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s not drawn: height fields, meshes that cannot be read, or more than %d shapes.", plural(d.skipped, "shape is", "shapes are"), maxShapes))
	}
	return d.scene
}

type simple struct {
	points []model.Vec
	tris   [][3]int
}

// simplify merges the points of a mesh on a grid, made coarser until at most
// target triangles are left. For drawing only.
func simplify(m simple, target int) simple {
	lo, hi := m.points[0], m.points[0]
	for _, p := range m.points {
		for k := range p {
			lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
		}
	}
	span := max(hi[0]-lo[0], hi[1]-lo[1], hi[2]-lo[2])
	if !(span > 0) || math.IsInf(span, 0) {
		return simple{}
	}
	for cells := max(2, math.Sqrt(float64(target))); ; cells *= 0.7 {
		index, ids := map[[3]int]int{}, make([]int, len(m.points))
		out := simple{}
		for i, p := range m.points {
			var c [3]int
			for k := range p {
				c[k] = int((p[k] - lo[k]) / span * cells)
			}
			id, ok := index[c]
			if !ok {
				id = len(out.points)
				index[c] = id
				out.points = append(out.points, p)
			}
			ids[i] = id
		}
		seen := map[[3]int]bool{}
		for _, t := range m.tris {
			n := [3]int{ids[t[0]], ids[t[1]], ids[t[2]]}
			if n[0] == n[1] || n[1] == n[2] || n[0] == n[2] || seen[n] {
				continue
			}
			seen[n] = true
			out.tris = append(out.tris, n)
		}
		if len(out.tris) <= target || cells < 2 {
			return out
		}
	}
}
