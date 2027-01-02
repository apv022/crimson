package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
)

// Limits on what one run keeps.
const (
	maxLogBytes    = 20 << 20
	maxArtifacts   = 400
	maxHashBytes   = 128 << 20
	maxInputBytes  = 256 << 20
	maxInputFiles  = 4000
	defaultTimeout = 30 * time.Minute
	// DefaultTimeout is the time limit of a run that names none.
	DefaultTimeout = defaultTimeout
)

// Manager owns the running jobs.
type Manager struct {
	Hub     *events.Hub
	Tools   *tools.Registry
	Sandbox *sandbox.Runner
	Build   string // Crimson version recorded in runs

	slots chan struct{}
	ctx   context.Context
	stop  context.CancelCauseFunc
	wg    sync.WaitGroup

	mu   sync.Mutex
	live map[string]*live
}

type live struct {
	mu      sync.Mutex
	rec     *Record
	project *project.Project
	cancel  context.CancelCauseFunc
	proc    *sandbox.Process
	paused  bool
	done    chan struct{}
	log     *logWriter
}

var (
	errCancelled = errors.New("cancelled")
	errShutdown  = errors.New("crimson is shutting down")
)

// NewManager creates a manager that runs at most concurrency jobs at once
// (0 picks half the CPUs, at least 2).
func NewManager(hub *events.Hub, reg *tools.Registry, sb *sandbox.Runner, concurrency int) *Manager {
	if concurrency <= 0 {
		concurrency = max(2, runtime.NumCPU()/2)
	}
	ctx, stop := context.WithCancelCause(context.Background())
	return &Manager{Hub: hub, Tools: reg, Sandbox: sb, slots: make(chan struct{}, concurrency), ctx: ctx, stop: stop, live: map[string]*live{}}
}

// Request asks for a new run.
type Request struct {
	Project     *project.Project
	Operation   string
	Params      map[string]any
	Study       string
	Title       string
	Actor       Actor
	Checks      []checks.Check
	Assumptions []string
	Sweep       *study.Sweep
	Optimize    *study.Optimize
	Convergence *study.Convergence
	Then        []study.Stage // further operations chained after this one
	Timeout     time.Duration
	RetryOf     string
	// RerunOf reuses the input snapshot of an earlier run.
	RerunOf string
	// ExpectInputs, when set, requires inputs to match these hashes (what an
	// approver saw).
	ExpectInputs map[string]string

	parent string
	point  *SweepPoint
}

// FromStudy fills a request from a study.
func FromStudy(p *project.Project, s *study.Study, actor Actor) Request {
	title := s.Title
	if title == "" {
		title = s.ID
	}
	return Request{Project: p, Operation: s.Operation, Params: s.Params, Study: s.ID, Title: title, Actor: actor,
		Checks: s.Checks, Assumptions: s.Assumptions, Sweep: s.Sweep, Optimize: s.Optimize, Convergence: s.Convergence, Then: s.Then}
}

func key(p *project.Project, id string) string { return p.ID + "/" + id }

// Plan is what a request will do, checked without running anything.
type Plan struct {
	Operation op.Spec           `json:"operation"`
	Resolved  map[string]any    `json:"resolved"`
	Inputs    map[string]string `json:"inputs"` // path to sha256
	Runs      int               `json:"runs"`
	Missing   []string          `json:"missing,omitempty"` // tools that are not available
}

// InputRoot is the folder a request's input files come from: the project, or
// the saved copies of the run it reproduces.
func (r *Request) InputRoot() (string, error) {
	if r.RerunOf == "" {
		return r.Project.Root, nil
	}
	dir, err := Dir(r.Project, r.RerunOf)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "work"), nil
}

