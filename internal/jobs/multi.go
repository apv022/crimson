package jobs

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/units"
)

// Sweeps and searches are parent runs that submit ordinary child runs, so
// every point keeps its own inputs, log, views and provenance.

const (
	kindSweep    = "sweep"
	kindOptimize = "optimize"
)

func optimizeRuns(o *study.Optimize) int {
	n := o.Runs
	if n <= 0 {
		n = 20
	}
	return min(max(n, 4), 100)
}

func (m *Manager) submitMulti(req Request) (*Record, error) {
	o, ok := op.Get(req.Operation)
	if !ok {
		return nil, fmt.Errorf("unknown operation %q", req.Operation)
	}
	spec := o.Spec()
	resolved, err := spec.Params.ResolveObject(req.Params)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", spec.ID, err)
	}
	var values []any
	kind := kindSweep
	switch {
	case req.Sweep != nil && req.Optimize != nil:
		return nil, errors.New("choose a sweep or an optimization, not both")
	case req.Sweep != nil:
		if values, err = req.Sweep.Expand(); err != nil {
			return nil, err
		}
		for _, v := range values {
			p, err := study.Set(req.Params, req.Sweep.Param, v)
			if err != nil {
				return nil, err
			}
			if _, err := spec.Params.ResolveObject(p); err != nil {
				return nil, fmt.Errorf("sweep value %v: %w", v, err)
			}
		}
	default:
		kind = kindOptimize
		if _, _, _, err := searchBounds(req.Optimize); err != nil {
			return nil, err
		}
	}
	rec, dir, err := m.create(req, spec)
	if err != nil {
		return nil, err
	}
	rec.Kind, rec.Resolved = kind, resolved
	_ = dir
	l := m.register(req.Project, rec)
	if err := m.save(l); err != nil {
		m.unregister(l)
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(m.ctx)
	l.cancel = cancel
	m.publish(l)
	m.wg.Add(1)
	go m.coordinate(ctx, l, req, values)
	return l.snapshot(), nil
}

// coordinate runs the children of a sweep or search. It holds no job slot.
func (m *Manager) coordinate(ctx context.Context, l *live, req Request, values []any) {
	defer m.wg.Done()
	defer close(l.done)
	defer m.unregister(l)
	defer l.cancel(nil)
	l.update(func(r *Record) { r.Status, r.Started = Running, time.Now().UTC() })
	_ = m.save(l)
	m.publish(l)

	var children []*Record
	var result *op.Result
	var err error
	if l.rec.Kind == kindSweep {
		children, err = m.sweep(ctx, l, req, values)
		if err == nil {
			result = sweepResult(req, children, values)
		}
	} else {
		result, children, err = m.optimize(ctx, l, req)
	}
	if ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	failed := 0
	for _, c := range children {
		if c.Status != Succeeded {
			failed++
		}
	}
	if err == nil && failed > 0 {
		err = fmt.Errorf("%d of %d runs did not succeed", failed, len(children))
	}
	// Parent checks apply to parent metrics (convergence, best value); each
	// child already recorded the study's checks on its own metrics.
	var parentChecks []checks.Check
	if result != nil {
		for _, c := range req.Checks {
			if _, ok := result.Metrics[c.Metric]; ok || parentMetric(req, c.Metric) {
				parentChecks = append(parentChecks, c)
			}
		}
	}
	preq := req
	preq.Checks = parentChecks
	m.finish(l, err, result, nil, preq)
	l.update(func(r *Record) {
		worst := r.Check
		for _, c := range children {
			for _, o := range c.Checks {
				if o.Status == checks.Fail {
					worst = checks.Fail
				} else if o.Status == checks.Unknown && worst != checks.Fail {
					worst = checks.Unknown
				} else if worst == "" {
					worst = checks.Pass
				}
			}
		}
		r.Check = worst
	})
	_ = m.save(l)
	m.publish(l)
}

// parentMetric says whether a sweep or search reports the metric itself.
func parentMetric(req Request, name string) bool {
	switch name {
	case "runs":
		return req.Sweep != nil
	case "relative_change", "convergence_order", "extrapolated", "discretization_error":
		return req.Convergence != nil
	case "best_value", "evaluations":
		return req.Optimize != nil
	}
	return req.Optimize != nil && name == "best_"+shortParam(req.Optimize.Param)
}

