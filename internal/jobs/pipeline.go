package jobs

// A study with stages is a parent run, like a sweep: each stage is an ordinary
// child run with its own inputs, log and record, and a metric of an earlier
// stage can replace a parameter of a later one. The coupling is one way.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/study"
)

const kindPipeline = "pipeline"

// StageRequests returns the request of every stage as written, before links
// replace anything, for validation and for hashing inputs.
func StageRequests(req Request) []Request {
	out := make([]Request, 0, len(req.Then))
	for _, st := range req.Then {
		c := req
		c.Operation, c.Params, c.Then = st.Operation, st.Params, nil
		c.Checks, c.Assumptions = st.Checks, st.Assumptions
		out = append(out, c)
	}
	return out
}

func (m *Manager) submitPipeline(req Request) (*Record, error) {
	if req.Sweep != nil || req.Optimize != nil {
		return nil, errors.New("a study with stages cannot sweep or optimize")
	}
	if err := study.ValidateStages(req.Then); err != nil {
		return nil, err
	}
	// Refuse a chain with a bad stage before anything runs.
	first := req
	first.Then = nil
	for _, r := range append([]Request{first}, StageRequests(req)...) {
		if _, err := m.Plan(r); err != nil {
			return nil, fmt.Errorf("%s: %w", r.Operation, err)
		}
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
	rec, _, err := m.create(req, spec)
	if err != nil {
		return nil, err
	}
	rec.Kind, rec.Resolved = kindPipeline, resolved
	l := m.register(req.Project, rec)
	if err := m.save(l); err != nil {
		m.unregister(l)
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(m.ctx)
	l.cancel = cancel
	m.publish(l)
	m.wg.Add(1)
	go m.chain(ctx, l, req, spec)
	return l.snapshot(), nil
}

// chain runs the stages one after another. It holds no job slot.
func (m *Manager) chain(ctx context.Context, l *live, req Request, spec op.Spec) {
	defer m.wg.Done()
	defer close(l.done)
	defer m.unregister(l)
	defer l.cancel(nil)
	l.update(func(r *Record) { r.Status, r.Started = Running, time.Now().UTC() })
	_ = m.save(l)
	m.publish(l)

	total := len(req.Then) + 1
	done := map[string]*Record{}
	var children []*Record
	var ids []string
	var rows [][]any
	res := &op.Result{Assumptions: []string{"Stages are coupled one way: a later stage uses results of an earlier one and feeds nothing back."}}
	var err error
	for i := 0; i < total && err == nil && ctx.Err() == nil; i++ {
		var c *Record
		id, title := study.FirstStage, spec.Title
		if i > 0 {
			st := req.Then[i-1]
			id = st.ID
			title = st.Title
			if title == "" {
				title = st.ID
			}
		}
		l.update(func(r *Record) { r.Progress, r.Message = float64(i)/float64(total), title })
		m.publish(l)
		var child Request
		var links []string
		if i == 0 {
			child = req
			child.Then = nil
		} else {
			child, links, err = stageRequest(req, req.Then[i-1], done)
			if err != nil {
				break
			}
		}
		child.parent = l.rec.ID
		child.point = &SweepPoint{Param: "stage", Value: id, Index: i, Count: total}
		child.Title = fmt.Sprintf("%s: %s", l.rec.Title, title)
		if c, err = m.Submit(child); err != nil {
			break
		}
		ids = append(ids, c.ID)
		l.update(func(r *Record) { r.Children = append(r.Children, c.ID) })
		_ = m.save(l)
		if c, err = m.wait(ctx, l, c.ID); err != nil {
			break
		}
		children = append(children, c)
		done[id] = c
		rows = append(rows, []any{id, c.Operation, c.Status, c.ID, strings.Join(links, "; ")})
		for name, mt := range c.Metrics {
			res.Set(id+"."+name, mt)
		}
		for _, w := range c.Warnings {
			res.Warnings = append(res.Warnings, id+": "+w)
		}
		if c.Status != Succeeded {
			err = fmt.Errorf("stage %q did not succeed", id)
		}
	}
	if ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	res.Add(op.TableView("Stages", []op.Column{{Name: "stage"}, {Name: "operation"}, {Name: "status"}, {Name: "run"}, {Name: "linked values"}}, rows))
	preq := req
	preq.Checks, preq.Then = nil, nil
	m.finish(l, err, res, nil, preq)
	l.update(func(r *Record) {
		worst := ""
		for _, c := range children {
			for _, o := range c.Checks {
				switch {
				case o.Status == checks.Fail:
					worst = checks.Fail
				case o.Status == checks.Unknown && worst != checks.Fail:
					worst = checks.Unknown
				case worst == "":
					worst = checks.Pass
				}
			}
		}
		r.Check = worst
	})
	_ = m.save(l)
	m.publish(l)
}

// stageRequest builds a stage's run with the linked values filled in.
func stageRequest(req Request, st study.Stage, done map[string]*Record) (Request, []string, error) {
	c := req
	c.Then, c.Study, c.RerunOf, c.RetryOf = nil, req.Study, "", ""
	c.Operation, c.Params, c.Checks, c.Assumptions = st.Operation, st.Params, st.Checks, st.Assumptions
	// What an approver saw covers every stage's files.
	var links []string
	for _, k := range st.From {
		from := k.Stage
		if from == "" {
			from = study.FirstStage
		}
		src := done[from]
		if src == nil {
			return c, nil, fmt.Errorf("stage %q: %q has not run", st.ID, from)
		}
		mt, ok := src.Metrics[k.Metric]
		v := float64(mt.Value)
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			return c, nil, fmt.Errorf("stage %q: %q reported no value for %q", st.ID, from, k.Metric)
		}
		var value any = v
		if mt.Unit != "" {
			value = strconv.FormatFloat(v, 'g', -1, 64) + " " + mt.Unit
		}
		p, err := study.Set(c.Params, k.Param, value)
		if err != nil {
			return c, nil, fmt.Errorf("stage %q: %w", st.ID, err)
		}
		c.Params = p
		links = append(links, fmt.Sprintf("%s = %v (%s.%s)", k.Param, value, from, k.Metric))
	}
	return c, links, nil
}
