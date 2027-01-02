package electronics

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
)

type bench struct {
	t *testing.T
	m *jobs.Manager
	p *project.Project
}

func newBench(t *testing.T) *bench {
	t.Helper()
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "P", "")
	if err != nil {
		t.Fatal(err)
	}
	m := jobs.NewManager(events.NewHub(), tools.NewRegistry(), sandbox.New(sandbox.ModeAuto), 2)
	t.Cleanup(func() { m.Close(context.Background()) })
	return &bench{t, m, p}
}

func spice(t *testing.T) *bench {
	t.Helper()
	if _, err := exec.LookPath("ngspice"); err != nil {
		t.Skip("ngspice is not installed")
	}
	return newBench(t)
}

func (b *bench) file(name, text string) {
	b.t.Helper()
	if err := b.p.WriteBytes(name, []byte(text)); err != nil {
		b.t.Fatal(err)
	}
}

// run goes through the job manager. Parameters are JSON text, as an agent
// would send them.
func (b *bench) run(operation, params string) *jobs.Record {
	b.t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(params), &m); err != nil {
		b.t.Fatal(err)
	}
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: operation, Params: m, Actor: jobs.Actor{Kind: "person", Via: "test"}})
	if err != nil {
		b.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil {
		b.t.Fatal(err)
	}
	return r
}

func (b *bench) ok(operation, params string) *jobs.Record {
	b.t.Helper()
	r := b.run(operation, params)
	if r.Status != jobs.Succeeded {
		text, _, _ := jobs.Log(b.p, r.ID, 0, 0)
		b.t.Fatalf("%s %s: %+v\n%s", operation, r.Status, r.Error, text)
	}
	return r
}

func (b *bench) fails(operation, params, want string) *jobs.Record {
	b.t.Helper()
	r := b.run(operation, params)
	if r.Status != jobs.Failed || r.Error == nil || !strings.Contains(r.Error.Message, want) {
		b.t.Fatalf("%s: status %s, error %+v, want %q", operation, r.Status, r.Error, want)
	}
	return r
}

func near(t *testing.T, r *jobs.Record, metric string, want, rel float64) {
	t.Helper()
	m, ok := r.Metrics[metric]
	if !ok {
		t.Fatalf("no metric %s in %v (warnings %v)", metric, r.Metrics, r.Warnings)
	}
	if got := float64(m.Value); math.Abs(got-want) > rel*math.Abs(want) || math.IsNaN(got) {
		t.Errorf("%s = %.8g, want %.8g within %g", metric, got, want, rel)
	}
}

// series returns one curve of a view at full resolution.
func (b *bench) series(r *jobs.Record, view int, name string) (x, y []float64) {
	b.t.Helper()
	v, err := jobs.LoadView(b.p, r.ID, view, 0)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, s := range v.Plot.Series {
		if s.Name == name {
			return s.X, s.Y
		}
	}
	b.t.Fatalf("no series %s", name)
	return nil, nil
}

func at(x, y []float64, q float64) float64 {
	for i := 1; i < len(x); i++ {
		if x[i] >= q {
			return y[i-1] + (y[i]-y[i-1])*(q-x[i-1])/(x[i]-x[i-1])
		}
	}
	return math.NaN()
}

const vt = 1.380649e-23 * 300.15 / 1.602176634e-19 // thermal voltage at 27 degC