func (m *Manager) child(l *live, req Request, params map[string]any, point SweepPoint) (*Record, error) {
	c := req
	c.Params, c.Sweep, c.Optimize, c.Convergence = params, nil, nil, nil
	c.parent, c.point = l.rec.ID, &point
	// A check on what only the sweep can report is judged there; on a child it
	// would always be unknown.
	c.Checks = slices.DeleteFunc(slices.Clone(req.Checks), func(k checks.Check) bool { return parentMetric(req, k.Metric) })
	c.Title = fmt.Sprintf("%s (%s = %v)", l.rec.Title, sweptName(req.Params, point.Param), point.Value)
	r, err := m.Submit(c)
	if err != nil {
		return nil, err
	}
	l.update(func(p *Record) { p.Children = append(p.Children, r.ID) })
	_ = m.save(l)
	return r, nil
}

func (m *Manager) wait(ctx context.Context, l *live, id string) (*Record, error) {
	if c := m.get(l.project, id); c != nil {
		select {
		case <-c.done:
		case <-ctx.Done():
			c.cancel(context.Cause(ctx))
			<-c.done
		}
	}
	return ReadRecord(l.project, id)
}

func (m *Manager) sweep(ctx context.Context, l *live, req Request, values []any) ([]*Record, error) {
	ids := make([]string, 0, len(values))
	for i, v := range values {
		if ctx.Err() != nil {
			break
		}
		params, err := study.Set(req.Params, req.Sweep.Param, v)
		if err != nil {
			return nil, err
		}
		c, err := m.child(l, req, params, SweepPoint{Param: req.Sweep.Param, Value: v, Index: i, Count: len(values)})
		if err != nil {
			return nil, err
		}
		ids = append(ids, c.ID)
	}
	var children []*Record
	for i, id := range ids {
		c, err := m.wait(ctx, l, id)
		if err != nil {
			return children, err
		}
		children = append(children, c)
		done := float64(i+1) / float64(len(values))
		l.update(func(r *Record) { r.Progress, r.Message = done, fmt.Sprintf("%d of %d runs finished", i+1, len(values)) })
		m.publish(l)
	}
	return children, nil
}

