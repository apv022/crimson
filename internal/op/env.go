package op

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

// Env is what an operation may touch while running: its parameters, its
// working folder and the external tools, always through the sandbox.
type Env struct {
	Work    string         // absolute working folder; inputs are copied into it
	Params  map[string]any // resolved parameters (quantities already in canonical units)
	Tools   *tools.Registry
	Sandbox *sandbox.Runner
	Limits  sandbox.Limits

	// Log receives everything the solvers print plus the adapter's notes.
	Log io.Writer
	// Progress, if set, is told how far along the job is (0 to 1).
	Progress func(fraction float64, message string)
	// Sample, if set, receives the live telemetry a solver script prints.
	Sample func(json.RawMessage)
	// OnProcess, if set, is told about each solver process so the job can be
	// paused or cancelled.
	OnProcess func(*sandbox.Process)

	mu      sync.Mutex
	used    []tools.Tool
	sandbox string
	usage   Usage
}

// Usage sums what the solver processes consumed.
type Usage struct {
	Processes int   `json:"processes"`
	WallMs    int64 `json:"wallMs"`
	UserCPUMs int64 `json:"userCpuMs"`
	SysCPUMs  int64 `json:"sysCpuMs"`
	MaxRSSKB  int64 `json:"maxRssKB"`
}

// ToolsUsed lists the external programs this run used.
func (e *Env) ToolsUsed() []tools.Tool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.used)
}

// ResourceUsage reports the totals and the isolation used.
func (e *Env) ResourceUsage() (Usage, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.usage, e.sandbox
}

// Logf writes a line of the adapter's own into the run log.
func (e *Env) Logf(format string, a ...any) {
	if e.Log != nil {
		fmt.Fprintf(e.Log, "[crimson] "+format+"\n", a...)
	}
}

// Report publishes progress.
func (e *Env) Report(fraction float64, message string) {
	if e.Progress != nil {
		e.Progress(max(0, min(1, fraction)), message)
	}
}

// Float returns a numeric parameter (0 when absent).
func (e *Env) Float(name string) float64 {
	f, _ := e.Params[name].(float64)
	return f
}

// Int returns a whole-number parameter.
func (e *Env) Int(name string) int { return int(e.Float(name)) }

// Str returns a text parameter.
func (e *Env) Str(name string) string {
	s, _ := e.Params[name].(string)
	return s
}

// Bool returns a true/false parameter.
func (e *Env) Bool(name string) bool {
	b, _ := e.Params[name].(bool)
	return b
}

// Floats returns a list of numbers.
func (e *Env) Floats(name string) []float64 {
	list, _ := e.Params[name].([]any)
	out := make([]float64, 0, len(list))
	for _, v := range list {
		if f, ok := v.(float64); ok {
			out = append(out, f)
		}
	}
	return out
}

// Decode converts a parameter into v through JSON.
func (e *Env) Decode(name string, v any) error {
	b, err := json.Marshal(e.Params[name])
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Path turns a relative name into an absolute one inside the working folder.
func (e *Env) Path(rel string) (string, error) {
	return safepath.Join(e.Work, rel)
}

// Input returns the absolute path of the copied input file named by a file
// parameter, or "" when it was not given.
func (e *Env) Input(name string) (string, error) {
	rel := e.Str(name)
	if rel == "" {
		return "", nil
	}
	return safepath.Resolve(e.Work, rel, false)
}

// Write creates a file in the working folder.
func (e *Env) Write(rel string, data []byte) (string, error) {
	return safepath.CreateIn(e.Work, rel, bytes.NewReader(data), 0o644)
}

// Create is Write for content that does not fit in memory comfortably, with
// the permissions of the original.
func (e *Env) Create(rel string, src io.Reader, mode os.FileMode) (string, error) {
	return safepath.CreateIn(e.Work, rel, src, mode)
}

// Mkdir makes a folder in the working folder. Use it, Write and Remove rather
// than the os package once any program has run: programs can leave links that
// lead out of the run, and Crimson itself is not in the sandbox.
func (e *Env) Mkdir(rel string) (string, error) {
	return safepath.MkdirIn(e.Work, rel, 0o755)
}

// Remove deletes a file or folder of the working folder.
func (e *Env) Remove(rel string) error { return safepath.RemoveIn(e.Work, rel) }

// ReadJSON decodes a JSON file of the working folder into v.
func (e *Env) ReadJSON(rel string, v any) error {
	b, err := e.Read(rel, jsonx.MaxRecord)
	if err != nil {
		return err
	}
	if err := json.NewDecoder(bytes.NewReader(b)).Decode(v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(rel), err)
	}
	return nil
}

// Read reads a file from the working folder, refusing links that lead out.
func (e *Env) Read(rel string, limit int64) ([]byte, error) {
	return safepath.ReadIn(e.Work, rel, limit)
}

// Tool finds an external program and records it in the run's provenance.
func (e *Env) Tool(id string) (*tools.Tool, error) {
	t, err := e.Tools.Find(id)
	if err != nil {
		return nil, err
	}
	e.note(*t)
	return t, nil
}

// Python finds an interpreter with the modules and records it.
func (e *Env) Python(modules ...string) (*tools.Tool, error) {
	t, err := e.Tools.Python(modules...)
	if err != nil {
		return nil, err
	}
	e.note(*t)
	return t, nil
}

func (e *Env) note(t tools.Tool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, u := range e.used {
		if u.Path == t.Path {
			return
		}
	}
	e.used = append(e.used, t)
}

// ExitError reports a solver that failed.
type ExitError struct {
	Tool   string
	Result *sandbox.Result
	Tail   string
}

