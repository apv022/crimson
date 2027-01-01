package model

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"
)

// errSeen marks a file whose problem has already been reported.
var errSeen = errors.New("already reported")

const maxMeshTriangles = 1_000_000

// muJoCoFaces is the most faces MuJoCo accepts in an STL file.
const muJoCoFaces = 200_000

// Mesh is a triangle surface with shared vertices, in the units of its file.
type Mesh struct {
	Points []Vec
	Tris   [][3]int
	Text   bool // an ASCII STL, which MuJoCo does not read
}

// readMesh reads STL and OBJ. Other kinds are named, never half read.
func readMesh(file string, data []byte) (*Mesh, error) {
	if len(data) > maxMeshBytes {
		return nil, fmt.Errorf("is larger than %d MB", maxMeshBytes>>20)
	}
	switch ext := strings.ToLower(path.Ext(file)); ext {
	case ".stl":
		return readSTL(data)
	case ".obj":
		return readOBJ(data)
	case ".dae":
		return nil, errors.New("COLLADA (.dae) is not supported; export it as STL or OBJ")
	case ".step", ".stp", ".iges", ".igs", ".brep", ".fcstd":
		return nil, fmt.Errorf("a CAD file (%s) has no triangles; export the part as STL", ext)
	default:
		return nil, fmt.Errorf("meshes of kind %q are not supported; use STL or OBJ", clip(ext, 20))
	}
}

type welder struct {
	m     *Mesh
	index map[Vec]int
}

func (w *welder) id(v Vec) (int, error) {
	for k := range v {
		if math.IsNaN(v[k]) || math.IsInf(v[k], 0) {
			return 0, errors.New("has a coordinate that is not finite")
		}
		v[k] += 0
	}
	id, ok := w.index[v]
	if !ok {
		id = len(w.m.Points)
		w.index[v] = id
		w.m.Points = append(w.m.Points, v)
	}
	return id, nil
}

func (w *welder) tri(t [3]Vec) error {
	var ids [3]int
	for i := range t {
		id, err := w.id(t[i])
		if err != nil {
			return err
		}
		ids[i] = id
	}
	if ids[0] != ids[1] && ids[1] != ids[2] && ids[0] != ids[2] {
		if len(w.m.Tris) >= maxMeshTriangles {
			return fmt.Errorf("has more than %d triangles", maxMeshTriangles)
		}
		w.m.Tris = append(w.m.Tris, ids)
	}
	return nil
}

func readSTL(data []byte) (*Mesh, error) {
	w := &welder{&Mesh{}, map[Vec]int{}}
	if len(data) >= 84 {
		n := int64(binary.LittleEndian.Uint32(data[80:]))
		if 84+50*n == int64(len(data)) {
			if n > maxMeshTriangles {
				return nil, fmt.Errorf("has more than %d triangles", maxMeshTriangles)
			}
			for i := range int(n) {
				rec := data[84+50*i+12:]
				var t [3]Vec
				for j := range 9 {
					t[j/3][j%3] = float64(math.Float32frombits(binary.LittleEndian.Uint32(rec[4*j:])))
				}
				if err := w.tri(t); err != nil {
					return nil, err
				}
			}
			return w.m, w.m.check()
		}
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data[:min(len(data), 512)]), []byte("solid")) {
		return nil, errors.New("is not an STL file: neither a whole binary file nor text starting with \"solid\"")
	}
	w.m.Text = true
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var t [3]Vec
	n, line := 0, 0
	for sc.Scan() {
		line++
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "vertex":
			if len(f) != 4 || n == 3 {
				return nil, fmt.Errorf("line %d: bad vertex", line)
			}
			for k := range 3 {
				v, err := strconv.ParseFloat(f[k+1], 64)
				if err != nil {
					return nil, fmt.Errorf("line %d: bad number", line)
				}
				t[n][k] = v
			}
			n++
		case "endloop":
			if n != 3 {
				return nil, fmt.Errorf("line %d: a facet needs three vertices", line)
			}
			if err := w.tri(t); err != nil {
				return nil, err
			}
			n = 0
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if n != 0 {
		return nil, errors.New("is cut short")
	}
	return w.m, w.m.check()
}