// shortParam turns "components[R1].value" into "R1".
func shortParam(p string) string {
	if i := strings.IndexByte(p, '['); i >= 0 {
		if j := strings.IndexByte(p[i:], ']'); j > 0 {
			return p[i+1 : i+j]
		}
	}
	if i := strings.LastIndexByte(p, '.'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// sweptName is what people call the swept value: the name of an override
// rather than "value" when it was given by its index.
func sweptName(params map[string]any, p string) string {
	if item, last, ok := strings.Cut(p, ".value"); ok && last == "" && !strings.HasSuffix(item, "]") {
		if name, err := study.Lookup(params, item+".name"); err == nil {
			if s, ok := name.(string); ok && s != "" {
				return s
			}
		}
	}
	return shortParam(p)
}

// sweepResult collects each child's metrics into a table, plots every metric
// against the swept value and overlays matching child plots.
func sweepResult(req Request, children []*Record, values []any) *op.Result {
	res := &op.Result{}
	param := sweptName(req.Params, req.Sweep.Param)
	var names []string
	units_ := map[string]string{}
	for _, c := range children {
		for n, mt := range c.Metrics {
			if _, ok := units_[n]; !ok {
				names = append(names, n)
				units_[n] = mt.Unit
			}
		}
	}
	sort.Strings(names)
	cols := []op.Column{{Name: param}}
	for _, n := range names {
		cols = append(cols, op.Column{Name: n, Unit: units_[n]})
	}
	cols = append(cols, op.Column{Name: "status"}, op.Column{Name: "run"})
	var rows [][]any
	for i, c := range children {
		row := []any{values[i]}
		for _, n := range names {
			if mt, ok := c.Metrics[n]; ok {
				if mt.Text != "" {
					row = append(row, mt.Text)
				} else {
					row = append(row, mt.Value)
				}
			} else {
				row = append(row, nil)
			}
		}
		status := c.Status
		if c.Check == checks.Fail {
			status += ", check failed"
		}
		rows = append(rows, append(row, status, c.ID))
	}
	res.Add(op.TableView("Sweep of "+param, cols, rows))

	xs := make([]float64, len(values))
	xunit := ""
	numeric := true
	for i, v := range values {
		f, u, ok := study.Numeric(v)
		if !ok {
			numeric = false
			break
		}
		if i == 0 {
			xunit = u
		} else if u != xunit {
			f2, err := units.Convert(v, xunit)
			if err != nil {
				numeric = false
				break
			}
			f = f2
		}
		xs[i] = f
	}
	if numeric {
		// The plots are few, so what the checks look at comes first and what
		// the swept value does not change comes not at all.
		plotted := slices.Clone(names)
		checked := map[string]bool{}
		for _, c := range req.Checks {
			checked[c.Metric] = true
		}
		slices.SortStableFunc(plotted, func(a, b string) int {
			switch {
			case checked[a] == checked[b]:
				return 0
			case checked[a]:
				return -1
			}
			return 1
		})
		for _, n := range plotted {
			ys := make([]float64, len(children))
			finite, varies := 0, false
			for i, c := range children {
				ys[i] = math.NaN()
				if mt, ok := c.Metrics[n]; ok && c.Status == Succeeded && mt.Text == "" {
					ys[i] = float64(mt.Value)
					varies = varies || ys[i] != float64(children[0].Metrics[n].Value)
					finite++
				}
			}
			if finite < 2 || !varies && !checked[n] {
				continue
			}
			s := op.Line(n, xs, ys)
			s.Style = "line"
			v := op.PlotView(n+" vs "+param, param, xunit, n, units_[n], s)
			v.Plot.X.Log = req.Sweep.Log
			res.Add(v)
			if len(res.Views) >= 13 {
				break
			}
		}
	}
	if req.Convergence != nil {
		convergence(res, req, children, xs, numeric)
	}
	res.Set("runs", op.M(float64(len(children)), "", "runs in the sweep"))
	return res
}

// convergence estimates the observed order of accuracy from the three finest
// successful runs and extrapolates (Richardson).
func convergence(res *op.Result, req Request, children []*Record, sizes []float64, numeric bool) {
	name := req.Convergence.Metric
	if !numeric {
		res.Warnings = append(res.Warnings, "convergence needs numeric sweep values")
		return
	}
	type point struct{ h, f float64 }
	var pts []point
	unit := ""
	for i, c := range children {
		mt, ok := c.Metrics[name]
		if !ok || c.Status != Succeeded || !(sizes[i] > 0) {
			continue
		}
		h := sizes[i]
		if req.Convergence.Size == "n" {
			h = 1 / h
		}
		pts = append(pts, point{h, float64(mt.Value)})
		unit = mt.Unit
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].h > pts[j].h }) // coarse to fine
	if len(pts) >= 2 {
		a, b := pts[len(pts)-2], pts[len(pts)-1]
		if b.f != 0 {
			res.Set("relative_change", op.M(math.Abs((b.f-a.f)/b.f), "", "change in "+name+" between the two finest runs"))
		}
	}
	if len(pts) < 3 {
		res.Warnings = append(res.Warnings, "three successful resolutions are needed to estimate the order of convergence")
		return
	}
	c, b, a := pts[len(pts)-3], pts[len(pts)-2], pts[len(pts)-1]
	r1, r2 := c.h/b.h, b.h/a.h
	e1, e2 := c.f-b.f, b.f-a.f
	if e1*e2 <= 0 || r1 <= 1 || r2 <= 1 {
		res.Warnings = append(res.Warnings, "the metric does not converge monotonically, so no order can be estimated")
		return
	}
	// Solve e1/e2 = (r1^p r2^p - r2^p) / (r2^p - 1) for p by bisection.
	f := func(p float64) float64 {
		return (math.Pow(r1*r2, p)-math.Pow(r2, p))/(math.Pow(r2, p)-1) - e1/e2
	}
	lo, hi := 1e-3, 12.0
	if f(lo)*f(hi) > 0 {
		res.Warnings = append(res.Warnings, "the finest runs are not yet in the asymptotic range")
		return
	}
	for range 100 {
		mid := (lo + hi) / 2
		if f(lo)*f(mid) <= 0 {
			hi = mid
		} else {
			lo = mid
		}
	}
	p := (lo + hi) / 2
	exact := a.f - e2/(math.Pow(r2, p)-1)
	res.Set("convergence_order", op.M(p, "", "observed order of accuracy for "+name))
	res.Set("extrapolated", op.M(exact, unit, "Richardson extrapolation of "+name))
	if exact != 0 {
		res.Set("discretization_error", op.M(math.Abs((a.f-exact)/exact), "", "estimated relative error of the finest run"))
	}
	var hs, errs []float64
	for _, q := range pts {
		hs = append(hs, q.h)
		errs = append(errs, math.Abs(q.f-exact))
	}
	s := op.Line("|"+name+" - extrapolated|", hs, errs)
	s.Style = "points"
	v := op.PlotView("Convergence of "+name, "resolution h", "", "error", unit, s)
	v.Plot.X.Log, v.Plot.Y.Log = true, true
	res.Add(v)
}

func searchBounds(o *study.Optimize) (lo, hi float64, unit string, err error) {
	lo, hi, unit, err = study.Bounds(o.From, o.To)
	if err != nil {
		return 0, 0, "", fmt.Errorf("optimize: %w", err)
	}
	if !(hi > lo) {
		return 0, 0, "", errors.New("optimize: the upper bound must be above the lower one")
	}
	return lo, hi, unit, nil
}