// root solves f(x) = 0 by bisection.
func root(lo, hi float64, f func(float64) float64) float64 {
	for range 200 {
		mid := (lo + hi) / 2
		if (f(mid) > 0) == (f(hi) > 0) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return (lo + hi) / 2
}

func TestOperatingPoint(t *testing.T) {
	b := spice(t)
	r := b.ok("circuit.op", `{"components":[
		{"ref":"V1","kind":"V","n1":"in","n2":"0","value":"12 V"},
		{"ref":"R1","kind":"R","n1":"in","n2":"out","value":"2k"},
		{"ref":"R2","kind":"R","n1":"out","n2":"gnd","value":1000},
		{"ref":"C1","kind":"C","n1":"out","n2":"0","value":"1 uF"}]}`)
	near(t, r, "output", 4, 1e-9)
	near(t, r, "i_r1", 4e-3, 1e-9)
	near(t, r, "i_v1", -4e-3, 1e-9) // current enters the + terminal in SPICE
	near(t, r, "power_supplied", 48e-3, 1e-9)
	if len(r.Solvers) == 0 || r.Solvers[0].Version == "" {
		t.Errorf("solver version not recorded: %+v", r.Solvers)
	}

	// Diode and resistor: solve (5-v)/1k = Is(exp(v/Vt)-1) independently.
	r = b.ok("circuit.op", `{"output":"a","reltol":1e-6,"components":[
		{"ref":"V1","kind":"V","n1":"in","n2":"0","value":5},
		{"ref":"R1","kind":"R","n1":"in","n2":"a","value":1000},
		{"ref":"D1","kind":"D","n1":"a","n2":"0"}]}`)
	v := root(0, 1, func(v float64) float64 { return 1e-14*math.Expm1(v/vt) - (5-v)/1000 })
	near(t, r, "output", v, 1e-4)
	near(t, r, "i_d1", (5-v)/1000, 1e-4)

	// Square-law MOSFET: Id = KP/2 W/L (Vgs-Vth)^2 (1 + lambda Vds).
	r = b.ok("circuit.op", `{"output":"I(M1)","components":[
		{"ref":"V1","kind":"V","n1":"d","n2":"0","value":5},
		{"ref":"V2","kind":"V","n1":"g","n2":"0","value":2},
		{"ref":"M1","kind":"M","n1":"d","n2":"g","n3":"0","w":"20 um","l":"1 um"}]}`)
	near(t, r, "output", 0.5*1e-4*20*1*1.05, 1e-5)

	// NPN with a fixed base current: Ic = BF Ib (1 + Vcb/VAF).
	r = b.ok("circuit.op", `{"output":"I(Q1)","components":[
		{"ref":"V1","kind":"V","n1":"c","n2":"0","value":5},
		{"ref":"I1","kind":"I","n1":"0","n2":"b","value":"10 uA"},
		{"ref":"Q1","kind":"Q","n1":"c","n2":"b","n3":"0"}]}`)
	vb := float64(r.Metrics["v_b"].Value)
	near(t, r, "output", 1e-3*(1+(5-vb)/100), 2e-3)
	if vb < 0.6 || vb > 0.9 {
		t.Errorf("Vbe %g", vb)
	}
	near(t, r, "i_i1", 1e-5, 1e-9)

	// Inverting amplifier with finite gain A: -10 / (1 + 11/A).
	r = b.ok("circuit.op", `{"components":[
		{"ref":"V1","kind":"V","n1":"in","n2":"0","value":0.5},
		{"ref":"R1","kind":"R","n1":"in","n2":"x","value":"1 kOhm"},
		{"ref":"R2","kind":"R","n1":"x","n2":"out","value":"10 kOhm"},
		{"ref":"U1","kind":"OPAMP","n1":"0","n2":"x","n3":"out","value":1000}]}`)
	near(t, r, "output", -5/(1+11.0/1000), 1e-6)
	vx, vo := float64(r.Metrics["v_x"].Value), float64(r.Metrics["v_out"].Value)
	near(t, r, "power_supplied", 0.5*(0.5-vx)/1000+vo*(vo-vx)/10000, 1e-6)
}

func TestDCSweep(t *testing.T) {
	b := spice(t)
	r := b.ok("circuit.dc", `{"source":"V1","from":0,"to":"0.8 V","points":801,"output":"I(D1)","threshold":"1 mA","reltol":1e-6,"components":[
		{"ref":"V1","kind":"V","n1":"a","n2":"0","value":0},
		{"ref":"D1","kind":"D","n1":"a","n2":"0"}]}`)
	near(t, r, "source_at_threshold", vt*math.Log(1e-3/1e-14+1), 1e-4)
	near(t, r, "output_end", 1e-14*math.Expm1(0.8/vt), 1e-3)
	if r.Metrics["max_slope"].Unit != "S" {
		t.Errorf("%+v", r.Metrics["max_slope"])
	}
	// A downward current sweep across a resistor.
	r = b.ok("circuit.dc", `{"source":"I1","from":"1 mA","to":"-1 mA","points":5,"output":"a","components":[
		{"ref":"I1","kind":"I","n1":"0","n2":"a","value":0},{"ref":"R1","kind":"R","n1":"a","n2":"0","value":"1k"}]}`)
	near(t, r, "output_start", 1, 1e-6)
	near(t, r, "output_end", -1, 1e-6)
	near(t, r, "max_slope", 1000, 1e-6)
}

const rlc = `{"ref":"V1","kind":"V","n1":"in","n2":"0","value":5,"waveform":"step"},
	{"ref":"R1","kind":"R","n1":"in","n2":"a","value":"10 Ohm"},
	{"ref":"L1","kind":"L","n1":"a","n2":"out","value":"1 mH"},
	{"ref":"C1","kind":"C","n1":"out","n2":"0","value":"1 uF"}`

func TestTransientRLC(t *testing.T) {
	b := spice(t)
	w0 := 1 / math.Sqrt(1e-3*1e-6)
	zeta := 10.0 / 2 * math.Sqrt(1e-6/1e-3)
	wd := w0 * math.Sqrt(1-zeta*zeta)
	r := b.ok("circuit.tran", `{"stop":"3 ms","step":"0.5 us","signals":["out","I(C1)","I(L1)","I(R1)"],"components":[`+rlc+`]}`)
	near(t, r, "damping_ratio", zeta, 5e-3)
	near(t, r, "ringing_frequency", wd/(2*math.Pi), 1e-3)
	near(t, r, "overshoot", 100*math.Exp(-math.Pi*zeta/math.Sqrt(1-zeta*zeta)), 2e-3)
	near(t, r, "time_of_max", math.Pi/wd, 2e-3)
	near(t, r, "final", 5, 1e-4)
	x, y := b.series(r, 0, "V(out)")
	worst := 0.0
	for i, q := range x {
		e := math.Exp(-zeta * w0 * q)
		want := 5 * (1 - e*(math.Cos(wd*q)+zeta*w0/wd*math.Sin(wd*q)))
		worst = math.Max(worst, math.Abs(y[i]-want))
	}
	if worst > 0.01 {
		t.Errorf("largest error %g V of 5 V", worst)
	}
	// The three currents of one loop agree, so signs are consistent.
	_, ic := b.series(r, 0, "I(C1)")
	_, il := b.series(r, 0, "I(L1)")
	_, ir := b.series(r, 0, "I(R1)")
	for i := len(ic) / 100; i < len(ic); i++ {
		if math.Abs(ic[i]-il[i]) > 2e-3 || math.Abs(ir[i]-il[i]) > 1e-6 {
			t.Fatalf("t=%g: I(C1)=%g I(L1)=%g I(R1)=%g", x[i], ic[i], il[i], ir[i])
		}
	}
	found := false
	for _, a := range r.Artifacts {
		found = found || a.Path == "results.csv"
	}
	if !found {
		t.Errorf("no results.csv in %+v", r.Artifacts)
	}
}

func TestTransientSources(t *testing.T) {
	b := spice(t)
	// RC low-pass at its corner: amplitude 1/sqrt 2, after the transient.
	f := 1 / (2 * math.Pi * 1e-3)
	r := b.ok("circuit.tran", `{"stop":"60 ms","start":"20 ms","step":"10 us","components":[
		{"ref":"V1","kind":"V","n1":"in","n2":"0","waveform":"sine","amplitude":1,"frequency":`+num(f)+`},
		{"ref":"R1","kind":"R","n1":"in","n2":"out","value":"1k"},
		{"ref":"C1","kind":"C","n1":"out","n2":"0","value":"1u"}]}`)
	near(t, r, "max", math.Sqrt(0.5), 1e-3)
	near(t, r, "min", -math.Sqrt(0.5), 1e-3)
	if _, ok := r.Metrics["overshoot"]; ok {
		t.Error("step metrics for a sine")
	}
	// A 25 % pulse train has mean 2.5 V and rms 5 V at 10 V.
	r = b.ok("circuit.tran", `{"stop":"4 ms","step":"1 us","output":"in","components":[
		{"ref":"V1","kind":"V","n1":"in","n2":"0","waveform":"pulse","low":0,"high":10,"width":"250 us","rise":"10 ns","fall":"10 ns","period":"1 ms"},
		{"ref":"R1","kind":"R","n1":"in","n2":"0","value":"1k"}]}`)
	near(t, r, "mean", 2.5, 1e-3)
	near(t, r, "rms", 5, 1e-3)
	// Discharge from an initial condition.
	r = b.ok("circuit.tran", `{"stop":"2 ms","step":"2 us","initial_conditions":true,"components":[
		{"ref":"V1","kind":"V","n1":"in","n2":"0","value":0},
		{"ref":"R1","kind":"R","n1":"in","n2":"out","value":"1k"},
		{"ref":"C1","kind":"C","n1":"out","n2":"0","value":"1u","initial":"5 V"}]}`)
	near(t, r, "final", 5*math.Exp(-2), 1e-3)
	// RC step: rise time 2.197 RC and settling time ln(50) RC, delayed step.
	r = b.ok("circuit.tran", `{"stop":"12 ms","step":"5 us","components":[
		{"ref":"V1","kind":"V","n1":"in","n2":"0","value":-3,"waveform":"step","delay":"2 ms"},
		{"ref":"R1","kind":"R","n1":"in","n2":"out","value":"1k"},
		{"ref":"C1","kind":"C","n1":"out","n2":"0","value":"1u"}]}`)
	near(t, r, "rise_time", math.Log(9)*1e-3, 2e-3)
	near(t, r, "settling_time", math.Log(50)*1e-3, 5e-3)
	if m, ok := r.Metrics["damping_ratio"]; ok {
		t.Errorf("RC cannot ring: %+v", m)
	}
}

func TestFrequencyResponse(t *testing.T) {
	b := spice(t)
	r := b.ok("circuit.ac", `{"start":1,"stop":"1 MHz","components":[
		{"ref":"V1","kind":"V","n1":"in","n2":"0","value":0},
		{"ref":"R1","kind":"R","n1":"in","n2":"out","value":"1k"},
		{"ref":"C1","kind":"C","n1":"out","n2":"0","value":"1 uF"}]}`)
	fc := 1 / (2 * math.Pi * 1e-3)
	near(t, r, "f_3db_high", fc, 1e-4)
	near(t, r, "gain_high", -20*math.Log10(1e6/fc), 1e-5)
	if _, ok := r.Metrics["f_3db_low"]; ok {
		t.Error("a low-pass has no lower -3 dB point")
	}
	x, y := b.series(r, 1, "V(out)")
	if p := at(x, y, fc); math.Abs(p+45) > 0.01 {
		t.Errorf("phase at the corner %g", p)
	}

	// Series RLC. Loop current: resonance f0, bandwidth R/(2 pi L).
	f0 := 1 / (2 * math.Pi * math.Sqrt(1e-3*1e-6))
	r = b.ok("circuit.ac", `{"start":"100 Hz","stop":"1 MHz","output":"I(R1)","signals":["I(C1)","I(L1)"],"components":[`+rlc+`]}`)
	near(t, r, "peak_frequency", f0, 1e-5)
	near(t, r, "bandwidth", 10/(2*math.Pi*1e-3), 1e-3)
	near(t, r, "quality_factor", math.Sqrt(1e-3/1e-6)/10, 1e-3)
	near(t, r, "peak_gain", -20, 1e-5) // 1/R = 0.1 S
	if p := float64(r.Metrics["phase_at_peak"].Value); math.Abs(p) > 0.05 {
		t.Errorf("phase at resonance %g", p)
	}
	_, a := b.series(r, 0, "I(R1)")
	for _, n := range []string{"I(C1)", "I(L1)"} {
		_, c := b.series(r, 0, n)
		for i := range a {
			if math.Abs(a[i]-c[i]) > 1e-6 {
				t.Fatalf("%s differs from I(R1): %g %g dB", n, a[i], c[i])
			}
		}
	}
	// Capacitor voltage: the peak sits at f0 sqrt(1 - 2 zeta^2).
	zeta := 10.0 / 2 * math.Sqrt(1e-6/1e-3)
	r = b.ok("circuit.ac", `{"start":"100 Hz","stop":"1 MHz","reference":"low end","components":[`+rlc+`]}`)
	near(t, r, "peak_frequency", f0*math.Sqrt(1-2*zeta*zeta), 2e-4) // interpolation between 200 points per decade
	near(t, r, "peak_gain", -20*math.Log10(2*zeta*math.Sqrt(1-zeta*zeta)), 1e-4)
	near(t, r, "f_3db_high", f0*math.Sqrt(1-2*zeta*zeta+math.Sqrt(math.Pow(1-2*zeta*zeta, 2)+1)), 2e-4)

	// Too few points for a narrow peak is said, not hidden.
	r = b.ok("circuit.ac", `{"start":"100 Hz","stop":"1 MHz","points":20,"output":"I(R1)","components":[`+strings.Replace(rlc, `"10 Ohm"`, `"1 Ohm"`, 1)+`]}`)
	if !strings.Contains(strings.Join(r.Warnings, " "), "use more points") {
		t.Errorf("warnings %v", r.Warnings)
	}
}

func TestBadCircuits(t *testing.T) {
	b := spice(t)
	v := `{"ref":"V1","kind":"V","n1":"in","n2":"0","value":5}`
	for name, c := range map[string][3]string{
		"floating node":   {"circuit.op", `{"components":[` + v + `,{"ref":"C1","kind":"C","n1":"in","n2":"a","value":1e-6},{"ref":"C2","kind":"C","n1":"a","n2":"0","value":1e-6}]}`, "no DC path"},
		"inductor short":  {"circuit.op", `{"components":[` + v + `,{"ref":"L1","kind":"L","n1":"in","n2":"0","value":1}]}`, "loop of inductors"},
		"source loop":     {"circuit.op", `{"components":[` + v + `,{"ref":"V2","kind":"V","n1":"in","n2":"0","value":4},{"ref":"R1","kind":"R","n1":"in","n2":"0","value":4}]}`, "voltage sources"},
		"island":          {"circuit.op", `{"components":[` + v + `,{"ref":"R1","kind":"R","n1":"a","n2":"b","value":4}]}`, "not connected to ground"},
		"wrong unit":      {"circuit.op", `{"components":[` + v + `,{"ref":"R1","kind":"R","n1":"in","n2":"0","value":"4 uF"}]}`, "expected ohm"},
		"negative":        {"circuit.op", `{"components":[` + v + `,{"ref":"R1","kind":"R","n1":"in","n2":"0","value":-4}]}`, "greater than zero"},
		"unknown model":   {"circuit.op", `{"components":[` + v + `,{"ref":"D1","kind":"D","n1":"in","n2":"0","model":"x\n.include /etc/passwd"}]}`, "no model"},
		"injected node":   {"circuit.op", `{"components":[` + v + `,{"ref":"R1","kind":"R","n1":"in\n.control\nshell id\n.endc","n2":"0","value":1}]}`, "node name"},
		"injected ref":    {"circuit.op", `{"components":[` + v + `,{"ref":"R1\n*#shell id","kind":"R","n1":"in","n2":"0","value":1}]}`, "reference"},
		"unknown output":  {"circuit.op", `{"output":"nope","components":[` + v + `,{"ref":"R1","kind":"R","n1":"in","n2":"0","value":1}]}`, "no node"},
		"too many steps":  {"circuit.tran", `{"stop":1,"step":"1 ns","components":[` + v + `,{"ref":"R1","kind":"R","n1":"in","n2":"0","value":1}]}`, "at most"},
		"no convergence":  {"circuit.tran", `{"stop":"10 ns","step":"1 ns","components":[{"ref":"V1","kind":"V","n1":"in","n2":"0","waveform":"sine","amplitude":1e30,"frequency":1e9},{"ref":"D1","kind":"D","n1":"in","n2":"0"}]}`, "Timestep too small"},
		"model parameter": {"circuit.op", `{"models":[{"name":"m1","type":"NMOS","params":{"level":14}}],"components":[` + v + `,{"ref":"M1","kind":"M","n1":"in","n2":"in","n3":"0","model":"m1"}]}`, "level 1"},
	} {
		t.Run(name, func(t *testing.T) {
			(&bench{t, b.m, b.p}).fails(c[0], c[1], c[2])
		})
	}
}

// The analog code models are files of their own beside ngspice, and a start
// file names them: an installation can lose them without anything else failing.
func TestCodeModels(t *testing.T) {
	b := spice(t)
	b.file("circuits/model.cir", `XSPICE gain block
V1 in 0 1.5
A1 in out amp
.model amp gain(gain=4 in_offset=0.25)
Rl out 0 1k
.tran 1u 10u
.end
`)
	r := b.ok("circuit.deck", `{"netlist":"circuits/model.cir"}`)
	near(t, r, "final_v_out", 4*(1.5+0.25), 1e-9)
}

func TestNetlistFile(t *testing.T) {
	b := spice(t)
	b.file("circuits/amp.cir", `Common emitter stage
* bias and load
VCC vcc 0 12
Vin sig 0 DC 0 AC 1 SIN(0 10m 1k)
C1 sig b 10u ; coupling
R1 vcc b 47k
R2 b 0 10k
RC vcc
+ out 4.7k
RE e 0 1k
Q1 out b e QGEN
.model QGEN NPN(IS=1e-16 BF=200)
.ac dec 20 10 100meg
.end
this text is after .end and is ignored
`)
	r := b.ok("circuit.ac", `{"netlist":"circuits/amp.cir","start":"1 kHz","stop":"1 MHz","points":20}`)
	// Gain of a degenerated stage: -Rc/(re + Re (1+1/beta)), re = Vt/Ic,
	// from the bias point ngspice reports.
	q := b.ok("circuit.op", `{"netlist":"circuits/amp.cir","output":"I(Q1)"}`)
	ic := float64(q.Metrics["output"].Value)
	gain := 4700 / (vt/ic + 1000*(1+1.0/200))
	near(t, r, "gain_high", 20*math.Log10(gain), 1e-3)
	if len(r.Inputs) != 1 || r.Inputs[0].Path != "circuits/amp.cir" {
		t.Errorf("%+v", r.Inputs)
	}
	// values reaches into the file.
	r = b.ok("circuit.op", `{"netlist":"circuits/amp.cir","values":{"RC":"1k"}}`)
	near(t, r, "output", 12-1000*float64(q.Metrics["output"].Value), 1e-3)
	r = b.ok("circuit.import", `{"netlist":"circuits/amp.cir"}`)
	near(t, r, "components", 8, 0)
	if _, err := os.Stat(filepath.Join(b.p.Root, "runs", r.ID, "work", "components.json")); err != nil {
		t.Error(err)
	}
}

func TestParserRefusals(t *testing.T) {
	for text, want := range map[string]string{
		"t\nR1 a 0 1k\n.include /etc/passwd\n":                "line 3: .include is not supported",
		"t\nR1 a 0 1k\n.control\nshell touch /tmp/x\n.endc\n": `line 4: control command "shell"`,
		"t\nR1 a 0 1k\n*#shell id\n":                          "line 3: *# lines",
		"t\nX1 a 0 sub\n":                                     "element type X",
		"t\nB1 a 0 V=1\n":                                     "element type B",
		"t\nR1 a 0 {x}\n":                                     "not a number",
		"t\nV1 a 0 PWL(0 0 1 1)\n":                            "not supported",
		"t\nM1 a b c m\n":                                     "bulk nodes",
		"t\nE1 a b c d 10\n":                                  "must be ground",
		"t\n.model m nmos(level=54)\n":                        "level 1",
		"t\n.model m d(is=1 file=\"/etc/passwd\")\n":          "not a number",
		"t\n+ R1 a 0 1\n":                                     "nothing to continue",
		"t\n":                                                 "no components",
		"\x00\x01":                                            "binary",
		"t\nR1 a 0 1k\nV1 a 0 DC 1 trnoise(1 2 3)\n":          "not supported",
		"t\nR1 a 0 1k\n.param x=1\n":                          ".param is not supported",
		"t\nR1 a 0 1k\n.control\nset x = `id`\nsource /etc/x\n.endc\n": `"source"`,
	} {
		if _, _, err := parseNetlist(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
	// Names other tools write are mapped and reported, never merged.
	c, _, err := parseNetlist("t\nV1 Net-(R1-Pad1) 0 5\nR1 V+ V- 1k\n")
	if err == nil {
		t.Fatalf("parentheses in a node name were accepted: %+v", c)
	}
	c, _, err = parseNetlist("t\nV1 V+ 0 5\nR1 V+ V- 1k\nR2 V- V_ 1MEG\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.Components[1].N[1] == c.Components[2].N[1] || c.Components[2].Value != 1e6 || len(c.Warnings) != 2 {
		t.Errorf("%+v %v", c.Components, c.Warnings)
	}
}

func TestNumbers(t *testing.T) {
	for s, want := range map[string]float64{"10k": 1e4, "4.7uF": 4.7e-6, "2meg": 2e6, "2M": 2e-3, "1e3": 1000, "5V": 5, "3m": 3e-3, "-.5": -.5, "10F": 10e-15} {
		if v, err := spiceNumber(s); err != nil || math.Abs(v-want) > 1e-12*math.Abs(want) {
			t.Errorf("%s = %g, %v", s, v, err)
		}
	}
	for s, want := range map[string]float64{"10k": 1e4, "2M": 2e6, "4.7 kOhm": 4700, "33": 33, "1 Meg": 1e6} {
		if v, err := quantity(s, "ohm"); err != nil || math.Abs(v-want) > 1e-9*want {
			t.Errorf("%s = %g, %v", s, v, err)
		}
	}
	if _, err := quantity("1 V", "ohm"); err == nil {
		t.Error("volts accepted as ohms")
	}
}

func TestFullDeck(t *testing.T) {
	b := spice(t)
	b.file("lib/parts.lib", ".subckt div a b\nR1 a b 1k\nR2 b 0 1k\n.ends\n")
	b.file("deck.cir", "Deck with a library\n.include lib/parts.lib\nV1 in 0 8\nX1 in out div\n.tran 1u 1m\n.end\n")
	r := b.ok("circuit.deck", `{"netlist":"deck.cir","files":["lib/parts.lib"]}`)
	near(t, r, "final_v_out", 4, 1e-9)

	b.file("ctl.cir", "Deck with commands\nV1 in 0 8\nR1 in 0 2\n.control\nop\nwrite crimson-output.raw all\nshell echo ran > shell.txt\nquit 0\n.endc\n.end\n")
	r = b.ok("circuit.deck", `{"netlist":"ctl.cir"}`)
	near(t, r, "final_v_in", 8, 1e-9)

	// A .spiceinit next to the deck must not run.
	b.file(".spiceinit", "shell echo ran > init.txt\n")
	b.file("bad.cir", "Broken\nV1 in 0 8\nD1 in 0 nomodel\n.op\n.end\n")
	r = b.fails("circuit.deck", `{"netlist":"bad.cir","files":[".spiceinit"]}`, "ngspice")
	if _, err := os.Stat(filepath.Join(b.p.Root, "runs", r.ID, "work", "init.txt")); err == nil {
		t.Error(".spiceinit ran")
	}
	// The same shell line is refused by the safe operations.
	b.fails("circuit.op", `{"netlist":"ctl.cir"}`, "not supported here")
	if o := mustOp(t, "circuit.deck"); o.Risk != "code" {
		t.Error("circuit.deck must need approval")
	}
}

func TestCancelTransient(t *testing.T) {
	b := spice(t)
	b.file("slow.cir", "slow\nV1 a 0 SIN(0 1 1meg)\nR1 a b 1k\nC1 b 0 1n\n.tran 1n 10 0 1n\n.end\n")
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: "circuit.deck", Params: map[string]any{"netlist": "slow.cir"}, Actor: jobs.Actor{Kind: "person"}})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if err := b.m.Cancel(b.p, r.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil || r.Status != jobs.Cancelled {
		t.Fatalf("%v %v", r.Status, err)
	}
}

func TestMigrators(t *testing.T) {
	old := `{"version":1,"title":"RC low-pass","duration":0.005,"timeStep":1e-06,"probes":["out"],
		"components":[{"ref":"V1","kind":"V","n1":"in","n2":"0","value":5,"sourceMode":"step"},
		{"ref":"R1","kind":"R","n1":"in","n2":"out","value":1000},{"ref":"C1","kind":"C","n1":"out","n2":"GND","value":1e-06}],
		"sweep":{"param":"components[R1].value","start":250,"stop":2000,"count":4}}`
	s, err := convertCircuitJSON("circuits/rc.crimson-circuit.json", []byte(old))
	if err != nil {
		t.Fatal(err)
	}
	if s.Operation != "circuit.tran" || s.Title != "RC low-pass" || s.Params["stop"] != 0.005 || s.Sweep == nil || s.Sweep.Steps != 4 {
		t.Fatalf("%+v", s)
	}
	// The Electron prototype had no version, title or probes.
	proto := `{"components":[{"ref":"V1","kind":"V","n1":"vin","n2":"0","value":5,"sourceMode":"dc"},{"ref":"R1","kind":"R","n1":"vin","n2":"0","value":10}],"duration":0.02,"timeStep":0.0001}`
	if s, err = convertCircuitJSON("old/circuit.json", []byte(proto)); err != nil || s == nil {
		t.Fatal(s, err)
	}
	for _, other := range []string{`{"a":1}`, `[1,2]`, `not json`, `{"components":[{"name":"x"}]}`} {
		if s, err := convertCircuitJSON("data/x.json", []byte(other)); s != nil || err != nil {
			t.Errorf("%s: %+v %v", other, s, err)
		}
	}
	legacy, err := os.ReadFile("../../../internal/actions/testdata/prototype-project/circuits/legacy-rlc.cir")
	if err != nil {
		t.Fatal(err)
	}
	s, err = convertNetlist("circuits/legacy-rlc.cir", legacy)
	if err != nil || s.Operation != "circuit.tran" || s.Params["stop"] != 0.02 {
		t.Fatalf("%+v %v", s, err)
	}

	b := spice(t)
	b.file("circuits/legacy-rlc.cir", string(legacy))
	params, _ := json.Marshal(s.Params)
	r := b.ok(s.Operation, string(params))
	// Same circuit as the prototype: 10 Ohm, 0.1 H, 1 mF after 20 ms.
	w0, zeta := 100.0, 0.5
	wd := w0 * math.Sqrt(1-zeta*zeta)
	want := 5 * (1 - math.Exp(-zeta*w0*0.02)*(math.Cos(wd*0.02)+zeta*w0/wd*math.Sin(wd*0.02)))
	near(t, r, "final", want, 1e-3)

	s, _ = convertCircuitJSON("circuits/rc.crimson-circuit.json", []byte(old))
	if err := study.Save(b.p, "rc", s); err != nil {
		t.Fatal(err)
	}
	if s, err = study.Load(b.p, "rc"); err != nil {
		t.Fatal(err)
	}
	rec, err := b.m.Submit(jobs.Request{Project: b.p, Operation: s.Operation, Params: s.Params, Sweep: s.Sweep, Actor: jobs.Actor{Kind: "person"}})
	if err != nil {
		t.Fatal(err)
	}
	rec, err = b.m.Wait(context.Background(), b.p, rec.ID)
	if err != nil || rec.Status != jobs.Succeeded || len(rec.Children) != 4 {
		t.Fatalf("%+v %v", rec.Error, err)
	}
	child, err := b.m.Get(b.p, rec.Children[0])
	if err != nil {
		t.Fatal(err)
	}
	near(t, child, "rise_time", math.Log(9)*250e-6, 5e-3)
}

func FuzzNetlist(f *testing.F) {
	f.Add("t\nV1 a 0 PULSE(0 5 0 1n 1n 1 2)\nR1 a 0 1k ic=\n.model x d(is=1)\n+ (\n")
	f.Fuzz(func(t *testing.T, s string) {
		c, models, err := parseNetlist(s)
		if err != nil || c.finish(models) != nil {
			return
		}
		deck := c.netlist(".op", true, 1, 1e-4, nil)
		for _, l := range strings.Split(deck, "\n") {
			if l == "" || l == "* Circuit generated by Crimson" {
				continue
			}
			if !strings.ContainsRune("RLCVIDQME.", rune(l[0])) || strings.ContainsAny(l, "`$\"'{};\r") {
				t.Fatalf("unexpected deck line %q", l)
			}
		}
	})
}

// TestExample runs every study of examples/rlc against its own checks.
func TestExample(t *testing.T) {
	b := spice(t)
	if err := examples.Copy("rlc", filepath.Join(b.p.Root, "..", "rlc")); err != nil {
		t.Fatal(err)
	}
	p, err := project.Open(filepath.Join(b.p.Root, "..", "rlc"))
	if err != nil {
		t.Fatal(err)
	}
	list, err := study.List(p)
	if err != nil || len(list) != 4 {
		t.Fatal(list, err)
	}
	for _, item := range list {
		s, err := study.Load(p, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Validate(); err != nil {
			t.Fatal(err)
		}
		r, err := b.m.Submit(jobs.Request{Project: p, Operation: s.Operation, Params: s.Params, Sweep: s.Sweep, Checks: s.Checks, Actor: jobs.Actor{Kind: "person"}})
		if err != nil {
			t.Fatal(err)
		}
		if r, err = b.m.Wait(context.Background(), p, r.ID); err != nil || r.Status != jobs.Succeeded {
			t.Fatalf("%s: %+v %v", item.ID, r.Error, err)
		}
		if len(s.Checks) > 0 && r.Check != checks.Pass {
			t.Errorf("%s: %s %+v", item.ID, r.Check, r.Checks)
		}
		for i, id := range r.Children {
			child, err := b.m.Get(p, id)
			if err != nil {
				t.Fatal(err)
			}
			zeta := []float64{5, 10, 20, 40}[i] / 2 * math.Sqrt(1e-6/1e-3)
			near(t, child, "overshoot", 100*math.Exp(-math.Pi*zeta/math.Sqrt(1-zeta*zeta)), 5e-3)
			if i < 3 { // at 40 ohm the second swing is too small to measure
				near(t, child, "damping_ratio", zeta, 1e-2)
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(p.Root, "circuits", "rlc.cir"))
	if err != nil {
		t.Fatal(err)
	}
	if s, err := convertNetlist("circuits/rlc.cir", data); err != nil || s.Operation != "circuit.tran" {
		t.Fatal(s, err)
	}
}
