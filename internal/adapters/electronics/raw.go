package electronics

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// rawPlot is one plot of an ngspice raw file.
type rawPlot struct {
	Name    string
	Complex bool
	Vars    []rawVar
	Data    [][]complex128 // per variable
}

type rawVar struct{ Name, Type string }

func (r *rawPlot) index(name string) int {
	for i, v := range r.Vars {
		if strings.EqualFold(v.Name, name) {
			return i
		}
	}
	return -1
}

func (r *rawPlot) get(name string) ([]complex128, error) {
	if i := r.index(name); i >= 0 {
		return r.Data[i], nil
	}
	return nil, fmt.Errorf("ngspice did not report %s", name)
}

// parseRaw reads every plot of a raw file, binary or ASCII, trusting none of
// its counts.
func parseRaw(b []byte) ([]*rawPlot, error) {
	var out []*rawPlot
	for len(bytes.TrimSpace(b)) > 0 {
		p, rest, err := parseRawPlot(b)
		if err != nil {
			return nil, fmt.Errorf("ngspice raw file: %w", err)
		}
		out = append(out, p)
		b = rest
		if len(out) > 1000 {
			return nil, errors.New("ngspice raw file: too many plots")
		}
	}
	if len(out) == 0 {
		return nil, errors.New("ngspice wrote no data")
	}
	return out, nil
}

func parseRawPlot(b []byte) (*rawPlot, []byte, error) {
	p := &rawPlot{}
	nv, np := -1, -1
	inVars := false
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return nil, nil, errors.New("the header is incomplete")
		}
		line := strings.TrimRight(string(b[:min(i, 4096)]), "\r")
		b = b[i+1:]
		if inVars && len(p.Vars) < nv {
			f := strings.Fields(line)
			if len(f) < 3 {
				return nil, nil, errors.New("bad variable line")
			}
			p.Vars = append(p.Vars, rawVar{f[1], f[2]})
			continue
		}
		key, val, _ := strings.Cut(line, ":")
		val = strings.TrimSpace(val)
		switch strings.ToLower(key) {
		case "plotname":
			p.Name = val
		case "flags":
			p.Complex = strings.Contains(strings.ToLower(val), "complex")
		case "no. variables":
			nv, _ = strconv.Atoi(val)
		case "no. points":
			np, _ = strconv.Atoi(val)
		case "variables":
			if nv < 1 || nv > 100_000 {
				return nil, nil, errors.New("bad variable count")
			}
			inVars = true
		case "binary", "values":
			width := 1
			if p.Complex {
				width = 2
			}
			if len(p.Vars) == 0 || np < 0 || np > len(b)/(len(p.Vars)*width) {
				return nil, nil, errors.New("the data is shorter than the header says")
			}
			p.Data = make([][]complex128, len(p.Vars))
			for i := range p.Data {
				p.Data[i] = make([]complex128, np)
			}
			if strings.EqualFold(key, "binary") {
				size := np * len(p.Vars) * width * 8
				if len(b) < size {
					return nil, nil, errors.New("the data is shorter than the header says")
				}
				at := func(k int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(b[k*8:])) }
				k := 0
				for i := range np {
					for v := range p.Vars {
						re, im := at(k), 0.0
						if p.Complex {
							im = at(k + 1)
						}
						k += width
						p.Data[v][i] = complex(re, im)
					}
				}
				return p, b[size:], nil
			}
			rest, err := asciiValues(p, np, b)
			return p, rest, err
		}
	}
}

func asciiValues(p *rawPlot, np int, b []byte) ([]byte, error) {
	next := func() (string, bool) {
		b = bytes.TrimLeft(b, " \t\r\n")
		i := bytes.IndexAny(b, " \t\r\n")
		if i < 0 {
			i = len(b)
		}
		s := string(b[:i])
		b = b[i:]
		return s, s != ""
	}
	for i := range np {
		if s, ok := next(); !ok || s != strconv.Itoa(i) {
			return nil, errors.New("bad point number")
		}
		for v := range p.Vars {
			s, _ := next()
			re, im, _ := strings.Cut(s, ",")
			x, err := strconv.ParseFloat(re, 64)
			if err != nil {
				return nil, errors.New("bad value")
			}
			y := 0.0
			if im != "" {
				if y, err = strconv.ParseFloat(im, 64); err != nil {
					return nil, errors.New("bad value")
				}
			}
			p.Data[v][i] = complex(x, y)
		}
	}
	return b, nil
}

func reals(c []complex128) []float64 {
	out := make([]float64, len(c))
	for i, v := range c {
		out[i] = real(v)
	}
	return out
}