// Fingerprint identifies what a request will execute, apart from the contents
// of its input files, which Plan.Inputs covers.
func (r *Request) Fingerprint() string {
	b, _ := json.Marshal([]any{r.Operation, r.Params, r.Sweep, r.Optimize, r.Timeout, r.RerunOf, r.Then})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Plan validates a request and hashes its inputs.
func (m *Manager) Plan(request Request) (*Plan, error) {
	req := &request
	o, ok := op.Get(req.Operation)
	if !ok {
		return nil, fmt.Errorf("unknown operation %q", req.Operation)
	}
	spec := o.Spec()
	// The study's own rules also check every value a sweep or search will use.
	s := study.Study{Operation: req.Operation, Params: req.Params, Sweep: req.Sweep, Optimize: req.Optimize, Convergence: req.Convergence}
	_, resolved, err := s.Validate()
	if err != nil {
		return nil, err
	}
	plan := &Plan{Operation: spec, Resolved: resolved, Inputs: map[string]string{}, Runs: 1, Missing: m.Missing(spec)}
	if req.Sweep != nil {
		values, err := req.Sweep.Expand()
		if err != nil {
			return nil, err
		}
		plan.Runs = len(values)
	}
	if req.Optimize != nil {
		plan.Runs = optimizeRuns(req.Optimize)
	}
	root, err := req.InputRoot()
	if err != nil {
		return nil, err
	}
	hash := func(_, rel string, _ *schemaT) error {
		files, err := inputFiles(root, rel)
		if err != nil {
			return err
		}
		for _, f := range files {
			if plan.Inputs[f] != "" {
				continue
			}
			sum, _, err := hashFile(filepath.Join(root, filepath.FromSlash(f)))
			if err != nil {
				return err
			}
			plan.Inputs[f] = sum
		}
		return nil
	}
	// Files that the inputs name, such as meshes, are inputs too.
	linked := func(params map[string]any) error {
		more, err := op.Linked(o, projectReader(root), params)
		if err != nil {
			return err
		}
		for _, rel := range more {
			if err := hash("linked", rel, nil); err != nil {
				return err
			}
		}
		return nil
	}
	if err := spec.Params.Walk(resolved, hash); err != nil {
		return nil, err
	}
	if err := linked(resolved); err != nil {
		return nil, err
	}
	// A sweep can go over files, which then are inputs as well.
	if req.Sweep != nil {
		values, err := req.Sweep.Expand()
		if err != nil {
			return nil, err
		}
		for _, v := range values {
			p, err := study.Set(req.Params, req.Sweep.Param, v)
			if err != nil {
				return nil, err
			}
			if p, err = spec.Params.ResolveObject(p); err != nil {
				return nil, err
			}
			if err := spec.Params.Walk(p, hash); err != nil {
				return nil, err
			}
			if err := linked(p); err != nil {
				return nil, err
			}
		}
	}
	// Stages are part of what runs: their files and tools count too.
	for _, st := range StageRequests(*req) {
		p, err := m.Plan(st)
		if err != nil {
			return nil, fmt.Errorf("stage %s: %w", st.Operation, err)
		}
		plan.Runs += p.Runs
		for path, sum := range p.Inputs {
			plan.Inputs[path] = sum
		}
		for _, x := range p.Missing {
			if !slices.Contains(plan.Missing, x) {
				plan.Missing = append(plan.Missing, x)
			}
		}
	}
	return plan, nil
}

// Missing lists the tools an operation needs that are not available.
func (m *Manager) Missing(spec op.Spec) []string {
	var out []string
	for _, need := range spec.Needs {
		if mods, ok := strings.CutPrefix(need, "python:"); ok {
			if _, err := m.Tools.Python(strings.Split(mods, ",")...); err != nil {
				out = append(out, err.Error())
			}
			continue
		}
		if need == "python" {
			if _, err := m.Tools.Python(); err != nil {
				out = append(out, err.Error())
			}
			continue
		}
		if _, err := m.Tools.Find(need); err != nil {
			out = append(out, err.Error())
		}
	}
	return out
}

// Submit validates, snapshots inputs, records the run as queued and starts it
// when a slot is free. It returns without waiting.
func (m *Manager) Submit(req Request) (*Record, error) {
	if len(req.Then) > 0 {
		return m.submitPipeline(req)
	}
	if req.Sweep != nil || req.Optimize != nil {
		return m.submitMulti(req)
	}
	o, ok := op.Get(req.Operation)
	if !ok {
		return nil, fmt.Errorf("unknown operation %q", req.Operation)
	}
	spec := o.Spec()
	resolved, err := spec.Params.ResolveObject(req.Params)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", spec.ID, err)
	}
	rec, dir, err := m.create(req, spec)
	if err != nil {
		return nil, err
	}
	rec.Resolved = resolved
	source, err := req.InputRoot()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	work := filepath.Join(dir, "work")
	err = spec.Params.Walk(resolved, func(path, rel string, _ *schemaT) error {
		inputs, err := snapshot(source, work, rel)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		rec.Inputs = appendInputs(rec.Inputs, inputs)
		return nil
	})
	if err == nil {
		// The copy of a file that names others is read, so what runs is what
		// was named.
		var more []string
		more, err = op.Linked(o, linkedReader(work, source), resolved)
		for _, rel := range more {
			if err != nil {
				break
			}
			if slices.ContainsFunc(rec.Inputs, func(in Input) bool { return in.Path == rel }) {
				continue
			}
			var inputs []Input
			if inputs, err = snapshot(source, work, rel); err == nil {
				rec.Inputs = appendInputs(rec.Inputs, inputs)
			}
		}
	}
	if err == nil && req.ExpectInputs != nil {
		err = sameInputs(rec.Inputs, req.ExpectInputs, req.parent != "")
	}
	if err == nil && req.RerunOf != "" {
		var old *Record
		if old, err = ReadRecord(req.Project, req.RerunOf); err == nil && !old.Legacy {
			err = sameInputs(rec.Inputs, hashes(old.Inputs), false)
			if err != nil {
				err = fmt.Errorf("the saved inputs of %s changed: %w", req.RerunOf, err)
			}
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	l := m.register(req.Project, rec)
	if err := m.save(l); err != nil {
		m.unregister(l)
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(m.ctx)
	l.cancel = cancel
	m.publish(l)
	m.wg.Add(1)
	go m.execute(ctx, l, o, req)
	return l.snapshot(), nil
}

func (m *Manager) create(req Request, spec op.Spec) (*Record, string, error) {
	if req.Project == nil {
		return nil, "", errors.New("no project")
	}
	if err := m.ctx.Err(); err != nil {
		return nil, "", context.Cause(m.ctx)
	}
	runs, err := req.Project.Resolve("runs", true)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(runs, 0o755); err != nil {
		return nil, "", err
	}
	var id, dir string
	for range 5 {
		id = NewID()
		dir = filepath.Join(runs, id)
		if err = os.Mkdir(dir, 0o755); err == nil || !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return nil, "", err
	}
	if err := os.Mkdir(filepath.Join(dir, "work"), 0o755); err != nil {
		return nil, "", err
	}
	title := req.Title
	if title == "" {
		title = spec.Title
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = spec.Timeout
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	rec := &Record{Format: Format, ID: id, Title: title, Operation: spec.ID, Study: req.Study, Status: Queued, Actor: req.Actor,
		Created: time.Now().UTC(), Params: req.Params, Timeout: timeout.Seconds(), Assumptions: slices.Concat(spec.Assumptions, req.Assumptions),
		Parent: req.parent, Point: req.point, RetryOf: req.RetryOf, RerunOf: req.RerunOf, Owner: self(), Build: m.Build}
	return rec, dir, nil
}

func (m *Manager) register(p *project.Project, rec *Record) *live {
	l := &live{rec: rec, project: p, done: make(chan struct{})}
	m.mu.Lock()
	m.live[key(p, rec.ID)] = l
	m.mu.Unlock()
	return l
}

func (m *Manager) unregister(l *live) {
	m.mu.Lock()
	delete(m.live, key(l.project, l.rec.ID))
	m.mu.Unlock()
}

func (m *Manager) get(p *project.Project, id string) *live {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[key(p, id)]
}

func (l *live) dir() string { return filepath.Join(l.project.Root, "runs", l.rec.ID) }

func (l *live) snapshot() *Record {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, _ := json.Marshal(l.rec)
	var r Record
	_ = json.Unmarshal(b, &r)
	return &r
}

func (l *live) update(fn func(r *Record)) {
	l.mu.Lock()
	fn(l.rec)
	l.mu.Unlock()
}

func (m *Manager) save(l *live) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return jsonx.WriteFile(filepath.Join(l.dir(), "run.json"), l.rec, 0o644)
}

func (m *Manager) publish(l *live) {
	s := l.snapshot().Summary()
	m.Hub.Publish(events.Event{Type: "run", Project: l.project.ID, Run: s.ID, Data: s})
}

func (m *Manager) execute(ctx context.Context, l *live, o op.Operation, req Request) {
	defer m.wg.Done()
	defer close(l.done)
	defer m.unregister(l)
	defer l.cancel(nil)

	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		m.finish(l, context.Cause(ctx), nil, nil, req)
		return
	}
	if ctx.Err() != nil {
		m.finish(l, context.Cause(ctx), nil, nil, req)
		return
	}

	logPath := filepath.Join(l.dir(), "output.log")
	logw, err := newLogWriter(logPath, func(off int64, text string) {
		m.Hub.Publish(events.Event{Type: "log", Project: l.project.ID, Run: l.rec.ID, Data: map[string]any{"offset": off, "text": text}})
	})
	if err != nil {
		m.finish(l, err, nil, nil, req)
		return
	}
	l.mu.Lock()
	l.log = logw
	l.rec.Status, l.rec.Started = Running, time.Now().UTC()
	timeout := time.Duration(l.rec.Timeout * float64(time.Second))
	resolved := l.rec.Resolved
	l.mu.Unlock()
	_ = m.save(l)
	m.publish(l)

	lastProgress := time.Time{}
	samples := newSampler(l.dir(), func(first int, batch []json.RawMessage) {
		m.Hub.Publish(events.Event{Type: "telemetry", Project: l.project.ID, Run: l.rec.ID, Data: map[string]any{"first": first, "samples": batch}})
	})
	env := &op.Env{
		Work: filepath.Join(l.dir(), "work"), Params: resolved, Tools: m.Tools, Sandbox: m.Sandbox,
		Limits: sandbox.Limits{Timeout: timeout}, Log: logw,
		Progress: func(f float64, msg string) {
			l.update(func(r *Record) { r.Progress, r.Message = f, msg })
			if time.Since(lastProgress) > 250*time.Millisecond || f >= 1 {
				lastProgress = time.Now()
				m.publish(l)
			}
		},
		Sample: samples.Add,
		OnProcess: func(p *sandbox.Process) {
			l.mu.Lock()
			l.proc = p
			paused := l.paused
			l.mu.Unlock()
			if paused {
				_ = p.Pause()
			}
		},
	}
	if w := m.Sandbox.Warning(); w != "" {
		fmt.Fprintln(logw, "warning: "+w)
	}
	if !l.rec.Actor.IsPerson() {
		ctx = sandbox.ForAgent(ctx)
	}
	runCtx, cancel := context.WithTimeoutCause(ctx, timeout, errTimeout)
	defer cancel()
	result, err := runSafely(runCtx, o, env)
	samples.Close()
	if runCtx.Err() != nil && err != nil {
		err = context.Cause(runCtx)
	}
	logw.Close()
	m.finish(l, err, result, env, req)
}

var errTimeout = errors.New("the run passed its time limit")

func runSafely(ctx context.Context, o op.Operation, env *op.Env) (res *op.Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			buf := make([]byte, 8<<10)
			env.Logf("internal error: %v\n%s", p, buf[:runtime.Stack(buf, false)])
			err = fmt.Errorf("internal error in %s: %v", o.Spec().ID, p)
		}
	}()
	return o.Run(ctx, env)
}