func (e *ExitError) Error() string {
	why := "exited with code " + strconv.Itoa(e.Result.ExitCode)
	switch {
	case e.Result.Limit != "":
		why = "was stopped because " + e.Result.Limit
	case e.Result.TimedOut:
		why = "ran past its time limit and was stopped"
	case e.Result.Signal != "":
		why = "was stopped by signal " + e.Result.Signal
	}
	msg := e.Tool + " " + why
	if e.Tail != "" {
		msg += ":\n" + e.Tail
	}
	return msg
}

// maxSample bounds one line of live telemetry.
const maxSample = 16 << 10

// Exec runs a solver inside the working folder. A non-zero exit is an
// *ExitError carrying the last lines of output. Lines of the form
// "@@progress 0.4 message" update the job's progress and "@@sample {json}"
// gives live telemetry; neither is logged.
func (e *Env) Exec(ctx context.Context, t *tools.Tool, c sandbox.Cmd) (*sandbox.Result, error) {
	c.Path = cmpOr(c.Path, t.Path)
	if c.Dir == "" {
		c.Dir = e.Work
	} else if rel, err := filepath.Rel(e.Work, c.Dir); err != nil {
		return nil, err
	} else if rel != "." {
		if _, err := safepath.Resolve(e.Work, filepath.ToSlash(rel), false); err != nil {
			return nil, err
		}
	}
	c.Env = append(slices.Clone(t.Env), c.Env...)
	c.ReadOnly = append(append(slices.Clone(t.ReadOnly), t.Path), c.ReadOnly...)
	c.PathDirs = append(c.PathDirs, filepath.Dir(t.Path))
	var tail []string
	onLine := func(_, line string) {
		if rest, ok := strings.CutPrefix(line, "@@progress "); ok {
			frac, msg, _ := strings.Cut(rest, " ")
			if f, err := strconv.ParseFloat(frac, 64); err == nil {
				e.Report(f, msg)
				return
			}
		}
		if rest, ok := strings.CutPrefix(line, "@@sample "); ok {
			if e.Sample != nil && len(rest) <= maxSample && json.Valid([]byte(rest)) {
				e.Sample(json.RawMessage(rest))
			}
			return
		}
		if e.Log != nil {
			fmt.Fprintln(e.Log, line)
		}
		tail = append(tail, line)
		if len(tail) > 30 {
			tail = tail[1:]
		}
	}
	p, err := e.Sandbox.Start(ctx, c, e.Limits, onLine)
	if err != nil {
		return nil, err
	}
	if e.OnProcess != nil {
		e.OnProcess(p)
	}
	res, err := p.Wait()
	if res != nil {
		e.mu.Lock()
		e.usage.Processes++
		e.usage.WallMs += res.Wall.Milliseconds()
		e.usage.UserCPUMs += res.UserCPU.Milliseconds()
		e.usage.SysCPUMs += res.SysCPU.Milliseconds()
		e.usage.MaxRSSKB = max(e.usage.MaxRSSKB, res.MaxRSSKB)
		e.sandbox = res.Sandbox
		e.mu.Unlock()
	}
	if err != nil {
		return res, err
	}
	if ctx.Err() != nil {
		return res, context.Cause(ctx)
	}
	if res.ExitCode != 0 || res.TimedOut || res.Limit != "" {
		return res, &ExitError{Tool: t.Name, Result: res, Tail: strings.Join(lastLines(tail, 12), "\n")}
	}
	return res, nil
}

func lastLines(l []string, n int) []string {
	if len(l) > n {
		return l[len(l)-n:]
	}
	return l
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// scriptMemoryMB is three quarters of the computer's memory, or 8 GB when that
// is unknown. It bounds address space, of which Python and its libraries use
// little beyond what they fill.
var scriptMemoryMB = sync.OnceValue(func() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err == nil {
		if _, rest, ok := strings.Cut(string(b), "MemTotal:"); ok {
			if f := strings.Fields(rest); len(f) > 0 {
				if kb, err := strconv.Atoi(f[0]); err == nil {
					return max(4096, kb/1024*3/4)
				}
			}
		}
	}
	return 8192
})

// Script runs an embedded Python adapter. The script gets two arguments, a
// JSON file of parameters and a path where it must write a JSON Result. lib
// holds extra modules (file name to source) placed next to the script.
func (e *Env) Script(ctx context.Context, py *tools.Tool, name, source string, lib map[string]string, params any) (*Result, error) {
	for f, src := range lib {
		if _, err := e.Write(".crimson/"+f, []byte(src)); err != nil {
			return nil, err
		}
	}
	script, err := e.Write(".crimson/"+name+".py", []byte(source))
	if err != nil {
		return nil, err
	}
	if params == nil {
		params = e.Params
	}
	b, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	in, err := e.Write(".crimson/"+name+".params.json", b)
	if err != nil {
		return nil, err
	}
	result := ".crimson/" + name + ".result.json"
	if err := e.Remove(result); err != nil {
		return nil, err
	}
	out, err := e.Path(result)
	if err != nil {
		return nil, err
	}
	// The numbers of a safe operation come from anyone, and a huge one must
	// fail this run rather than exhaust the computer.
	if limits := e.Limits; limits.MemoryMB == 0 {
		e.Limits.MemoryMB = scriptMemoryMB()
		defer func() { e.Limits = limits }()
	}
	_, err = e.Exec(ctx, py, sandbox.Cmd{Args: []string{"-E", script, in, out}})
	res := &Result{}
	rerr := e.ReadJSON(result, res)
	if err != nil {
		var x *ExitError
		if errors.As(err, &x) && rerr == nil && len(res.Diagnostics) > 0 {
			return res, errors.New(res.Diagnostics[0].Message)
		}
		return nil, err
	}
	if rerr != nil {
		return nil, fmt.Errorf("%s did not produce a result: %w", name, rerr)
	}
	return res, nil
}
