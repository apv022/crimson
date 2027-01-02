package embedded

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/adapters/programming"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

//go:embed sim/board.c
var boardSource []byte

func init() {
	fields := []schema.Field{
		schema.F("dir", sourceDir().Doc("Compiled first. Give this or a firmware file.")),
		schema.F("firmware", schema.FilePath("Firmware", ".elf").Doc("An ELF file built earlier.")),
	}
	fields = append(fields, buildFields()...)
	fields = append(fields,
		schema.F("duration", schema.Qty("Simulated time", "s").With("2 s").Range(1e-6, 600).Doc("The run ends sooner when the firmware sleeps with interrupts off.")),
		schema.F("supply", schema.Qty("Supply voltage", "V").With("5 V").Range(1.8, 5.5).Doc("Also the converter's AVcc and AREF.")),
		schema.F("uart", schema.Int("Serial port").With(0).Range(0, 3).Doc("Number of the UART to record.").Adv()),
		schema.F("input", schema.Str("Send to the board").Doc("Text sent to its serial port; \\n and \\r are understood.")),
		schema.F("input_at", schema.Qty("Send at", "s").With("0.1 s").AtLeast(0).Adv()),
		schema.F("analog", &schema.Schema{Type: schema.Array, Title: "Analog inputs", MaxItems: 8, Description: "Voltage at an ADC pin: offset + amplitude * sin(2 pi frequency t), kept between 0 and the supply.",
			Items: schema.Obj(schema.R("channel", schema.Int("Channel").Range(0, 7)), schema.R("offset", schema.Qty("Offset", "V")),
				schema.F("amplitude", schema.Qty("Amplitude", "V").With(0.0)), schema.F("frequency", schema.Qty("Frequency", "Hz").With(0.0).AtLeast(0)))}),
		schema.F("pins", (&schema.Schema{Type: schema.Array, Title: "Watch pins", MaxItems: 8, Items: schema.Str("")}).Doc("Port and bit, such as B5 (the LED of an Arduino Uno).")))
	op.Register(op.Func{S: op.Spec{ID: "avr.simulate", Domain: domain, Title: "Run firmware on a simulated board", Risk: op.Code, Needs: []string{"avr-gcc", "simavr", "avr-board"},
		Summary: "Runs AVR firmware in simavr for a given simulated time, with voltages on its analog pins and text on its serial port. What the firmware prints is recorded with exact simulated times and plotted; name=value pairs become signals and metrics.",
		Params:  schema.Obj(fields...),
		Metrics: append(append([]op.MetricDoc{
			{Name: "simulated_time", Unit: "s", Description: "Simulated time that passed"}, {Name: "cycles", Description: "Processor cycles"},
			{Name: "stopped", Description: "1 when the firmware ended by sleeping with interrupts off"},
			{Name: "pin_XN_frequency", Unit: "Hz", Description: "Rising edges per second of a watched pin"},
			{Name: "pin_XN_duty", Unit: "%", Description: "Share of time it is high, over whole periods"},
			{Name: "pin_XN_rises", Description: "Rising edges"}}, serialMetrics...), sizeMetrics...),
		Assumptions: []string{
			"The processor and its timers, converter and serial port are simulated; nothing outside the chip is.",
			"The serial line is ideal: a wrong baud rate, noise and clock error do not garble it.",
			"The converter is ideal, with 10 bits and no noise, and samples voltages rounded to 1 mV."}},
		F: simulate})
}

// boardProgram returns the program that runs simavr with voltages and a serial
// line. The embedded pack has it ready; with the system's simavr it is built.
func boardProgram(ctx context.Context, env *op.Env, sim *tools.Tool) (string, error) {
	cc, err := env.Tool("avr-board")
	if err != nil {
		return "", err
	}
	if cc.Extra["pack"] != "" {
		if _, err := env.Mkdir(".crimson"); err != nil {
			return "", err
		}
		if sum := sha256.Sum256(boardSource); hex.EncodeToString(sum[:6]) == cc.Version && sim.Extra["pack"] != "" {
			return cc.Path, nil
		}
		if cc, err = env.Tool("gcc"); err != nil {
			return "", fmt.Errorf("the embedded pack belongs to another version of Crimson; install the pack of this one (pack_install): %w", err)
		}
	}
	if _, err := env.Write(".crimson/board.c", boardSource); err != nil {
		return "", err
	}
	env.Report(0.15, "preparing the board")
	exit, err := programming.Run(ctx, env, cc, sandbox.Cmd{ReadOnly: sim.ReadOnly,
		Args: []string{"-O2", "-o", ".crimson/board", ".crimson/board.c", "-isystem", sim.Extra["include"], "-L" + sim.Extra["lib"], "-Wl,-rpath," + sim.Extra["lib"], "-lsimavr", "-lm"}}, nil)
	if err != nil {
		return "", err
	}
	if exit != nil {
		return "", fmt.Errorf("the simulated board could not be built against this simavr: %w", exit)
	}
	return filepath.Join(env.Work, ".crimson", "board"), nil
}

var pinRe = regexp.MustCompile(`^P?([A-L])([0-7])$`)