func classify(err error) (string, *RunError) {
	var missing *tools.MissingError
	var exit *op.ExitError
	switch {
	case err == nil:
		return Succeeded, nil
	case errors.Is(err, errCancelled):
		return Cancelled, &RunError{Code: "cancelled", Message: "cancelled"}
	case errors.Is(err, errShutdown):
		return Interrupted, &RunError{Code: "internal", Message: "Crimson stopped while this run was active; retry to run it again"}
	case errors.Is(err, errTimeout):
		return TimedOut, &RunError{Code: "timeout", Message: err.Error()}
	case errors.As(err, &missing):
		return Failed, &RunError{Code: "missing_tool", Message: err.Error()}
	case errors.As(err, &exit):
		if exit.Result.TimedOut {
			return TimedOut, &RunError{Code: "timeout", Message: err.Error()}
		}
		return Failed, &RunError{Code: "solver", Message: err.Error()}
	}
	return Failed, &RunError{Code: "solver", Message: err.Error()}
}

func (m *Manager) finish(l *live, err error, result *op.Result, env *op.Env, req Request) {
	status, runErr := classify(err)
	dir := l.dir()
	var views []ViewRef
	var artifacts []Artifact
	if result != nil {
		var verr error
		views, verr = writeViews(dir, result.Views)
		if verr != nil && status == Succeeded {
			status, runErr = Failed, &RunError{Code: "internal", Message: verr.Error()}
		}
	}
	artifacts = collect(filepath.Join(dir, "work"), l.snapshot().Inputs)
	l.update(func(r *Record) {
		r.Status, r.Error, r.Finished = status, runErr, time.Now().UTC()
		r.Views, r.Artifacts = views, artifacts
		if status == Succeeded {
			r.Progress, r.Message = 1, ""
		}
		if result != nil {
			r.Metrics, r.Diagnostics = result.Metrics, result.Diagnostics
			r.Warnings = append(result.Warnings, undefined(result.Metrics)...)
			for _, a := range result.Assumptions {
				if !slices.Contains(r.Assumptions, a) {
					r.Assumptions = append(r.Assumptions, a)
				}
			}
		}
		if status == Succeeded {
			for _, c := range req.Checks {
				r.Checks = append(r.Checks, checks.Evaluate(c, r.Metrics))
			}
			r.Check = checks.Worst(r.Checks)
		}
		if env != nil {
			for _, t := range env.ToolsUsed() {
				r.Solvers = append(r.Solvers, Solver{Name: t.Name, Version: t.Version, Path: t.Path})
			}
			r.Usage, r.Sandbox = env.ResourceUsage()
		}
		r.Owner = nil
	})
	if runErr != nil {
		m.appendLog(l, "[crimson] "+runErr.Message+"\n")
	}
	if err := m.save(l); err != nil {
		m.Hub.Publish(events.Event{Type: "activity", Project: l.project.ID, Run: l.rec.ID, Data: map[string]string{"error": "could not save run: " + err.Error()}})
	}
	m.publish(l)
}

