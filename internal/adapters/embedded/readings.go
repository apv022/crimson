package embedded

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
)

// reading is one line received over the serial port.
type reading struct {
	at   float64 // seconds
	text string
}

// signal is one quantity printed again and again.
type signal struct {
	name, unit string
	t, v       []float64
}

const maxSignals = 12

var (
	pairRe   = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.]*)\s*[=:]\s*([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)([A-Za-z%°µ/]*)`)
	numberRe = regexp.MustCompile(`^[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?$`)
	splitRe  = regexp.MustCompile(`[\s,;]+`)
	nameRe   = regexp.MustCompile(`[^a-z0-9]+`)
)

func signalName(s string) string {
	s = strings.Trim(nameRe.ReplaceAllString(strings.ToLower(s), "_"), "_")
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		s = "value_" + s
	}
	return strings.TrimSuffix(s, "_")
}

// parse finds numbers in serial output: "name=1.5" or "name: 1.5V" pairs, or
// bare columns, named by a header line when there is one.
func parse(lines []reading) []*signal {
	var out []*signal
	byName := map[string]*signal{}
	add := func(name, unit string, at float64, text string) {
		v, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsInf(v, 0) {
			return
		}
		name = signalName(name)
		s := byName[name]
		if s == nil {
			if len(out) >= maxSignals {
				return
			}
			s = &signal{name: name, unit: unit}
			byName[name] = s
			out = append(out, s)
		}
		s.t, s.v = append(s.t, at), append(s.v, v)
	}
	var header []string
	for _, l := range lines {
		text := strings.TrimSpace(l.text)
		if pairs := pairRe.FindAllStringSubmatch(text, -1); pairs != nil {
			for _, p := range pairs {
				add(p[1], p[3], l.at, p[2])
			}
			continue
		}
		cols := splitRe.Split(text, -1)
		numbers := 0
		for _, c := range cols {
			if numberRe.MatchString(c) {
				numbers++
			}
		}
		switch {
		case numbers == len(cols):
			for i, c := range cols {
				name := "value"
				if len(header) == len(cols) {
					name = header[i]
				} else if len(cols) > 1 {
					name = "value_" + strconv.Itoa(i+1)
				}
				add(name, "", l.at, c)
			}
		case numbers == 0:
			header = cols
		}
	}
	return out
}

var serialMetrics = []op.MetricDoc{
	{Name: "serial_lines", Description: "Lines received"},
	{Name: "serial_bytes", Unit: "B", Description: "Bytes received"},
	{Name: "NAME_mean, NAME_min, NAME_max, NAME_last", Description: "For each quantity the firmware prints as NAME=value"},
	{Name: "NAME_samples", Description: "How many times it was printed"},
	{Name: "NAME_period", Unit: "s", Description: "Mean time between two prints"},
}

// report turns serial output into metrics, plots and files.
func report(env *op.Env, r *op.Result, lines []reading, total int, clock string) error {
	r.Set("serial_lines", op.M(float64(len(lines)), "", "Lines received"))
	r.Set("serial_bytes", op.M(float64(total), "B", "Bytes received"))
	signals := parse(lines)
	for _, s := range signals {
		n := len(s.v)
		lo, hi, sum := math.Inf(1), math.Inf(-1), 0.0
		for _, v := range s.v {
			lo, hi, sum = min(lo, v), max(hi, v), sum+v
		}
		r.Set(s.name+"_mean", op.M(sum/float64(n), s.unit, "Mean of "+s.name))
		r.Set(s.name+"_min", op.M(lo, s.unit, "Smallest "+s.name))
		r.Set(s.name+"_max", op.M(hi, s.unit, "Largest "+s.name))
		r.Set(s.name+"_last", op.M(s.v[n-1], s.unit, "Last "+s.name))
		r.Set(s.name+"_samples", op.M(float64(n), "", "Times "+s.name+" was printed"))
		if n > 1 {
			r.Set(s.name+"_period", op.M((s.t[n-1]-s.t[0])/float64(n-1), "s", "Mean time between two prints of "+s.name))
			r.Add(op.PlotView(s.name, clock, "s", s.name, s.unit, op.Line(s.name, s.t, s.v)))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	var text strings.Builder
	var table bytes.Buffer
	w := csv.NewWriter(&table)
	_ = w.Write([]string{"time_s", "text"})
	for i, l := range lines {
		at := strconv.FormatFloat(l.at, 'f', 6, 64)
		_ = w.Write([]string{at, l.text})
		if i < 5000 {
			fmt.Fprintf(&text, "%12s  %s\n", at, l.text)
		}
	}
	if len(lines) > 5000 {
		fmt.Fprintf(&text, "… %d more lines in serial.csv\n", len(lines)-5000)
	}
	r.Add(op.View{Type: op.ViewText, Title: "Serial output", Text: text.String()})
	w.Flush()
	_, err := env.Write("serial.csv", table.Bytes())
	return err
}

// splitter groups received bytes into lines, stamped with the arrival of
// their first byte. Unprintable bytes are shown as hex.
type splitter struct {
	lines []reading
	total int
	buf   strings.Builder
	at    float64
}

const maxLines = 200_000

func (s *splitter) add(at float64, b byte) {
	s.total++
	if b == '\n' {
		s.flush()
		return
	}
	if s.buf.Len() == 0 {
		s.at = at
	}
	switch {
	case b == '\r':
		return
	case b == '\t' || b >= 0x20 && b != 0x7f:
		s.buf.WriteByte(b)
	default:
		fmt.Fprintf(&s.buf, `\x%02x`, b)
	}
	if s.buf.Len() > 4096 {
		s.flush()
	}
}

func (s *splitter) flush() {
	if s.buf.Len() > 0 && len(s.lines) < maxLines {
		s.lines = append(s.lines, reading{s.at, strings.ToValidUTF8(s.buf.String(), "\ufffd")})
	}
	s.buf.Reset()
}
