package cfd

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"strconv"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
)

// maxFoamFile bounds the mesh and field files this package reads itself.
const maxFoamFile = 96 << 20

var errBinary = errors.New("the file is not in ascii format")

// tokens splits OpenFOAM's dictionary syntax into words and punctuation.
type tokens struct {
	b []byte
	i int
}

func (t *tokens) next() string {
	for t.i < len(t.b) {
		c := t.b[t.i]
		switch {
		case c == ' ' || c == '\n' || c == '\t' || c == '\r':
			t.i++
		case c == '/' && t.i+1 < len(t.b) && t.b[t.i+1] == '/':
			for t.i < len(t.b) && t.b[t.i] != '\n' {
				t.i++
			}
		case c == '/' && t.i+1 < len(t.b) && t.b[t.i+1] == '*':
			t.i += 2
			for t.i+1 < len(t.b) && (t.b[t.i] != '*' || t.b[t.i+1] != '/') {
				t.i++
			}
			t.i = min(len(t.b), t.i+2)
		case punct(c):
			t.i++
			return string(c)
		case c == '"':
			s := t.i
			t.i++
			for t.i < len(t.b) && t.b[t.i] != '"' {
				t.i++
			}
			t.i = min(len(t.b), t.i+1)
			return string(t.b[s:t.i])
		default:
			s := t.i
			for t.i < len(t.b) {
				c := t.b[t.i]
				if c == ' ' || c == '\n' || c == '\t' || c == '\r' || punct(c) {
					break
				}
				t.i++
			}
			return string(t.b[s:t.i])
		}
	}
	return ""
}

func punct(c byte) bool {
	return c == '(' || c == ')' || c == '{' || c == '}' || c == ';' || c == '[' || c == ']'
}

func (t *tokens) expect(want string) error {
	if got := t.next(); got != want {
		return fmt.Errorf("expected %q, found %q", want, got)
	}
	return nil
}

func (t *tokens) float() (float64, error) { return strconv.ParseFloat(t.next(), 64) }

func (t *tokens) count(limit int) (int, error) {
	n, err := strconv.Atoi(t.next())
	if err != nil || n < 0 || n > limit {
		return 0, fmt.Errorf("bad list size")
	}
	return n, nil
}

// header skips the FoamFile block and refuses binary files.
func (t *tokens) header() error {
	start := t.i
	if t.next() != "FoamFile" {
		t.i = start
		return nil
	}
	if err := t.expect("{"); err != nil {
		return err
	}
	for {
		switch k := t.next(); k {
		case "}":
			return nil
		case "":
			return errors.New("unfinished FoamFile header")
		case "format":
			if t.next() == "binary" {
				return errBinary
			}
		}
	}
}

func openFoam(env *op.Env, rel string) (*tokens, error) {
	b, err := env.Read(rel, maxFoamFile)
	if err != nil {
		return nil, err
	}
	t := &tokens{b: b}
	if err := t.header(); err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	return t, nil
}

// maxList stops a damaged or hostile file from asking for absurd memory: an
// element takes at least two bytes of text.
func (t *tokens) maxList() int { return len(t.b)/2 + 1 }

// ints reads "N ( a b c ... )".
func (t *tokens) ints() ([]int, error) {
	n, err := t.count(t.maxList())
	if err != nil {
		return nil, err
	}
	if err := t.expect("("); err != nil {
		return nil, err
	}
	out := make([]int, n)
	for i := range out {
		if out[i], err = strconv.Atoi(t.next()); err != nil {
			return nil, err
		}
	}
	return out, t.expect(")")
}

// readField returns the cell values of a field with comp numbers per cell (1
// or 3), row by row. n is the number of cells, needed for uniform fields.
func readField(env *op.Env, rel string, comp, n int) ([]float64, error) {
	t, err := openFoam(env, rel)
	if err != nil {
		return nil, err
	}
	out, err := t.field(comp, n)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	return out, nil
}

func (t *tokens) field(comp, n int) ([]float64, error) {
	depth := 0
	for {
		k := t.next()
		switch k {
		case "":
			return nil, errors.New("no internalField")
		case "{", "(", "[":
			depth++
		case "}", ")", "]":
			depth--
		case "internalField":
			if depth != 0 {
				continue
			}
			return t.values(comp, n)
		}
	}
}

// values reads "uniform v" or "nonuniform List<T> n ( ... )".
func (t *tokens) values(comp, n int) ([]float64, error) {
	kind := t.next()
	if kind == "uniform" {
		v, err := t.value(comp)
		if err != nil {
			return nil, err
		}
		out := make([]float64, 0, n*comp)
		for range n {
			out = append(out, v...)
		}
		return out, nil
	}
	if kind != "nonuniform" {
		return nil, fmt.Errorf("unsupported field %q", kind)
	}
	want := map[int]string{1: "List<scalar>", 3: "List<vector>"}[comp]
	if got := t.next(); got != want {
		return nil, fmt.Errorf("expected %s, found %q", want, got)
	}
	m, err := t.count(t.maxList())
	if err != nil {
		return nil, err
	}
	if m != n {
		return nil, fmt.Errorf("%d values for %d cells", m, n)
	}
	out := make([]float64, 0, m*comp)
	switch t.next() {
	case "(":
		for range m {
			v, err := t.value(comp)
			if err != nil {
				return nil, err
			}
			out = append(out, v...)
		}
	case "{": // N{value}: all the same
		v, err := t.value(comp)
		if err != nil {
			return nil, err
		}
		for range m {
			out = append(out, v...)
		}
	default:
		return nil, errors.New("bad list")
	}
	return out, nil
}

