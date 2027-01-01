package systems

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
	"github.com/apv022/crimson/internal/units"
)

type bench struct {
	*testing.T
	m *jobs.Manager
	p *project.Project
}

const models = "../../../examples/co-simulation/models"

func newBench(t *testing.T) bench {
	t.Helper()
	p, err := project.Create(filepath.Join(t.TempDir(), "p"), "P", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"motor.mo", "winding.mo", "oscillator.mo"} {
		data, err := os.ReadFile(filepath.Join(models, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.WriteBytes("models/"+f, data); err != nil {
			t.Fatal(err)
		}
	}
	m := jobs.NewManager(events.NewHub(), tools.NewRegistry(), sandbox.New(sandbox.ModeAuto), 2)
	t.Cleanup(func() { m.Close(context.Background()) })
	return bench{t, m, p}
}

func needOMC(t *testing.T) {
	t.Helper()
	if _, err := tools.NewRegistry().Find("omc"); err != nil {
		t.Skip(err)
	}
}

func needFMPy(t *testing.T) {
	t.Helper()
	if _, err := tools.NewRegistry().Python("fmpy"); err != nil {
		t.Skip(err)
	}
}

func (b bench) do(id, params string) *jobs.Record {
	b.Helper()
	var p map[string]any
	if err := json.Unmarshal([]byte(params), &p); err != nil {
		b.Fatal(err, params)
	}
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: id, Params: p, Actor: jobs.Actor{Kind: "person", Via: "test"}})
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if r, err = b.m.Wait(ctx, b.p, r.ID); err != nil {
		b.Fatal(err)
	}
	return r
}

func (b bench) run(id, params string) *jobs.Record {
	b.Helper()
	r := b.do(id, params)
	if r.Status != jobs.Succeeded {
		b.Fatalf("%s: %s %+v", id, r.Status, r.Error)
	}
	return r
}

func (b bench) fails(id, params, want string) *jobs.Record {
	b.Helper()
	r := b.do(id, params)
	if r.Status != jobs.Failed || r.Error == nil || !strings.Contains(r.Error.Message, want) {
		b.Fatalf("%s: %s %+v, want an error with %q", id, r.Status, r.Error, want)
	}
	return r
}

func metric(t *testing.T, r *jobs.Record, name string) float64 {
	t.Helper()
	m, ok := r.Metrics[name]
	if !ok {
		t.Fatalf("no metric %s in %v", name, r.Metrics)
	}
	return float64(m.Value)
}

func near(t *testing.T, r *jobs.Record, name string, want, tol float64) {
	t.Helper()
	if got := metric(t, r, name); !(math.Abs(got-want) <= tol) {
		t.Errorf("%s = %.12g, want %.12g within %g", name, got, want, tol)
	}
}

// oscillator is x(t) for m = 1, k = 40, c = 2, x(0) = 0.1.
func oscillator(t float64) float64 {
	w := math.Sqrt(39)
	return 0.1 * math.Exp(-t) * (math.Cos(w*t) + math.Sin(w*t)/w)
}