// readOBJ reads the vertices and faces of a Wavefront file. Materials,
// normals and texture coordinates are skipped; curves are refused.
func readOBJ(data []byte) (*Mesh, error) {
	m := &Mesh{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	line := 0
	for sc.Scan() {
		line++
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "v":
			if len(f) < 4 {
				return nil, fmt.Errorf("line %d: a vertex needs three numbers", line)
			}
			var v Vec
			for k := range 3 {
				x, err := strconv.ParseFloat(f[k+1], 64)
				if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
					return nil, fmt.Errorf("line %d: bad number", line)
				}
				v[k] = x
			}
			m.Points = append(m.Points, v)
		case "f":
			if len(f) < 4 {
				return nil, fmt.Errorf("line %d: a face needs three vertices", line)
			}
			ids := make([]int, 0, len(f)-1)
			for _, s := range f[1:] {
				s, _, _ = strings.Cut(s, "/")
				i, err := strconv.Atoi(s)
				if i < 0 {
					i += len(m.Points) + 1
				}
				if err != nil || i < 1 || i > len(m.Points) {
					return nil, fmt.Errorf("line %d: a face names a vertex that does not exist", line)
				}
				ids = append(ids, i-1)
			}
			for i := 1; i+1 < len(ids); i++ {
				if len(m.Tris) >= maxMeshTriangles {
					return nil, fmt.Errorf("has more than %d triangles", maxMeshTriangles)
				}
				m.Tris = append(m.Tris, [3]int{ids[0], ids[i], ids[i+1]})
			}
		case "curv", "surf":
			return nil, fmt.Errorf("line %d: free-form curves and surfaces are not supported", line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return m, m.check()
}

func (m *Mesh) check() error {
	if len(m.Tris) == 0 {
		return errors.New("has no triangles")
	}
	return nil
}

// closed reports whether every edge joins two triangles in opposite
// directions, without which a volume means nothing.
func (m *Mesh) closed() bool {
	edges := map[[2]Vec]int{}
	for _, t := range m.Tris {
		for i := range 3 {
			a, b := m.Points[t[i]], m.Points[t[(i+1)%3]]
			edges[[2]Vec{a, b}]++
			edges[[2]Vec{b, a}]--
		}
	}
	for _, n := range edges {
		if n != 0 {
			return false
		}
	}
	return true
}

// flat reports whether all points lie in one plane, which has no convex hull.
func (m *Mesh) flat() bool {
	o := m.Points[m.Tris[0][0]]
	var size float64
	for _, p := range m.Points {
		size = max(size, norm(sub(p, o)))
	}
	var n Vec
	for _, t := range m.Tris {
		c := cross(sub(m.Points[t[1]], m.Points[t[0]]), sub(m.Points[t[2]], m.Points[t[0]]))
		if norm(c) > norm(n) {
			n = c
		}
	}
	n, ok := unit(n)
	if !ok {
		return true
	}
	for _, t := range m.Tris {
		for _, i := range t {
			if math.Abs(dot(sub(m.Points[i], o), n)) > 1e-9*size {
				return false
			}
		}
	}
	return true
}

// solid integrates a closed mesh at density 1, scaled.
func (m *Mesh) solid(s Vec) (solid, error) {
	if !m.closed() {
		return solid{}, errors.New("its mesh is not closed, so it has no volume")
	}
	o := m.Points[m.Tris[0][0]]
	at := func(i int) Vec {
		p := sub(m.Points[i], o)
		return Vec{p[0] * s[0], p[1] * s[1], p[2] * s[2]}
	}
	var vol float64
	var first Vec
	var second Mat
	for _, t := range m.Tris {
		q := [3]Vec{at(t[0]), at(t[1]), at(t[2])}
		v := dot(q[0], cross(q[1], q[2])) / 6
		vol += v
		sum := add(add(q[0], q[1]), q[2])
		first = add(first, scale(sum, v/4))
		for a := range 3 {
			for b := range 3 {
				second[a][b] += v / 20 * (sum[a]*sum[b] + q[0][a]*q[0][b] + q[1][a]*q[1][b] + q[2][a]*q[2][b])
			}
		}
	}
	if vol < 0 { // triangles facing inwards, or a mirrored scale
		vol, first = -vol, scale(first, -1)
		for a := range 3 {
			for b := range 3 {
				second[a][b] = -second[a][b]
			}
		}
	}
	if !(vol > 0) {
		return solid{}, errors.New("its mesh has no volume")
	}
	c := scale(first, 1/vol)
	var i Mat
	for a := range 3 {
		for b := range 3 {
			i[a][b] = -(second[a][b] - vol*c[a]*c[b])
		}
	}
	tr := -(i[0][0] + i[1][1] + i[2][2])
	for a := range 3 {
		i[a][a] += tr
	}
	return solid{vol, add(c, Vec{o[0] * s[0], o[1] * s[1], o[2] * s[2]}), i}, nil
}
