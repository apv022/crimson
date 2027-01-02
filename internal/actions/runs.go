package actions

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/units"
)

var runParam = schema.R("run", schema.Str("Run id"))

func runRequest(fields ...schema.Field) *schema.Schema {
	return schema.Obj(append([]schema.Field{projectParam,
		schema.F("study", schema.Str("Study").Doc("A saved study; the other fields override it")),
		schema.F("operation", schema.Str("Operation").Doc("An id from capabilities, such as robot.simulate; needed without a study")),
		schema.F("params", paramsSchema()),
		schema.F("title", schema.Str("Title")),
		schema.F("sweep", sweepSchema()),
		schema.F("optimize", optimizeSchema()),
		schema.F("convergence", convergenceSchema()),
		schema.F("checks", checksSchema()),
		schema.F("then", thenSchema()),
		schema.F("timeout", schema.Qty("Time limit", "s").Range(1, 7*86400)),
	}, fields...)...)
}

// requestFor returns the job request a call describes, or nil if the action
// does not start jobs. The study or earlier run behind it is read only once
// per call, so the judgement whether the call needs approval holds for what
// then runs, whatever happens to the files in between.
func (c *Core) requestFor(call *Call, p *project.Project) (*jobs.Request, error) {
	if call.req != nil {
		return call.req, nil
	}
	req, err := c.buildRequest(call, p)
	if err != nil || req == nil {
		return nil, err
	}
	if ap := call.Reviewed; ap != nil {
		if ap.Request == "" || ap.Request != req.Fingerprint() {
			return nil, Errorf("conflict", "the study or run behind this request changed after it was reviewed; ask again")
		}
		req.ExpectInputs = ap.Inputs
		if req.ExpectInputs == nil {
			req.ExpectInputs = map[string]string{}
		}
	}
	call.req = req
	return req, nil
}

func (c *Core) buildRequest(call *Call, p *project.Project) (*jobs.Request, error) {
	switch call.Action.Name {
	case "run", "validate":
	case "retry", "rerun":
		old, err := c.Jobs.Get(p, str(call.Args, "run"))
		if err != nil {
			return nil, err
		}
		if old.Legacy {
			return nil, Errorf("bad_request", "runs from the old prototype cannot be run again")
		}
		req := jobs.Request{Project: p, Operation: old.Operation, Params: old.Params, Study: old.Study, Title: old.Title,
			Actor: call.Actor, Checks: checksOf(c, p, old)}
		if call.Action.Name == "retry" {
			req.RetryOf = old.ID
		} else {
			req.RerunOf = old.ID
		}
		if old.Kind != "" {
			if old.Study == "" {
				return nil, Errorf("bad_request", "run %s was made of several runs and has no study; start it again with run", old.ID)
			}
			s, err := study.Load(p, old.Study)
			if err != nil {
				return nil, err
			}
			req.Sweep, req.Optimize, req.Convergence, req.Then = s.Sweep, s.Optimize, s.Convergence, s.Then
			req.RerunOf = ""
		}
		req.Timeout = time.Duration(old.Timeout * float64(time.Second))
		return &req, nil
	default:
		return nil, nil
	}

	var req jobs.Request
	if id := str(call.Args, "study"); id != "" {
		s, err := study.Load(p, id)
		if err != nil {
			return nil, noStudy(p, err)
		}
		req = jobs.FromStudy(p, s, call.Actor)
	} else {
		if str(call.Args, "operation") == "" {
			return nil, Errorf("bad_request", "give a study or an operation")
		}
		req = jobs.Request{Project: p, Actor: call.Actor}
	}
	if v := str(call.Args, "operation"); v != "" {
		req.Operation = v
	}
	o, ok := op.Get(req.Operation)
	if !ok {
		return nil, noOperation(req.Operation)
	}
	if v, ok := call.Args["params"].(map[string]any); ok && len(v) > 0 {
		if req.Study == "" || req.Operation != "" && len(req.Params) == 0 {
			req.Params = v
		} else {
			merged := map[string]any{}
			for k, x := range req.Params {
				merged[k] = x
			}
			for k, x := range v {
				merged[k] = x
			}
			req.Params = merged
		}
	}
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	if _, err := o.Spec().Params.ResolveObject(req.Params); err != nil {
		return nil, paramsError(call, o.Spec(), err)
	}
	if v := str(call.Args, "title"); v != "" {
		req.Title = v
	}
	if v, ok := call.Args["sweep"].(map[string]any); ok && len(v) > 0 {
		var w study.Sweep
		if err := into(v, &w); err != nil {
			return nil, Errorf("bad_request", "sweep: %v", err)
		}
		req.Sweep, req.Optimize = &w, nil
	}
	if v, ok := call.Args["optimize"].(map[string]any); ok && len(v) > 0 {
		var o study.Optimize
		if err := into(v, &o); err != nil {
			return nil, Errorf("bad_request", "optimize: %v", err)
		}
		req.Optimize, req.Sweep = &o, nil
	}
	if v, ok := call.Args["convergence"].(map[string]any); ok && len(v) > 0 {
		var cv study.Convergence
		if err := into(v, &cv); err != nil {
			return nil, Errorf("bad_request", "convergence: %v", err)
		}
		req.Convergence = &cv
	}
	if list, ok := call.Args["checks"].([]any); ok && len(list) > 0 {
		var cs []checks.Check
		if err := into(list, &cs); err != nil {
			return nil, Errorf("bad_request", "checks: %v", err)
		}
		for _, ch := range cs {
			if err := ch.Validate(); err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
		}
		req.Checks = append(req.Checks, cs...)
	}
	if list, ok := call.Args["then"].([]any); ok && len(list) > 0 {
		var stages []study.Stage
		if err := into(list, &stages); err != nil {
			return nil, Errorf("bad_request", "then: %v", err)
		}
		req.Then = stages
	}
	// Project requirements that name this study are checked on every run.
	if req.Study != "" {
		for _, r := range Requirements(p) {
			if r.Study == req.Study {
				req.Checks = append(req.Checks, r)
			}
		}
	}
	if t, ok := call.Args["timeout"].(float64); ok && t > 0 {
		req.Timeout = time.Duration(t * float64(time.Second))
	}
	return &req, nil
}