// undefined warns about metrics without a finite value, which a solver can
// report for a solution that has blown up. A metric with text explains itself,
// and so does one whose description says when it is null.
func undefined(metrics map[string]op.Metric) []string {
	var names []string
	for n, mt := range metrics {
		if v := float64(mt.Value); mt.Text == "" && !strings.Contains(mt.Description, "(null") && (math.IsNaN(v) || math.IsInf(v, 0)) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	return []string{"no finite value for " + strings.Join(names, ", ")}
}

func (m *Manager) appendLog(l *live, text string) {
	f, err := os.OpenFile(filepath.Join(l.dir(), "output.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(text)
}

func writeViews(dir string, views []op.View) ([]ViewRef, error) {
	if len(views) == 0 {
		return nil, nil
	}
	if len(views) > 64 {
		views = views[:64]
	}
	if err := os.MkdirAll(filepath.Join(dir, "views"), 0o755); err != nil {
		return nil, err
	}
	refs := make([]ViewRef, 0, len(views))
	for i, v := range views {
		if err := jsonx.WriteFile(filepath.Join(dir, "views", strconv.Itoa(i)+".json"), v, 0o644); err != nil {
			return refs, fmt.Errorf("view %q: %w", v.Title, err)
		}
		refs = append(refs, ViewRef{Index: i, Type: v.Type, Title: v.Title})
	}
	return refs, nil
}

var artifactKinds = map[string]string{
	".csv": "csv", ".json": "json", ".txt": "text", ".log": "log", ".dat": "data", ".frd": "frd", ".inp": "calculix",
	".msh": "mesh", ".geo": "gmsh", ".stl": "stl", ".step": "step", ".stp": "step", ".glb": "gltf", ".gltf": "gltf",
	".raw": "spice-raw", ".cir": "netlist", ".png": "image", ".svg": "image", ".vtk": "vtk", ".elf": "firmware", ".hex": "firmware",
	".fmu": "fmu", ".mat": "matlab", ".npz": "numpy", ".dxf": "dxf", ".off": "mesh", ".3mf": "mesh", ".sta": "log", ".cvg": "log",
}

// collect lists the files a run left in its work folder, leaving out the
// copied inputs and Crimson's own helpers.
func collect(work string, inputs []Input) []Artifact {
	in := hashes(inputs)
	var out []Artifact
	_ = filepath.WalkDir(work, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != work && (name == ".crimson" || name == ".home" || name == ".tmp") {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || len(out) >= maxArtifacts {
			return nil
		}
		rel, _ := filepath.Rel(work, path)
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return nil
		}
		a := Artifact{Path: rel, Bytes: info.Size(), Kind: artifactKinds[strings.ToLower(filepath.Ext(rel))]}
		if a.Kind == "" {
			a.Kind = "file"
		}
		if info.Size() <= maxHashBytes {
			a.SHA256, _, _ = hashFile(path)
		}
		if want, ok := in[rel]; ok && want == a.SHA256 {
			return nil
		}
		out = append(out, a)
		return nil
	})
	return out
}

func hashFile(path string) (string, int64, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return "", 0, err
	}
	if !st.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// inputFiles expands a file or folder parameter into project-relative files.
func inputFiles(root, rel string) ([]string, error) {
	abs, err := safepath.Resolve(root, rel, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no file %q in the project", rel)
	}
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	clean, _ := safepath.Clean(rel)
	// These hold Crimson's helper scripts and the solver's HOME in the run
	// folder; an input there could be picked up as code (json.py, *.pth).
	if top, _, _ := strings.Cut(clean, "/"); top == ".crimson" || top == ".home" || top == ".tmp" {
		return nil, fmt.Errorf("%q is a reserved folder; keep inputs somewhere else in the project", top)
	}
	if !st.IsDir() {
		return []string{clean}, nil
	}
	var out []string
	var total int64
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != abs && (d.Name() == ".git" || d.Name() == "runs") {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		if len(out) >= maxInputFiles || total > maxInputBytes {
			return fmt.Errorf("%q is too large to use as an input folder", rel)
		}
		r, _ := filepath.Rel(root, path)
		out = append(out, filepath.ToSlash(r))
		return nil
	})
	return out, err
}

// projectReader reads files of a folder for op.Linker.
func projectReader(root string) func(string) ([]byte, error) {
	return func(rel string) ([]byte, error) {
		return safepath.ReadIn(root, rel, maxInputBytes)
	}
}

// linkedReader prefers the copy already taken for the run.
func linkedReader(work, source string) func(string) ([]byte, error) {
	copied, from := projectReader(work), projectReader(source)
	return func(rel string) ([]byte, error) {
		if b, err := copied(rel); err == nil {
			return b, nil
		}
		return from(rel)
	}
}

// snapshot copies an input file or folder into the run's work folder.
func snapshot(source, work, rel string) ([]Input, error) {
	files, err := inputFiles(source, rel)
	if err != nil {
		return nil, err
	}
	out := make([]Input, 0, len(files))
	for _, f := range files {
		data, err := safepath.ReadIn(source, f, maxInputBytes)
		if err != nil {
			return nil, err
		}
		dst, err := safepath.Resolve(work, f, true)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		out = append(out, Input{Path: f, SHA256: hex.EncodeToString(sum[:]), Bytes: int64(len(data))})
	}
	return out, nil
}

func appendInputs(all, more []Input) []Input {
	for _, in := range more {
		if !slices.ContainsFunc(all, func(x Input) bool { return x.Path == in.Path }) {
			all = append(all, in)
		}
	}
	return all
}

func hashes(inputs []Input) map[string]string {
	m := map[string]string{}
	for _, in := range inputs {
		m[in.Path] = in.SHA256
	}
	return m
}

// sameInputs compares a snapshot with what was reviewed. part allows a run to
// use only some of it, as each child of a sweep over files does.
func sameInputs(got []Input, want map[string]string, part bool) error {
	have := hashes(got)
	for path, sum := range want {
		if _, used := have[path]; part && !used {
			continue
		}
		if have[path] != sum {
			return fmt.Errorf("%s is not the version that was reviewed", path)
		}
	}
	for path := range have {
		if _, ok := want[path]; !ok {
			return fmt.Errorf("%s was added since the review", path)
		}
	}
	return nil
}

// Cancel stops a queued or running run.
func (m *Manager) Cancel(p *project.Project, id string) error {
	l := m.get(p, id)
	if l == nil {
		r, err := ReadRecord(p, id)
		if err != nil {
			return err
		}
		if Terminal(r.Status) {
			return fmt.Errorf("run %s already %s", id, r.Status)
		}
		return fmt.Errorf("run %s is not running here", id)
	}
	l.cancel(errCancelled)
	l.mu.Lock()
	children := slices.Clone(l.rec.Children)
	l.mu.Unlock()
	for _, c := range children {
		if cl := m.get(p, c); cl != nil {
			cl.cancel(errCancelled)
		}
	}
	return nil
}

// Pause suspends the solver process of a running job.
func (m *Manager) Pause(p *project.Project, id string) error {
	return m.setPaused(p, id, true)
}

// Resume continues a paused job.
func (m *Manager) Resume(p *project.Project, id string) error {
	return m.setPaused(p, id, false)
}

func (m *Manager) setPaused(p *project.Project, id string, paused bool) error {
	l := m.get(p, id)
	if l == nil {
		return fmt.Errorf("run %s is not active", id)
	}
	l.mu.Lock()
	status, proc, kind := l.rec.Status, l.proc, l.rec.Kind
	l.mu.Unlock()
	if kind != "" {
		return errors.New("pause the individual runs of a sweep")
	}
	switch {
	case paused && status != Running:
		return fmt.Errorf("only a running job can pause (this one is %s)", status)
	case !paused && status != Paused:
		return fmt.Errorf("the job is not paused (it is %s)", status)
	}
	// Between two solver processes (or before the first) there is nothing to
	// stop yet: the run is marked, and the next process starts suspended.
	var err error
	if proc != nil && !isDone(proc) {
		if paused {
			err = proc.Pause()
		} else {
			err = proc.Resume()
		}
	}
	if err != nil {
		return err
	}
	l.update(func(r *Record) {
		l.paused = paused
		if paused {
			r.Status = Paused
		} else {
			r.Status = Running
		}
	})
	_ = m.save(l)
	m.publish(l)
	return nil
}

func isDone(p *sandbox.Process) bool {
	select {
	case <-p.Done():
		return true
	default:
		return false
	}
}

// Get returns a run, preferring the live state.
func (m *Manager) Get(p *project.Project, id string) (*Record, error) {
	if l := m.get(p, id); l != nil {
		return l.snapshot(), nil
	}
	return ReadRecord(p, id)
}

// Wait blocks until the run is final or ctx ends, then returns it.
func (m *Manager) Wait(ctx context.Context, p *project.Project, id string) (*Record, error) {
	if l := m.get(p, id); l != nil {
		select {
		case <-l.done:
		case <-ctx.Done():
			return l.snapshot(), nil
		}
	}
	return ReadRecord(p, id)
}

// Active counts jobs that are queued or running.
func (m *Manager) Active() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.live)
}