// patchValues returns the "value" entry of one patch of a scalar field.
func patchValues(env *op.Env, rel, patch string, n int) ([]float64, error) {
	t, err := openFoam(env, rel)
	if err != nil {
		return nil, err
	}
	var at []string // the open braces' names
	prev := ""
	for {
		k := t.next()
		switch k {
		case "":
			return nil, fmt.Errorf("%s has no values on %s", rel, patch)
		case "{":
			at = append(at, prev)
		case "}":
			if len(at) > 0 {
				at = at[:len(at)-1]
			}
		case "value":
			if len(at) == 2 && at[0] == "boundaryField" && at[1] == patch {
				return t.values(1, n)
			}
		}
		prev = k
	}
}

func (t *tokens) value(comp int) ([]float64, error) {
	if comp == 1 {
		v, err := t.float()
		return []float64{v}, err
	}
	if err := t.expect("("); err != nil {
		return nil, err
	}
	out := make([]float64, comp)
	for i := range out {
		v, err := t.float()
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, t.expect(")")
}

// polyMesh is OpenFOAM's face-based mesh.
type polyMesh struct {
	points  [][3]float64
	faces   [][]int
	owner   []int
	neigh   []int
	patches []patch
	cells   int
}

type patch struct {
	name, kind   string
	start, count int
}

func readMesh(env *op.Env, dir string) (*polyMesh, error) {
	m := &polyMesh{}
	base := path.Join(dir, "constant", "polyMesh")
	read := func(name string, fn func(t *tokens) error) error {
		t, err := openFoam(env, path.Join(base, name))
		if err != nil {
			return err
		}
		if err := fn(t); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	err := errors.Join(
		read("points", func(t *tokens) error {
			n, err := t.count(t.maxList())
			if err != nil {
				return err
			}
			if err := t.expect("("); err != nil {
				return err
			}
			m.points = make([][3]float64, n)
			for i := range m.points {
				v, err := t.value(3)
				if err != nil {
					return err
				}
				m.points[i] = [3]float64(v)
			}
			return nil
		}),
		read("faces", func(t *tokens) error {
			n, err := t.count(t.maxList())
			if err != nil {
				return err
			}
			if err := t.expect("("); err != nil {
				return err
			}
			m.faces = make([][]int, n)
			for i := range m.faces {
				if m.faces[i], err = t.ints(); err != nil {
					return err
				}
			}
			return nil
		}),
		read("owner", func(t *tokens) (err error) { m.owner, err = t.ints(); return }),
		read("neighbour", func(t *tokens) (err error) { m.neigh, err = t.ints(); return }),
		read("boundary", func(t *tokens) error {
			n, err := t.count(t.maxList())
			if err != nil {
				return err
			}
			if err := t.expect("("); err != nil {
				return err
			}
			for range n {
				p := patch{name: t.next()}
				if err := t.expect("{"); err != nil {
					return err
				}
				for depth := 1; depth > 0; {
					switch t.next() {
					case "":
						return errors.New("unfinished patch")
					case "{":
						depth++
					case "}":
						depth--
					case "type":
						p.kind = t.next()
					case "nFaces":
						p.count, err = strconv.Atoi(t.next())
					case "startFace":
						p.start, err = strconv.Atoi(t.next())
					}
					if err != nil {
						return err
					}
				}
				m.patches = append(m.patches, p)
			}
			return nil
		}),
	)
	if err != nil {
		return nil, err
	}
	return m, m.validate()
}

// validate makes every index safe to use.
func (m *polyMesh) validate() error {
	if len(m.owner) != len(m.faces) || len(m.neigh) > len(m.faces) {
		return errors.New("the mesh files do not belong together")
	}
	for _, list := range [][]int{m.owner, m.neigh} {
		for _, c := range list {
			if c < 0 || c > len(m.faces) {
				return errors.New("the mesh has a cell number out of range")
			}
			m.cells = max(m.cells, c+1)
		}
	}
	for _, f := range m.faces {
		for _, p := range f {
			if p < 0 || p >= len(m.points) {
				return errors.New("the mesh has a point number out of range")
			}
		}
	}
	for _, p := range m.patches {
		if p.start < 0 || p.count < 0 || p.start > len(m.faces) || p.count > len(m.faces)-p.start {
			return fmt.Errorf("patch %q is out of range", p.name)
		}
	}
	return nil
}

// divergence is the largest net flux out of any cell.
func (m *polyMesh) divergence(phi, boundary []float64) float64 {
	sum := make([]float64, m.cells)
	for f, c := range m.owner {
		v := 0.0
		if f < len(m.neigh) {
			v = phi[f]
			sum[m.neigh[f]] -= v
		} else if b := f - len(m.neigh); b < len(boundary) {
			v = boundary[b]
		}
		sum[c] += v
	}
	worst := 0.0
	for _, s := range sum {
		worst = math.Max(worst, math.Abs(s))
	}
	return worst
}

// times lists the numbered result folders of a case, newest last.
func times(env *op.Env, dir string) ([]string, error) {
	abs, err := safepath.Resolve(env.Work, dir, false)
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, it := range items {
		if v, err := strconv.ParseFloat(it.Name(), 64); err == nil && it.IsDir() && !math.IsNaN(v) && !math.IsInf(v, 0) {
			out = append(out, it.Name())
		}
	}
	sortTimes(out)
	return out, nil
}

func exists(env *op.Env, rel string) bool {
	p, err := safepath.Resolve(env.Work, rel, false)
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return !errors.Is(err, fs.ErrNotExist) && err == nil
}