// noStudy names the studies there are.
func noStudy(p *project.Project, err error) error {
	list, lerr := study.List(p)
	if lerr != nil || len(list) == 0 {
		return Errorf("not_found", "%v; the project has no studies yet (save_study)", err)
	}
	var ids []string
	for _, s := range list[:min(len(list), 20)] {
		ids = append(ids, s.ID)
	}
	return Errorf("not_found", "%v; there are: %s", err, strings.Join(ids, ", "))
}

// noOperation points at the operations that an unknown one may have meant.
func noOperation(id string) error {
	domain, _, _ := strings.Cut(id, ".")
	var near []string
	for _, o := range op.All() {
		if n := o.Spec().ID; strings.HasPrefix(n, domain+".") || strings.Contains(n, id) {
			near = append(near, n)
		}
	}
	if len(near) == 0 {
		return Errorf("not_found", "there is no operation %q; the capabilities action lists them", id)
	}
	return Errorf("not_found", "there is no operation %q; near it: %s", id, strings.Join(near[:min(len(near), 20)], ", "))
}

func checksOf(c *Core, p *project.Project, old *jobs.Record) []checks.Check {
	var out []checks.Check
	if old.Study != "" {
		if s, err := study.Load(p, old.Study); err == nil {
			out = s.Checks
		}
		for _, r := range Requirements(p) {
			if r.Study == old.Study {
				out = append(out, r)
			}
		}
	}
	return out
}

// riskOfRun reports whether the operation a run uses can execute code.
func riskOfRun(c *Call) (op.Risk, error) {
	p, err := openArg(c)
	if err != nil {
		return op.Safe, err
	}
	req, err := c.Core.requestFor(c, p)
	if err != nil || req == nil {
		return op.Safe, err
	}
	// A chain is as risky as its riskiest stage.
	risk := op.Safe
	for _, id := range append([]string{req.Operation}, stageOperations(req)...) {
		o, ok := op.Get(id)
		if !ok {
			return op.Safe, Errorf("not_found", "unknown operation %q", id)
		}
		switch o.Spec().Risk {
		case op.Hardware:
			return op.Hardware, nil
		case op.Code:
			risk = op.Code
		}
	}
	return risk, nil
}