func simulate(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer programming.Cleanup(env)
	r := &op.Result{}
	chip, err := mcu(env)
	if err != nil {
		return nil, err
	}
	var pins []string
	_ = env.Decode("pins", &pins)
	for i, p := range pins {
		m := pinRe.FindStringSubmatch(strings.ToUpper(p))
		if m == nil {
			return nil, fmt.Errorf("pins: %q is not a pin such as B5", p)
		}
		pins[i] = m[1] + m[2]
	}
	var elf string
	switch {
	case env.Str("dir") != "" && env.Str("firmware") != "":
		return nil, errors.New("give a source folder or a firmware file, not both")
	case env.Str("dir") != "":
		if elf, err = build(ctx, env, r); err != nil {
			return r, err
		}
	case env.Str("firmware") != "":
		if elf, err = safepath.Clean(env.Str("firmware")); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("give a source folder or a firmware file")
	}

	sim, err := env.Tool("simavr")
	if err != nil {
		return nil, err
	}
	board := *sim
	if board.Path, err = boardProgram(ctx, env, sim); err != nil {
		return nil, err
	}

	clock := env.Float("clock")
	var cfg strings.Builder
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	fmt.Fprintf(&cfg, "mcu %s\nfrequency %s\nseconds %s\nvcc %s\nuart %d\n", chip, num(clock), num(env.Float("duration")), num(1000*env.Float("supply")), env.Int("uart"))
	var analog []struct {
		Channel                      float64
		Offset, Amplitude, Frequency float64
	}
	if err := env.Decode("analog", &analog); err != nil {
		return nil, err
	}
	for _, a := range analog {
		fmt.Fprintf(&cfg, "analog %d %s %s %s\n", int(a.Channel), num(a.Offset), num(a.Amplitude), num(a.Frequency))
	}
	for _, p := range pins {
		fmt.Fprintf(&cfg, "watch %c %c\n", p[0], p[1])
	}
	if in := env.Str("input"); in != "" {
		in = strings.NewReplacer(`\n`, "\n", `\r`, "\r", `\t`, "\t", `\\`, `\`).Replace(in)
		if len(in) > 32<<10 {
			return nil, errors.New("input: at most 32 KiB")
		}
		fmt.Fprintf(&cfg, "input %s %s\n", num(env.Float("input_at")), hex.EncodeToString([]byte(in)))
	}
	env.Report(0.2, "simulating")
	exit, err := programming.Run(ctx, env, &board, sandbox.Cmd{Args: []string{elf, ".crimson/record.txt"}, Stdin: strings.NewReader(cfg.String())}, nil)
	if err != nil {
		return r, err
	}
	if exit != nil {
		return r, exit
	}
	rec, err := env.Read(".crimson/record.txt", 256<<20)
	if err != nil {
		return r, err
	}
	return r, read(env, r, rec, clock, pins)
}

type edge struct {
	t     float64
	level int
}

// read interprets the board's record.
func read(env *op.Env, r *op.Result, rec []byte, clock float64, pins []string) error {
	var sp splitter
	edges := make([][]edge, len(pins))
	state, end := "", 0.0
	sc := bufio.NewScanner(bytes.NewReader(rec))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 {
			continue
		}
		switch f[0] {
		case "U":
			c, _ := strconv.ParseFloat(f[1], 64)
			b, _ := strconv.Atoi(f[2])
			sp.add(c/clock, byte(b))
		case "P":
			i, _ := strconv.Atoi(f[1])
			c, _ := strconv.ParseFloat(f[2], 64)
			if len(f) == 4 && i >= 0 && i < len(edges) {
				l, _ := strconv.Atoi(f[3])
				edges[i] = append(edges[i], edge{c / clock, l})
			}
		case "end":
			state = f[1]
			end, _ = strconv.ParseFloat(f[2], 64)
		}
	}
	sp.flush()
	if state == "" {
		return errors.New("the simulator's record is incomplete")
	}
	r.Set("cycles", op.M(end, "", "Processor cycles"))
	r.Set("simulated_time", op.M(end/clock, "s", "Simulated time that passed"))
	stopped := 0.0
	if state == "done" {
		stopped = 1
	}
	r.Set("stopped", op.M(stopped, "", "1 when the firmware ended by sleeping with interrupts off"))
	if err := report(env, r, sp.lines, sp.total, "Simulated time"); err != nil {
		return err
	}
	pinReport(r, pins, edges, end/clock)
	if state == "crashed" {
		return fmt.Errorf("the firmware crashed the simulated processor after %.6g s (see the log)", end/clock)
	}
	if sp.total == 0 {
		r.Warnings = append(r.Warnings, "nothing was printed on the serial port")
	}
	return nil
}

// pinReport measures watched pins and draws them as a logic analyser would.
func pinReport(r *op.Result, pins []string, edges [][]edge, end float64) {
	var series []op.Series
	for i, p := range pins {
		name := "pin_" + strings.ToLower(p)
		x, y := []float64{0}, []float64{0}
		level := 0
		var rises []float64
		high, since := 0.0, 0.0 // time high since the first rise, up to the last
		highAtRise := 0.0
		for _, e := range edges[i] {
			if e.level == level {
				continue
			}
			x, y = append(x, e.t, e.t), append(y, float64(level), float64(e.level))
			if e.level == 1 {
				rises = append(rises, e.t)
				since, highAtRise = e.t, high
			} else if len(rises) > 0 {
				high += e.t - since
			}
			level = e.level
		}
		x, y = append(x, end), append(y, float64(level))
		r.Set(name+"_rises", op.M(float64(len(rises)), "", "Rising edges of "+p))
		if n := len(rises); n > 1 {
			span := rises[n-1] - rises[0]
			r.Set(name+"_frequency", op.M(float64(n-1)/span, "Hz", "Rising edges per second of "+p))
			r.Set(name+"_duty", op.M(100*highAtRise/span, "%", "Share of time "+p+" is high, over whole periods"))
		}
		off := float64(len(pins)-1-i) * 1.5 // stack the traces
		for k := range y {
			y[k] += off
		}
		series = append(series, op.Line(p, x, y))
	}
	if len(series) > 0 {
		r.Add(op.PlotView("Pins", "Simulated time", "s", "Level (traces are stacked)", "", series...))
	}
}
