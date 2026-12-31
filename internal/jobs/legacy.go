package jobs

import (
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
)

// legacyRun is the union of the prototype's run.json and crimson-run/2.
type legacyRun struct {
	OK       bool           `json:"ok"`
	Tool     string         `json:"tool_id"`
	Title    string         `json:"title"`
	Status   string         `json:"status"`
	Error    string         `json:"error"`
	Started  string         `json:"started"`
	Metadata map[string]any `json:"metadata"`
	Params   map[string]any `json:"params"`
	Signals  []legacySignal `json:"signals"`
}

type legacySignal struct {
	Label  string       `json:"label"`
	Unit   string       `json:"unit"`
	XLabel string       `json:"xlabel"`
	XUnit  string       `json:"xunit"`
	Time   jsonx.Floats `json:"time"`
	Values jsonx.Floats `json:"values"`
}

func readLegacy(path, id string) (*Record, error) {
	var l legacyRun
	if err := jsonx.ReadFile(path, &l); err != nil {
		return nil, err
	}
	r := &Record{Format: "legacy", ID: id, Title: l.Title, Operation: l.Tool, Actor: Actor{Kind: "person"}, Legacy: true, Params: l.Params}
	if r.Title == "" {
		r.Title = l.Tool
	}
	switch {
	case l.Status == "done" || (l.Status == "" && l.OK):
		r.Status = Succeeded
	case l.Status == "cancelled":
		r.Status = Cancelled
	case l.Status == "running":
		r.Status = Interrupted
	default:
		r.Status = Failed
	}
	if l.Error != "" {
		r.Error = &RunError{Code: "solver", Message: l.Error}
	}
	if t, err := time.Parse(time.RFC3339, l.Started); err == nil {
		r.Created = t
	} else if st, err := os.Stat(path); err == nil {
		r.Created = st.ModTime().UTC()
	}
	for i, v := range legacyViews(l.Signals) {
		r.Views = append(r.Views, ViewRef{Index: i, Type: v.Type, Title: v.Title})
	}
	return r, nil
}

// legacyViews groups the old signals into one plot per unit.
func legacyViews(signals []legacySignal) []op.View {
	var order []string
	groups := map[string]*op.Plot{}
	for _, s := range signals {
		key := s.Unit + "|" + s.XUnit + "|" + s.XLabel
		g := groups[key]
		if g == nil {
			xl, xu := s.XLabel, s.XUnit
			if xl == "" {
				xl, xu = "time", "s"
			}
			g = &op.Plot{X: op.Axis{Label: xl, Unit: xu}, Y: op.Axis{Unit: s.Unit}}
			groups[key] = g
			order = append(order, key)
		}
		g.Series = append(g.Series, op.Series{Name: s.Label, X: s.Time, Y: s.Values})
	}
	var out []op.View
	for _, k := range order {
		title := "Signals"
		if u := groups[k].Y.Unit; u != "" {
			title = "Signals (" + u + ")"
		}
		out = append(out, op.View{Type: op.ViewPlot, Title: title, Plot: groups[k]})
	}
	return out
}

func legacyViewsOf(dir string) ([]op.View, error) {
	var l legacyRun
	if err := jsonx.ReadFile(filepath.Join(dir, "run.json"), &l); err != nil {
		return nil, err
	}
	return legacyViews(l.Signals), nil
}