func stageOperations(req *jobs.Request) []string {
	var out []string
	for _, st := range req.Then {
		out = append(out, st.Operation)
	}
	return out
}

const maxAgentQueue = 200

func startRun(c *Call) (any, error) {
	p, err := openArg(c)
	if err != nil {
		return nil, err
	}
	req, err := c.Core.requestFor(c, p)
	if err != nil {
		return nil, err
	}
	// An agent in a loop must not fill the disk and the queue.
	if !c.Actor.IsPerson() && c.Core.Jobs.Active() >= maxAgentQueue {
		return nil, Errorf("conflict", "%d runs are queued or running already; wait for some to finish", maxAgentQueue)
	}
	rec, err := c.Core.Jobs.Submit(*req)
	if err != nil {
		return nil, Errorf(Code(err), "%v", err)
	}
	if wait, _ := c.Args["wait"].(float64); wait > 0 {
		ctx, cancel := context.WithTimeout(c.Ctx, time.Duration(min(wait, 55)*float64(time.Second)))
		defer cancel()
		if rec, err = c.Core.Jobs.Wait(ctx, p, rec.ID); err != nil {
			return nil, err
		}
	}
	return runResult(c, rec), nil
}

var waitField = schema.F("wait", schema.Num("Wait").Doc("Seconds to wait for the run to finish (at most 55)").Range(0, 55))