// ActiveRuns lists live run summaries across projects.
func (m *Manager) ActiveRuns() []map[string]any {
	m.mu.Lock()
	ls := make([]*live, 0, len(m.live))
	for _, l := range m.live {
		ls = append(ls, l)
	}
	m.mu.Unlock()
	out := make([]map[string]any, 0, len(ls))
	for _, l := range ls {
		out = append(out, map[string]any{"project": l.project.ID, "run": l.snapshot().Summary()})
	}
	return out
}

// Delete removes a finished run.
func (m *Manager) Delete(p *project.Project, id string) error {
	if m.get(p, id) != nil {
		return fmt.Errorf("run %s is still active; cancel it first", id)
	}
	dir, err := Dir(p, id)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Recover marks runs left queued or running by a process that no longer
// exists as interrupted. Call it when opening a project.
func (m *Manager) Recover(p *project.Project) (int, error) {
	list, err := List(p, 0)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range list {
		if Terminal(s.Status) || s.Legacy || m.get(p, s.ID) != nil {
			continue
		}
		r, err := ReadRecord(p, s.ID)
		// It may have finished since it was listed: then it has no owner either.
		if err != nil || Terminal(r.Status) || alive(r.Owner) {
			continue
		}
		r.Status, r.Finished = Interrupted, time.Now().UTC()
		r.Error = &RunError{Code: "internal", Message: "Crimson stopped while this run was active; retry to run it again"}
		r.Owner = nil
		dir, err := Dir(p, s.ID)
		if err != nil {
			continue
		}
		if err := jsonx.WriteFile(filepath.Join(dir, "run.json"), r, 0o644); err != nil {
			return n, err
		}
		n++
		m.Hub.Publish(events.Event{Type: "run", Project: p.ID, Run: r.ID, Data: r.Summary()})
	}
	return n, nil
}

// Close stops every job and waits for them to record their end.
func (m *Manager) Close(ctx context.Context) {
	m.stop(errShutdown)
	done := make(chan struct{})
	go func() { m.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Log returns the run log from offset, and the next offset.
func Log(p *project.Project, id string, offset int64, limit int) (string, int64, error) {
	dir, err := Dir(p, id)
	if err != nil {
		return "", 0, err
	}
	f, _, err := safepath.OpenIn(dir, "output.log")
	if errors.Is(err, fs.ErrNotExist) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if limit <= 0 || limit > 1<<20 {
		limit = 256 << 10
	}
	if offset < 0 { // the last "limit" bytes
		offset = max(0, st.Size()-int64(limit))
	}
	if offset > st.Size() {
		offset = st.Size()
	}
	buf := make([]byte, min(int64(limit), st.Size()-offset))
	n, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", 0, err
	}
	return strings.ToValidUTF8(string(buf[:n]), "?"), offset + int64(n), nil
}

// LoadView reads one view, thinning long series to at most maxPoints so
// that previews stay small. maxPoints 0 keeps everything.
func LoadView(p *project.Project, id string, index, maxPoints int) (*op.View, error) {
	dir, err := Dir(p, id)
	if err != nil {
		return nil, err
	}
	var v op.View
	b, err := safepath.ReadIn(dir, "views/"+strconv.Itoa(index)+".json", jsonx.MaxRecord)
	if err == nil {
		err = json.Unmarshal(b, &v)
	}
	if errors.Is(err, fs.ErrNotExist) {
		legacy, lerr := legacyViewsOf(dir)
		if lerr == nil && index >= 0 && index < len(legacy) {
			v, err = legacy[index], nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("run %s has no view %d", id, index)
	}
	if err != nil {
		return nil, err
	}
	if maxPoints > 0 && v.Plot != nil {
		for i := range v.Plot.Series {
			s := &v.Plot.Series[i]
			s.X, s.Y = Decimate(s.X, s.Y, maxPoints)
		}
	}
	return &v, nil
}

// Decimate reduces a series to at most n points, keeping the minimum and
// maximum of each bucket so that peaks survive.
func Decimate(x, y []float64, n int) ([]float64, []float64) {
	if n < 4 || len(x) <= n || len(x) != len(y) {
		return x, y
	}
	buckets := (n - 2) / 2
	ox := []float64{x[0]}
	oy := []float64{y[0]}
	span := float64(len(x)-2) / float64(buckets)
	for b := range buckets {
		lo := 1 + int(math.Floor(float64(b)*span))
		hi := min(len(x)-1, 1+int(math.Floor(float64(b+1)*span)))
		if lo >= hi {
			continue
		}
		iMin, iMax := lo, lo
		for i := lo; i < hi; i++ {
			if y[i] < y[iMin] || math.IsNaN(y[iMin]) {
				iMin = i
			}
			if y[i] > y[iMax] || math.IsNaN(y[iMax]) {
				iMax = i
			}
		}
		a, c := min(iMin, iMax), max(iMin, iMax)
		ox, oy = append(ox, x[a]), append(oy, y[a])
		if c != a {
			ox, oy = append(ox, x[c]), append(oy, y[c])
		}
	}
	last := len(x) - 1
	return append(ox, x[last]), append(oy, y[last])
}