func TestModelica(t *testing.T) {
	needOMC(t)
	b := newBench(t)
	r := b.run("systems.modelica", `{"file":"models/oscillator.mo","model":"Oscillator","stop":"1300 ms","variables":["x","v"]}`)
	near(t, r, "final_x", oscillator(1.3), 1e-7)
	near(t, r, "max_x", 0.1, 1e-12)
	if r.Metrics["final_x"].Unit != "m" || r.Metrics["final_v"].Unit != "m/s" || len(r.Solvers) == 0 || r.Solvers[0].Version == "" {
		t.Errorf("units or provenance missing: %+v %+v", r.Metrics, r.Solvers)
	}
	for _, a := range r.Artifacts {
		if strings.HasSuffix(a.Path, ".c") || strings.HasSuffix(a.Path, ".o") {
			t.Errorf("build file %s among the artifacts", a.Path)
		}
	}
	// Doubling k and m keeps the frequency; removing damping keeps the peak.
	r = b.run("systems.modelica", `{"file":"models/oscillator.mo","model":"Oscillator","stop":2,"set":[{"name":"m","value":2},{"name":"k","value":80},{"name":"c","value":0}]}`)
	near(t, r, "final_x", 0.1*math.Cos(math.Sqrt(40)*2), 1e-6)
	b.fails("systems.modelica", `{"file":"models/oscillator.mo","model":"Oscillator","set":[{"name":"mass","value":2}]}`, `"mass"`)
	b.fails("systems.modelica", `{"file":"models/oscillator.mo","model":"Nothing"}`, "Nothing")
	b.fails("systems.modelica", `{"file":"models/oscillator.mo","model":"Oscillator); system(\"id\"); (Oscillator"}`, "class name")
	b.fails("systems.modelica", `{"file":"models/oscillator.mo","model":"Oscillator","variables":["nope"]}`, "nope")
	if err := b.p.WriteBytes("models/bad.mo", []byte("model Bad\n  Real x;\nequation\n  der(x) = y;\nend Bad;\n")); err != nil {
		t.Fatal(err)
	}
	r = b.fails("systems.modelica", `{"file":"models/bad.mo","model":"Bad"}`, "models/bad.mo:4: Variable y not found")
	if len(r.Diagnostics) == 0 || r.Diagnostics[0].File != "models/bad.mo" || r.Diagnostics[0].Line != 4 {
		t.Errorf("diagnostics: %+v", r.Diagnostics)
	}
	// A library folder of the project.
	for f, text := range map[string]string{
		"lib/Tank/package.mo": "package Tank\n  constant Real g = 9.81;\nend Tank;\n",
		"lib/Tank/Drain.mo":   "within Tank;\nmodel Drain\n  parameter Real a = 0.01;\n  Real h(start=1, fixed=true, unit=\"m\");\nequation\n  der(h) = -a*sqrt(2*g*h);\nend Drain;\n",
		"models/use.mo":       "model Use\n  extends Tank.Drain(a=0.02);\nend Use;\n",
	} {
		if err := b.p.WriteBytes(f, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	// Torricelli: sqrt(h) falls linearly at a sqrt(g/2).
	r = b.run("systems.modelica", `{"file":"models/use.mo","model":"Use","libraries":["lib/Tank"],"stop":10}`)
	near(t, r, "final_h", math.Pow(1-0.02*math.Sqrt(9.81/2)*10, 2), 1e-6)
}

func TestModelicaCancel(t *testing.T) {
	needOMC(t)
	b := newBench(t)
	if err := b.p.WriteBytes("models/slow.mo", []byte("model Slow\n  Real x(start=0);\nequation\n  der(x) = sin(1e7*time);\nend Slow;\n")); err != nil {
		t.Fatal(err)
	}
	r, err := b.m.Submit(jobs.Request{Project: b.p, Operation: "systems.modelica", Params: map[string]any{"file": "models/slow.mo", "model": "Slow", "stop": 1e6, "solver": "dassl"}})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * time.Second)
	if err := b.m.Cancel(b.p, r.ID); err != nil {
		t.Fatal(err)
	}
	if r, err = b.m.Wait(context.Background(), b.p, r.ID); err != nil || r.Status != jobs.Cancelled {
		t.Fatal(r.Status, r.Error, err)
	}
}

func TestMotorThermal(t *testing.T) {
	needOMC(t)
	b := newBench(t)
	if o, _ := op.Get("systems.motor-thermal"); o.Spec().Risk != op.Safe {
		t.Error("the generated model takes numbers only, so it is safe")
	}
	// Constant resistance: i = b V / (b R + K^2) = 4 A, loss 8 W, so the
	// winding settles 16 K above ambient with a time constant of 120 s.
	r := b.run("systems.motor-thermal", `{"temperature_coefficient":0,"duration":240}`)
	near(t, r, "final_speed", 200, 1e-5)
	near(t, r, "final_current", 4, 1e-5)
	near(t, r, "steady_temperature", 36, 1e-9)
	near(t, r, "energy_balance_error", 0, 1e-6)
	// The start-up adds loss for the first second only; far later the
	// difference from the steady value decays as exp(-t / 120 s).
	long := b.run("systems.motor-thermal", `{"temperature_coefficient":0,"duration":2400}`)
	near(t, long, "final_temperature", 36, 1e-3)
	// With copper's coefficient the transient must reach the separate balance.
	r = b.run("systems.motor-thermal", `{"load":"0.1 N*m","duration":3000}`)
	near(t, r, "final_temperature", metric(t, r, "steady_temperature"), 1e-3)
	near(t, r, "final_speed", metric(t, r, "steady_speed"), 1e-4)
	b.fails("systems.motor-thermal", `{"load":2}`, "stall")
}

func TestFMUs(t *testing.T) {
	needOMC(t)
	needFMPy(t)
	b := newBench(t)
	for _, c := range []struct{ version, kind, use string }{{"2.0", "cs", "cs"}, {"2.0", "me", "me"}, {"3.0", "cs", "cs"}} {
		r := b.run("systems.export-fmu", `{"file":"models/oscillator.mo","model":"Oscillator","version":"`+c.version+`","kind":"`+c.kind+`"}`)
		near(t, r, "outputs", 2, 0)
		if r.Metrics["fmi_version"].Text != c.version || r.Metrics["platforms"].Text == "" {
			t.Errorf("%+v", r.Metrics)
		}
		data, err := os.ReadFile(filepath.Join(b.p.Root, "runs", r.ID, "work", "Oscillator.fmu"))
		if err != nil {
			t.Fatal(err)
		}
		if err := b.p.WriteBytes("models/osc.fmu", data); err != nil {
			t.Fatal(err)
		}
		r = b.run("systems.fmu-simulate", `{"file":"models/osc.fmu","kind":"`+c.use+`","stop":1.3}`)
		near(t, r, "final_x", oscillator(1.3), 1e-5)
		if r.Metrics["final_v"].Unit != "m/s" {
			t.Errorf("unit %q", r.Metrics["final_v"].Unit)
		}
		r = b.run("systems.fmu-simulate", `{"file":"models/osc.fmu","stop":1,"set":[{"name":"c","value":0}]}`)
		near(t, r, "final_x", 0.1*math.Cos(math.Sqrt(40)), 1e-5)
		if c.use == "cs" {
			r = b.run("systems.co-simulation", `{"components":[{"name":"o","file":"models/osc.fmu"}],"stop":1.3}`)
			near(t, r, "final_o_x", oscillator(1.3), 1e-5)
		}
	}
	b.fails("systems.fmu-simulate", `{"file":"models/osc.fmu","variables":["zz"]}`, "zz")
}

const coupled = `"components":[{"name":"motor","file":"models/motor.mo","model":"Motor"},{"name":"winding","file":"models/winding.mo","model":"Winding"}],
	"connections":[{"from":"motor.loss","to":"winding.loss"},{"from":"winding.temperature","to":"motor.temperature"}]`

func TestCoSimulation(t *testing.T) {
	needOMC(t)
	needFMPy(t)
	b := newBench(t)
	// The same physics as one model is the reference for the transient.
	whole := b.run("systems.motor-thermal", `{"duration":10}`)
	want := metric(t, whole, "final_temperature")
	// The first run exports the two models; the others reuse those FMUs.
	first := b.run("systems.co-simulation", `{"stop":0.1,`+coupled+`}`)
	parts := coupled
	for old, fmu := range map[string]string{`"models/motor.mo","model":"Motor"`: "fmu/motor-1.fmu", `"models/winding.mo","model":"Winding"`: "fmu/winding-2.fmu"} {
		data, err := os.ReadFile(filepath.Join(b.p.Root, "runs", first.ID, "work", fmu))
		if err != nil {
			t.Fatal(err)
		}
		if err := b.p.WriteBytes(fmu, data); err != nil {
			t.Fatal(err)
		}
		parts = strings.Replace(parts, old, `"`+fmu+`"`, 1)
	}
	var errs []float64
	for _, step := range []string{"0.1", "0.05", "0.025"} {
		r := b.run("systems.co-simulation", `{"stop":10,"step":`+step+`,`+parts+`}`)
		errs = append(errs, math.Abs(metric(t, r, "final_winding_temperature")-want))
		near(t, r, "final_motor_speed", metric(t, whole, "final_speed"), 0.2)
	}
	t.Logf("errors at steps 0.1, 0.05 and 0.025 s: %v K of %v", errs, want-20)
	for i := range 2 {
		if ratio := errs[i] / errs[i+1]; ratio < 1.6 || ratio > 2.5 {
			t.Errorf("halving the step divided the error by %.2f, want about 2", ratio)
		}
	}
	for _, method := range []string{"jacobi", "gauss-seidel"} {
		r := b.run("systems.co-simulation", `{"stop":1500,"step":1,"method":"`+method+`",`+parts+`}`)
		near(t, r, "final_winding_temperature", metric(t, whole, "steady_temperature"), 0.001)
		near(t, r, "final_motor_speed", metric(t, whole, "steady_speed"), 0.001)
	}
	b.fails("systems.co-simulation", `{`+strings.Replace(parts, "motor.loss", "motor.K", 1)+`}`, "not an output")
	b.fails("systems.co-simulation", `{`+strings.Replace(parts, `"motor.loss"`, `"fan.loss"`, 1)+`}`, "no component")
}

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, text := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFMUInfoReadsXMLOnly(t *testing.T) {
	b := newBench(t)
	write := func(files map[string]string) {
		t.Helper()
		if err := b.p.WriteBytes("a.fmu", archive(t, files)); err != nil {
			t.Fatal(err)
		}
	}
	const fmi2 = "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n<fmiModelDescription fmiVersion=\"2.0\" modelName=\"Pump\" description=\"K\xfchler\" guid=\"g\">" +
		`<CoSimulation modelIdentifier="Pump"/><TypeDefinitions><SimpleType name="P"><Real unit="Pa"/></SimpleType></TypeDefinitions><ModelVariables>
		<ScalarVariable name="p" valueReference="1" causality="output"><Real declaredType="P"/></ScalarVariable>
		<ScalarVariable name="n" valueReference="2" causality="input" description="speed"><Real unit="rad/s" start="3"/></ScalarVariable>
		<ScalarVariable name="on" valueReference="3" causality="parameter" variability="fixed"><Boolean start="true"/></ScalarVariable>
		</ModelVariables></fmiModelDescription>`
	write(map[string]string{"modelDescription.xml": fmi2, "binaries/linux64/Pump.so": "not a real library", "binaries/win64/Pump.dll": "x"})
	r := b.run("systems.fmu-info", `{"file":"a.fmu"}`)
	near(t, r, "variables", 3, 0)
	near(t, r, "inputs", 1, 0)
	near(t, r, "parameters", 1, 0)
	if r.Metrics["platforms"].Text != "linux64, win64" || len(r.Solvers) != 0 {
		t.Errorf("%+v %+v", r.Metrics, r.Solvers)
	}
	v, err := jobs.LoadView(b.p, r.ID, 0, 0)
	if err != nil || v.Table.Rows[1][1] != "Kühler" {
		t.Errorf("%v %+v", err, v)
	}
	if v, err = jobs.LoadView(b.p, r.ID, 1, 0); err != nil || v.Table.Rows[0][5] != "Pa" || v.Table.Rows[1][4] != "3" {
		t.Errorf("%v %+v", err, v)
	}
	write(map[string]string{"modelDescription.xml": `<fmiModelDescription fmiVersion="3.0" modelName="M" instantiationToken="t"><ModelExchange modelIdentifier="M"/>
		<TypeDefinitions><Float64Type name="T" unit="K"/></TypeDefinitions><ModelVariables><Float64 name="a" valueReference="1" causality="output" declaredType="T"/></ModelVariables></fmiModelDescription>`})
	r = b.run("systems.fmu-info", `{"file":"a.fmu"}`)
	near(t, r, "outputs", 1, 0)
	if len(r.Warnings) == 0 {
		t.Error("an FMU without binaries needs a warning")
	}
	write(map[string]string{"modelDescription.xml": `<!DOCTYPE x [<!ENTITY e SYSTEM "file:///etc/passwd">]><fmiModelDescription fmiVersion="2.0" modelName="M"><Annotation>&e;</Annotation></fmiModelDescription>`})
	b.fails("systems.fmu-info", `{"file":"a.fmu"}`, "entity")
	write(map[string]string{"readme.txt": "hello"})
	b.fails("systems.fmu-info", `{"file":"a.fmu"}`, "no modelDescription.xml")
	if err := b.p.WriteBytes("a.fmu", []byte("not a zip")); err != nil {
		t.Fatal(err)
	}
	b.fails("systems.fmu-info", `{"file":"a.fmu"}`, "not an FMU")
}

func TestCodeNeedsApproval(t *testing.T) {
	for _, id := range []string{"systems.modelica", "systems.export-fmu", "systems.fmu-simulate", "systems.co-simulation"} {
		if o, ok := op.Get(id); !ok || o.Spec().Risk != op.Code {
			t.Errorf("%s must be marked as running code", id)
		}
	}
}

func TestDisplayUnit(t *testing.T) {
	for in, want := range map[string]string{"N.m": "N*m", "kg.m2": "kg*m^2", "W/(m2.K)": "W/(m^2*K)", "Ohm": "ohm", "rad/s": "rad/s", "1": "", "m/s2": "m/s^2", "N.m.s/rad": "N*m*s/rad"} {
		got := displayUnit(in)
		if got != want {
			t.Errorf("displayUnit(%q) = %q, want %q", in, got, want)
		}
		if _, err := units.ParseUnit(got); got != "" && err != nil {
			t.Errorf("%q: %v", got, err)
		}
	}
}

// TestExamples runs every study of an example project; each must pass its
// own checks.
func TestExamples(t *testing.T) {
	needOMC(t)
	needFMPy(t)
	for _, id := range []string{"co-simulation"} {
		b := newBench(t)
		if err := os.RemoveAll(b.p.Root); err != nil {
			t.Fatal(err)
		}
		if err := examples.Copy(id, b.p.Root); err != nil {
			t.Fatal(err)
		}
		list, err := study.List(b.p)
		if err != nil || len(list) == 0 {
			t.Fatal(list, err)
		}
		for _, item := range list {
			s, err := study.Load(b.p, item.ID)
			if err != nil {
				t.Fatal(err)
			}
			r, err := b.m.Submit(jobs.FromStudy(b.p, s, jobs.Actor{Kind: "person", Via: "test"}))
			if err != nil {
				t.Fatalf("%s: %v", item.ID, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			r, err = b.m.Wait(ctx, b.p, r.ID)
			cancel()
			if err != nil || r.Status != jobs.Succeeded || (len(s.Checks) > 0) != (r.Check == checks.Pass) {
				t.Errorf("%s/%s: %s, checks %q, %+v %+v %v", id, item.ID, r.Status, r.Check, r.Error, r.Checks, err)
			}
			if s.Convergence != nil {
				t.Logf("%s/%s: order %v, extrapolated %v", id, item.ID, r.Metrics["convergence_order"].Value, r.Metrics["extrapolated"].Value)
				if p := float64(r.Metrics["convergence_order"].Value); math.Abs(p-1) > 0.1 {
					t.Errorf("%s/%s: order %g, want 1", id, item.ID, p)
				}
			}
		}
	}
}

// OpenModelica exits 0 in both cases, with a result that is not what was asked.
func TestModelicaQuietFailures(t *testing.T) {
	needOMC(t)
	b := newBench(t)
	for f, text := range map[string]string{
		"models/pulse.mo": "model Pulse\n  Real x(start=0, fixed=true);\nequation\n  der(x) = exp(-((time-700)/0.3)^2);\nend Pulse;\n",
		"models/early.mo": "model Early\n  Real x(start=0, fixed=true);\nequation\n  der(x) = 1;\n  when x > 0.5 then\n    terminate(\"done\");\n  end when;\nend Early;\n",
		"models/still.mo": "model Still\n  Real x(start=3, fixed=true);\nequation\n  der(x) = 0;\nend Still;\n",
	} {
		if err := b.p.WriteBytes(f, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	r := b.run("systems.modelica", `{"file":"models/pulse.mo","model":"Pulse","stop":1000}`)
	near(t, r, "final_x", 0.3*math.Sqrt(math.Pi), 1e-5)
	if _, err := tools.NewRegistry().Python("fmpy"); err == nil {
		r = b.run("systems.export-fmu", `{"file":"models/pulse.mo","model":"Pulse","kind":"me_cs"}`)
		data, err := os.ReadFile(filepath.Join(b.p.Root, "runs", r.ID, "work", "Pulse.fmu"))
		if err != nil {
			t.Fatal(err)
		}
		if err := b.p.WriteBytes("models/Pulse.fmu", data); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"me", "cs"} {
			r = b.run("systems.fmu-simulate", `{"file":"models/Pulse.fmu","kind":"`+kind+`","stop":1000,"dt":10,"variables":["x"]}`)
			near(t, r, "final_x", 0.3*math.Sqrt(math.Pi), 1e-5)
		}
	}
	r = b.run("systems.modelica", `{"file":"models/early.mo","model":"Early","stop":2}`)
	if !strings.Contains(strings.Join(r.Warnings, " "), "before the stop time") {
		t.Errorf("no warning about the early end: %q", r.Warnings)
	}
	r = b.run("systems.modelica", `{"file":"models/still.mo","model":"Still","stop":2}`)
	near(t, r, "final_x", 3, 1e-12)
	if len(r.Warnings) == 0 {
		t.Error("a model that does nothing passed without a warning")
	}
}