// optimize runs a golden-section search, which assumes one optimum between
// the bounds.
func (m *Manager) optimize(ctx context.Context, l *live, req Request) (*op.Result, []*Record, error) {
	o := req.Optimize
	lo, hi, unit, err := searchBounds(o)
	if err != nil {
		return nil, nil, err
	}
	budget := optimizeRuns(o)
	var children []*Record
	var xs, ys, goals []float64 // point, metric, and what is minimized
	metricUnit := ""
	format := func(x float64) any {
		if unit == "" {
			return x
		}
		return fmt.Sprintf("%g %s", x, unit)
	}
	var target float64
	haveTarget := false
	eval := func(x float64) (float64, error) {
		// Significant digits, not decimals: a capacitance is around 1e-9 F.
		x = study.Tidy(x)
		params, err := study.Set(req.Params, o.Param, format(x))
		if err != nil {
			return 0, err
		}
		c, err := m.child(l, req, params, SweepPoint{Param: o.Param, Value: format(x), Index: len(children)})
		if err != nil {
			return 0, err
		}
		c, err = m.wait(ctx, l, c.ID)
		if err != nil {
			return 0, err
		}
		children = append(children, c)
		mt, ok := c.Metrics[o.Metric]
		if c.Status != Succeeded {
			return math.Inf(1), nil
		}
		if !ok {
			return 0, fmt.Errorf("the operation reports no metric %q", o.Metric)
		}
		v := float64(mt.Value)
		metricUnit = mt.Unit
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return math.Inf(1), nil // no usable answer here, like a failed run
		}
		goal := v
		switch o.Goal {
		case "max":
			goal = -v
		case "target":
			if !haveTarget {
				t, err := units.Convert(o.Target, mt.Unit)
				if err != nil {
					return 0, fmt.Errorf("target: %w", err)
				}
				target, haveTarget = t, true
			}
			goal = math.Abs(v - target)
		}
		xs, ys, goals = append(xs, x), append(ys, v), append(goals, goal)
		l.update(func(r *Record) {
			r.Progress = float64(len(children)) / float64(budget)
			r.Message = fmt.Sprintf("evaluation %d of at most %d", len(children), budget)
		})
		m.publish(l)
		return goal, nil
	}
	const phi = 0.6180339887498949
	a, b := lo, hi
	c, d := b-phi*(b-a), a+phi*(b-a)
	fc, err := eval(c)
	if err != nil {
		return nil, children, err
	}
	fd, err := eval(d)
	if err != nil {
		return nil, children, err
	}
	for len(children) < budget && ctx.Err() == nil && (b-a) > 1e-9*math.Max(math.Abs(a), math.Abs(b)) {
		if fc < fd {
			b, d, fd = d, c, fc
			c = b - phi*(b-a)
			if fc, err = eval(c); err != nil {
				return nil, children, err
			}
		} else {
			a, c, fc = c, d, fd
			d = a + phi*(b-a)
			if fd, err = eval(d); err != nil {
				return nil, children, err
			}
		}
	}
	res := &op.Result{}
	if len(goals) == 0 {
		return res, children, errors.New("no evaluation succeeded")
	}
	bi := 0
	for i := range goals {
		if goals[i] < goals[bi] {
			bi = i
		}
	}
	best := xs[bi]
	res.Set("best_value", op.M(ys[bi], metricUnit, o.Metric+" at the best point"))
	res.Set("best_"+shortParam(o.Param), op.M(best, unit, "best value of "+o.Param))
	// The search never evaluates the bounds themselves, so an interval that
	// shrank onto one of them means the optimum lies there or beyond.
	if (a == lo || b == hi) && b-a < 0.05*(hi-lo) {
		side := "lower"
		if b == hi {
			side = "upper"
		}
		res.Warnings = append(res.Warnings, "the best point lies at the "+side+" bound; the real optimum may be outside the range")
	}
	res.Set("evaluations", op.M(float64(len(children)), "", "solver runs used"))
	res.Warnings = append(res.Warnings, "golden-section search finds one optimum between the bounds; check for others with a sweep")
	idx := make([]int, len(xs))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(i, j int) bool { return xs[idx[i]] < xs[idx[j]] })
	var sx, sy []float64
	var rows [][]any
	for _, i := range idx {
		sx, sy = append(sx, xs[i]), append(sy, ys[i])
	}
	for i := range xs {
		rows = append(rows, []any{i + 1, xs[i], ys[i]})
	}
	s := op.Line(o.Metric, sx, sy)
	res.Add(op.PlotView(o.Metric+" vs "+shortParam(o.Param), shortParam(o.Param), unit, o.Metric, metricUnit, s))
	res.Add(op.TableView("Evaluations", []op.Column{{Name: "#"}, {Name: shortParam(o.Param), Unit: unit}, {Name: o.Metric, Unit: metricUnit}}, rows))
	return res, children, nil
}