func init() {
	same := runRequest(fullField)
	for _, name := range []string{"sweep", "optimize", "convergence", "checks", "then"} {
		same.Properties[name].As("as in run")
	}
	register(&Action{Name: "validate", Summary: "Check a study or operation without running it: resolved SI parameters, inputs, number of runs and missing tools.",
		Returns: "{ok, operation, runs, inputs, missing}",
		Params:  same,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			req, err := c.Core.requestFor(c, p)
			if err != nil {
				return nil, err
			}
			plan, err := c.Core.Jobs.Plan(*req)
			if err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			if !wantsFull(c) {
				return briefPlan(plan), nil
			}
			return plan, nil
		}})

	register(&Action{Name: "run", Effect: Write, Summary: "Run a study or an operation as a job, and wait for it up to wait seconds. capability has the schema of params.",
		Returns: "{run, status, check, error, summary}, or {approval, status} while the owner has to agree to code",
		Params:  runRequest(waitField, fullField), Risk: riskOfRun, Run: startRun})

	register(&Action{Name: "retry", Effect: Write, Summary: "Run a finished job again with the project's current files.",
		Returns: "the new run, as run does",
		Params:  schema.Obj(projectParam, runParam, waitField, fullField), Risk: riskOfRun, Run: startRun})

	register(&Action{Name: "rerun", Effect: Write, Summary: "Reproduce a run from its saved input snapshot and parameters.",
		Returns: "the new run, as run does",
		Params:  schema.Obj(projectParam, runParam, waitField, fullField), Risk: riskOfRun, Run: startRun})

	register(&Action{Name: "jobs", Summary: "Jobs that are queued or running, across projects.",
		Returns: "a list of {project, run: {id, title, status, progress}}", Quiet: true,
		Run: func(c *Call) (any, error) { return c.Core.Jobs.ActiveRuns(), nil }})

	register(&Action{Name: "runs", Summary: "A project's run history, newest first.",
		Returns: "a list of {id, title, operation, study, status, check}", Quiet: true,
		Params: schema.Obj(projectParam, schema.F("limit", schema.Int("Limit").With(100).Range(1, 2000)), schema.F("study", schema.Str("Only this study"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			list, err := jobs.List(p, 0)
			if err != nil {
				return nil, err
			}
			// A run whose process died is reported as interrupted, not running.
			if slices.ContainsFunc(list, func(x jobs.Summary) bool { return !jobs.Terminal(x.Status) }) {
				if n, _ := c.Core.Jobs.Recover(p); n > 0 {
					if list, err = jobs.List(p, 0); err != nil {
						return nil, err
					}
				}
			}
			if s := str(c.Args, "study"); s != "" {
				list = slices.DeleteFunc(list, func(x jobs.Summary) bool { return x.Study != s })
			}
			limit := int(c.Args["limit"].(float64))
			if len(list) > limit {
				list = list[:limit]
			}
			return list, nil
		}})

	register(&Action{Name: "get_run", Summary: "A run: status, and metrics, checks, warnings, views and files as lines; with provenance when full.",
		Returns: "{run, status, check, error, summary}", Quiet: true,
		Params: schema.Obj(projectParam, runParam, waitField, fullField, schema.F("metrics", schema.Str("Only these metrics").Doc("In the short form: names or patterns separated by commas, such as peak_*,tool_error"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			id := str(c.Args, "run")
			if r, err := c.Core.Jobs.Get(p, id); err == nil && !jobs.Terminal(r.Status) {
				_, _ = c.Core.Jobs.Recover(p)
			}
			if wait, _ := c.Args["wait"].(float64); wait > 0 {
				ctx, cancel := context.WithTimeout(c.Ctx, time.Duration(wait*float64(time.Second)))
				defer cancel()
				r, err := c.Core.Jobs.Wait(ctx, p, id)
				if err != nil {
					return nil, Errorf("not_found", "%v", err)
				}
				return runResult(c, r), nil
			}
			r, err := c.Core.Jobs.Get(p, id)
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			return runResult(c, r), nil
		}})

	register(&Action{Name: "run_log", Summary: "Solver output of a run from an offset; offset -1 reads the tail.",
		Returns: "{text, next}; pass next as offset", Quiet: true,
		Params: schema.Obj(projectParam, runParam, schema.F("offset", schema.Int("Offset").With(0)), schema.F("limit", schema.Int("Bytes").With(65536).Range(1, 1<<20))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			text, next, err := jobs.Log(p, str(c.Args, "run"), int64(c.Args["offset"].(float64)), int(c.Args["limit"].(float64)))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			return map[string]any{"text": text, "next": next}, nil
		}})

	register(&Action{Name: "telemetry", Summary: "Live samples of a run that reports them, from index after: time and named values.",
		Returns: "{samples: [{t, v}], next}; pass next as after", Quiet: true,
		Params: schema.Obj(projectParam, runParam, schema.F("after", schema.Int("First sample").With(0).AtLeast(0)), schema.F("limit", schema.Int("Samples").With(2000).Range(1, 20000))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			samples, next, err := jobs.Telemetry(p, str(c.Args, "run"), int(c.Args["after"].(float64)), int(c.Args["limit"].(float64)))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			return map[string]any{"samples": samples, "next": next}, nil
		}})

	register(&Action{Name: "view", Summary: "One result view (plot, table, mesh, field, animation or 3-D scene). samples reads single curves.",
		Returns: "a description of it, or with full its data", Quiet: true,
		Params: schema.Obj(projectParam, runParam, schema.F("index", schema.Int("View").With(0).AtLeast(0)), schema.F("max_points", schema.Int("Points per series").Doc("Thins long series; 0 keeps all. Without it 2000, and 100 in the short form for agents").Range(0, 1_000_000)), fullField),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			full := wantsFull(c)
			points := 2000
			if !full {
				points = 100
			}
			if n, ok := c.Args["max_points"].(float64); ok {
				points = int(n)
			}
			v, err := jobs.LoadView(p, str(c.Args, "run"), int(c.Args["index"].(float64)), points)
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			if !full {
				return briefView(v), nil
			}
			return v, nil
		}})

	register(&Action{Name: "artifact", Summary: "Read a file a run produced (text or base64, up to 4 MB). offset and limit read a part of it; agents get 32 KiB at a time.",
		Returns: "{text or base64}, and {size, next} when cut; pass next as offset", Quiet: true,
		Params: schema.Obj(projectParam, runParam, schema.R("path", schema.Str("File")), schema.F("offset", schema.Int("First byte").With(0).AtLeast(0)), schema.F("limit", schema.Int("Bytes").Range(1, 4<<20))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			root, rel, err := ArtifactPath(p, str(c.Args, "run"), str(c.Args, "path"))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			b, err := safepath.ReadIn(root, rel, 4<<20)
			if err != nil {
				return nil, Errorf("bad_request", "%v (download it from the web page instead)", err)
			}
			out := map[string]any{}
			text := !strings.ContainsRune(string(b), 0) && validUTF8(b)
			size, limit := len(b), 4<<20
			if !c.Actor.IsPerson() {
				limit = 32 << 10
			}
			if n, ok := c.Args["limit"].(float64); ok {
				limit = int(n)
			}
			from := min(int(c.Args["offset"].(float64)), size)
			to := min(from+limit, size)
			if text {
				// Cut between characters.
				for from > 0 && from < size && !utf8.RuneStart(b[from]) {
					from--
				}
				for to < size && to > from && !utf8.RuneStart(b[to]) {
					to--
				}
			}
			if b = b[from:to]; to < size || from > 0 {
				out["size"], out["next"] = size, to
			}
			if text {
				out["text"] = string(b)
			} else {
				out["base64"] = base64.StdEncoding.EncodeToString(b)
			}
			return out, nil
		}})

	register(&Action{Name: "cancel", Effect: Write, Summary: "Stop a queued or running job.",
		Returns: "{cancelled}", Params: schema.Obj(projectParam, runParam),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			if err := c.Core.Jobs.Cancel(p, str(c.Args, "run")); err != nil {
				return nil, Errorf("conflict", "%v", err)
			}
			return map[string]any{"cancelled": str(c.Args, "run")}, nil
		}})

	register(&Action{Name: "pause", Effect: Write, Summary: "Suspend a running solver.",
		Returns: "{paused}", Params: schema.Obj(projectParam, runParam),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			if err := c.Core.Jobs.Pause(p, str(c.Args, "run")); err != nil {
				return nil, Errorf("conflict", "%v", err)
			}
			return map[string]any{"paused": str(c.Args, "run")}, nil
		}})

	register(&Action{Name: "resume", Effect: Write, Summary: "Continue a paused solver.",
		Returns: "{resumed}", Params: schema.Obj(projectParam, runParam),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			if err := c.Core.Jobs.Resume(p, str(c.Args, "run")); err != nil {
				return nil, Errorf("conflict", "%v", err)
			}
			return map[string]any{"resumed": str(c.Args, "run")}, nil
		}})

	register(&Action{Name: "delete_run", Effect: Destructive, Summary: "Delete a finished run and its files.",
		Returns: "{deleted}, or {approval, status} while the owner has to agree", Params: schema.Obj(projectParam, runParam),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			if err := c.Core.Jobs.Delete(p, str(c.Args, "run")); err != nil {
				return nil, Errorf("conflict", "%v", err)
			}
			return map[string]any{"deleted": str(c.Args, "run")}, nil
		}})

	register(&Action{Name: "compare", Summary: "Compare runs: metrics side by side and, when full, matching plots overlaid.",
		Returns: "{runs, metrics, same}: a line for each metric that differs", Quiet: true,
		Params: schema.Obj(projectParam, schema.R("runs", schema.ArrayOf("Run ids", schema.Str("Run"))), fullField,
			schema.F("metrics", schema.Str("Only these metrics").Doc("In the short form: names or patterns separated by commas"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			var ids []string
			for _, v := range c.Args["runs"].([]any) {
				ids = append(ids, v.(string))
			}
			full, err := Compare(p, ids)
			if err != nil || wantsFull(c) {
				return full, err
			}
			return briefCompare(full, str(c.Args, "metrics")), nil
		}})

	register(&Action{Name: "export", Effect: Write, Summary: "Export a run into reports/: its plotted data as CSV, or the whole run as a zip.",
		Returns: "{path, size}",
		Params:  schema.Obj(projectParam, runParam, schema.F("format", schema.Pick("Format", "csv", "zip"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			return Export(p, str(c.Args, "run"), str(c.Args, "format"))
		}})
}

func validUTF8(b []byte) bool { return strings.ToValidUTF8(string(b), "") == string(b) }

// ArtifactPath resolves a file of a run, inside its work folder or the run
// record itself, to a folder and a name for safepath.OpenIn.
func ArtifactPath(p *project.Project, run, rel string) (root, name string, err error) {
	root, err = jobs.Dir(p, run)
	if err != nil {
		return "", "", err
	}
	if rel != "run.json" && rel != "output.log" {
		root = filepath.Join(root, "work")
	}
	_, err = safepath.Resolve(root, rel, false)
	if errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("there is no file %q in run %s", rel, run)
	}
	return root, rel, err
}

// Comparison is the result of comparing runs.
type Comparison struct {
	Runs  []jobs.Summary `json:"runs"`
	Views []op.View      `json:"views"`
}

// Compare lines up metrics and overlays plots that share a title.
func Compare(p *project.Project, ids []string) (*Comparison, error) {
	if len(ids) < 2 || len(ids) > 12 {
		return nil, Errorf("bad_request", "compare 2 to 12 runs")
	}
	var recs []*jobs.Record
	for _, id := range ids {
		r, err := jobs.ReadRecord(p, id)
		if err != nil {
			return nil, Errorf("not_found", "%v", err)
		}
		recs = append(recs, r)
	}
	out := &Comparison{}
	names := map[string]string{}
	var order []string
	for _, r := range recs {
		out.Runs = append(out.Runs, r.Summary())
		for n, m := range r.Metrics {
			if _, ok := names[n]; !ok {
				names[n] = m.Unit
				order = append(order, n)
			}
		}
	}
	sort.Strings(order)
	cols := []op.Column{{Name: "metric"}, {Name: "unit"}}
	labels := make([]string, len(recs))
	for i, r := range recs {
		labels[i] = fmt.Sprintf("%s · %s", r.Title, r.ID[max(0, len(r.ID)-6):])
		cols = append(cols, op.Column{Name: labels[i]})
	}
	// Against the first run: the largest change, in the metric's unit and in per cent.
	name := "difference"
	if len(recs) > 2 {
		name = "largest difference"
	}
	cols = append(cols, op.Column{Name: name}, op.Column{Name: "relative to the first", Unit: "%"})
	var rows [][]any
	for _, n := range order {
		row := []any{n, names[n]}
		base, worst, two := math.NaN(), 0.0, false
		for i, r := range recs {
			m, ok := r.Metrics[n]
			if !ok {
				row = append(row, nil)
				continue
			}
			if m.Text != "" {
				row = append(row, m.Text)
				continue
			}
			v := float64(m.Value)
			if m.Unit != names[n] {
				c, err := units.Convert(fmt.Sprintf("%g %s", v, m.Unit), names[n])
				if err != nil { // the same name for another quantity
					row = append(row, fmt.Sprintf("%g %s", v, m.Unit))
					continue
				}
				v = c
			}
			row = append(row, jsonx.Float(v))
			if i == 0 {
				base = v
			} else if !math.IsNaN(base) && !math.IsNaN(v) {
				two = true
				if math.Abs(v-base) > math.Abs(worst) {
					worst = v - base
				}
			}
		}
		var diff, share any
		if two {
			diff = jsonx.Float(worst)
			if worst == 0 {
				share = 0.0
			} else if base != 0 { // no percentage of nothing
				share = jsonx.Float(worst / math.Abs(base) * 100)
			}
		}
		rows = append(rows, append(row, diff, share))
	}
	if len(rows) > 0 {
		out.Views = append(out.Views, op.TableView("Metrics", cols, rows))
	}

	plots := map[string]*op.Plot{}
	var titles []string
	for i, r := range recs {
		for _, ref := range r.Views {
			if ref.Type != op.ViewPlot {
				continue
			}
			v, err := jobs.LoadView(p, r.ID, ref.Index, 1500)
			if err != nil || v.Plot == nil {
				continue
			}
			g := plots[v.Title]
			if g == nil {
				c := *v.Plot
				c.Series = nil
				g = &c
				plots[v.Title] = g
				titles = append(titles, v.Title)
			}
			if len(g.Series) > 48 {
				continue
			}
			for _, s := range v.Plot.Series {
				s.Name = labels[i] + ": " + s.Name
				g.Series = append(g.Series, s)
			}
		}
	}
	for _, t := range titles {
		if len(out.Views) >= 10 {
			break
		}
		out.Views = append(out.Views, op.View{Type: op.ViewPlot, Title: t, Plot: plots[t]})
	}
	return out, nil
}

// Export writes a run's data or whole folder into reports/.
func Export(p *project.Project, id, format string) (any, error) {
	r, err := jobs.ReadRecord(p, id)
	if err != nil {
		return nil, Errorf("not_found", "%v", err)
	}
	var rel string
	var data []byte
	switch format {
	case "csv":
		data, err = csvOf(p, r)
		rel = path.Join("reports", "export-"+id+".csv")
	case "zip":
		data, err = zipOf(p, id)
		rel = path.Join("reports", "run-"+id+".zip")
	default:
		return nil, Errorf("bad_request", "format is csv or zip")
	}
	if err != nil {
		return nil, err
	}
	if err := p.WriteBytes(rel, data); err != nil {
		return nil, err
	}
	return map[string]any{"path": rel, "size": len(data)}, nil
}

// csvOf writes every plotted series and table as blocks of CSV.
func csvOf(p *project.Project, r *jobs.Record) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	num := func(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
	n := 0
	for _, ref := range r.Views {
		v, err := jobs.LoadView(p, r.ID, ref.Index, 0)
		if err != nil {
			return nil, err
		}
		switch {
		case v.Plot != nil:
			for _, s := range v.Plot.Series {
				x := label(v.Plot.X.Label, v.Plot.X.Unit)
				unit := s.Unit
				if unit == "" {
					unit = v.Plot.Y.Unit
				}
				_ = w.Write([]string{safeCell(v.Title + " / " + s.Name), ""})
				_ = w.Write([]string{safeCell(x), safeCell(label(s.Name, unit))})
				for i := range min(len(s.X), len(s.Y)) {
					_ = w.Write([]string{num(s.X[i]), num(s.Y[i])})
				}
				_ = w.Write([]string{})
				n++
			}
		case v.Table != nil:
			head := make([]string, len(v.Table.Columns))
			for i, c := range v.Table.Columns {
				head[i] = safeCell(label(c.Name, c.Unit))
			}
			_ = w.Write([]string{safeCell(v.Title)})
			_ = w.Write(head)
			for _, row := range v.Table.Rows {
				out := make([]string, len(row))
				for i, c := range row {
					switch x := c.(type) {
					case float64:
						out[i] = num(x)
					case nil:
					default:
						out[i] = safeCell(fmt.Sprint(x))
					}
				}
				_ = w.Write(out)
			}
			_ = w.Write([]string{})
			n++
		}
	}
	if n == 0 {
		return nil, Errorf("bad_request", "this run has no plotted data or tables")
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func label(name, unit string) string {
	if unit == "" {
		return name
	}
	return name + " [" + unit + "]"
}

// safeCell stops spreadsheet programs from treating text as a formula.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return "'" + s
		}
	}
	return s
}

func zipOf(p *project.Project, id string) ([]byte, error) {
	dir, err := jobs.Dir(p, id)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	total := int64(0)
	err = filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == ".crimson" || n == ".home" || n == ".tmp" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(dir, full)
		// The run may still be going and can swap this file for a link.
		in, info, err := safepath.OpenIn(dir, filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		defer in.Close()
		total += info.Size()
		if total > 200<<20 {
			return errors.New("the run is too large to zip here (over 200 MB)")
		}
		f, err := z.Create(id + "/" + filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		_, err = io.Copy(f, io.LimitReader(in, info.Size()))
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
