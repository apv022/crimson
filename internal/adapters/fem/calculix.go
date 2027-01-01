package fem

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	tools.Define(tools.Def{
		ID: "calculix", Name: "CalculiX", Domain: "fem", Env: "CRIMSON_CCX", Binaries: []string{"ccx"},
		VersionArgs: []string{"-v"}, VersionRe: `Version (\S+)`,
		License: "GPL-2.0-only", Homepage: "https://www.calculix.de/",
		Install: map[string]string{"apt": "calculix-ccx", "other": "Arch: calculix-ccx from the AUR"},
	})
}

// deck builds a CalculiX input file in mm, N, tonne, s and MPa. Everything in
// it is a keyword from this file or a number, so it cannot carry text from a
// user (*INCLUDE and *USER cards read other files).
type deck struct{ bytes.Buffer }

func (d *deck) line(format string, a ...any) { fmt.Fprintf(d, format+"\n", a...) }

func (d *deck) mesh(m *Mesh) {
	d.line("*NODE, NSET=NALL")
	for i, p := range m.Nodes {
		d.line("%d, %.12g, %.12g, %.12g", i+1, p[0], p[1], p[2])
	}
	kind := "C3D4"
	if len(m.Tets[0]) == 10 {
		kind = "C3D10"
	}
	d.line("*ELEMENT, TYPE=%s, ELSET=EALL", kind)
	for i, t := range m.Tets {
		fmt.Fprintf(d, "%d", i+1)
		for k := range t {
			n := t[k]
			// CalculiX has the last two mid-side nodes the other way round.
			switch k {
			case 8:
				n = t[9]
			case 9:
				n = t[8]
			}
			fmt.Fprintf(d, ", %d", n+1)
		}
		d.WriteByte('\n')
	}
}

func (d *deck) nodeSet(name string, nodes []int) {
	d.line("*NSET, NSET=%s", name)
	for i, n := range nodes {
		sep := ","
		if i%12 == 11 || i == len(nodes)-1 {
			sep = "\n"
		}
		fmt.Fprintf(d, "%d%s", n+1, sep)
	}
}

// solveCCX runs the deck and returns the last result blocks of the .frd file
// and the tables of the .dat file.
func solveCCX(ctx context.Context, env *op.Env, d *deck, nodes int) (map[string][][]float64, []datTotal, []string, error) {
	t, err := env.Tool("calculix")
	if err != nil {
		return nil, nil, nil, err
	}
	if _, err := env.Write("job.inp", d.Bytes()); err != nil {
		return nil, nil, nil, err
	}
	var problems, warnings []string
	take := 0
	sink := lineSink(func(l string) {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "*ERROR"):
			take = 3
		case l == "" || strings.HasPrefix(l, "*INFO"):
			take = 0
		case strings.HasPrefix(l, "*WARNING"):
			take = 0
			if len(warnings) < 10 {
				warnings = append(warnings, "CalculiX: "+l)
			}
		}
		if take > 0 && len(problems) < 12 {
			problems = append(problems, l)
			take--
		}
	})
	// One thread: with several, CalculiX 2.21 here sometimes returned reaction
	// forces that did not balance the loads at all.
	_, err = env.Exec(ctx, t, sandbox.Cmd{Args: []string{"-i", "job"}, Stdout: sink, Stderr: sink, Env: []string{
		"OMP_NUM_THREADS=1", "NUMBER_OF_CPUS=1", "CCX_NPROC_EQUATION_SOLVER=1", "CCX_NPROC_STIFFNESS=1", "CCX_NPROC_RESULTS=1"}})
	if ctx.Err() != nil {
		return nil, nil, nil, err
	}
	if len(problems) > 0 {
		return nil, nil, warnings, errors.New("CalculiX: " + strings.Join(problems, " "))
	}
	if err != nil {
		return nil, nil, warnings, err
	}
	data, err := env.Read("job.frd", maxMeshBytes)
	if err != nil {
		return nil, nil, warnings, fmt.Errorf("CalculiX wrote no results: %w", err)
	}
	blocks, err := parseFRD(data, nodes)
	if err != nil {
		return nil, nil, warnings, err
	}
	dat, err := env.Read("job.dat", maxMeshBytes)
	if err != nil {
		return nil, nil, warnings, fmt.Errorf("CalculiX wrote no reaction table: %w", err)
	}
	return blocks, parseTotals(dat), warnings, nil
}

// parseFRD reads the node result blocks of an ASCII .frd file: fixed columns,
// 10 for the node and 12 per value, up to six values a line.
func parseFRD(data []byte, nodes int) (map[string][][]float64, error) {
	out := map[string][][]float64{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	name := ""
	comps := 0
	var cur [][]float64
	for sc.Scan() {
		l := sc.Text()
		if len(l) < 3 {
			continue
		}
		switch l[:3] {
		case " -4":
			f := strings.Fields(l)
			if len(f) < 3 {
				return nil, errors.New("job.frd: bad block header")
			}
			name, comps = f[1], 0
			cur = make([][]float64, nodes)
		case " -5":
			// The last component of a vector is an "ALL" entry with no values.
			if f := strings.Fields(l); len(f) > 1 && f[1] != "ALL" {
				comps++
			}
		case " -1":
			if name == "" {
				continue // node coordinates and elements
			}
			if len(l) < 13 {
				return nil, errors.New("job.frd: short line")
			}
			n, err := strconv.Atoi(strings.TrimSpace(l[3:13]))
			if err != nil || n < 1 || n > nodes {
				return nil, errors.New("job.frd: bad node number")
			}
			vals := make([]float64, 0, comps)
			for i := 13; i+12 <= len(l) && len(vals) < comps; i += 12 {
				v, err := strconv.ParseFloat(strings.TrimSpace(l[i:i+12]), 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, fmt.Errorf("the %s result is not finite; the model may be free to move or badly shaped", name)
				}
				vals = append(vals, v)
			}
			if len(vals) != comps {
				return nil, errors.New("job.frd: missing values")
			}
			cur[n-1] = vals
		case " -3":
			if name != "" {
				for i, v := range cur {
					if v == nil {
						return nil, fmt.Errorf("job.frd: no %s value for node %d", name, i+1)
					}
				}
				out[name] = cur
				name = ""
			}
		}
	}
	return out, sc.Err()
}

// datTotal is one "total" table of the .dat file.
type datTotal struct {
	Set    string
	Values []float64
}

// parseTotals reads the tables of *NODE PRINT, TOTALS=ONLY.
func parseTotals(data []byte) []datTotal {
	var out []datTotal
	set := ""
	for l := range strings.Lines(string(data)) {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "total ") {
			f := strings.Fields(l)
			for i, w := range f {
				if w == "set" && i+1 < len(f) {
					set = f[i+1]
				}
			}
			continue
		}
		if set == "" || l == "" {
			continue
		}
		t := datTotal{Set: set}
		for _, w := range strings.Fields(l) {
			v, err := strconv.ParseFloat(w, 64)
			if err != nil {
				t.Values = nil
				break
			}
			t.Values = append(t.Values, v)
		}
		if t.Values != nil {
			out = append(out, t)
		}
		set = ""
	}
	return out
}

func vonMises(s []float64) float64 {
	xx, yy, zz, xy, yz, zx := s[0], s[1], s[2], s[3], s[4], s[5]
	return math.Sqrt(0.5*((xx-yy)*(xx-yy)+(yy-zz)*(yy-zz)+(zz-xx)*(zz-xx)) + 3*(xy*xy+yz*yz+zx*zx))
}
