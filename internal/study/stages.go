package study

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/op"
)

// MaxStages bounds a study's chain.
const MaxStages = 8

// FirstStage names the study's own run in a link.
const FirstStage = "sim"

// Stage is a further operation of a study, run after the study's own.
type Stage struct {
	ID          string         `json:"id"`
	Title       string         `json:"title,omitempty"`
	Operation   string         `json:"operation"`
	Params      map[string]any `json:"params"`
	From        []Link         `json:"from,omitempty"`
	Checks      []checks.Check `json:"checks,omitempty"`
	Assumptions []string       `json:"assumptions,omitempty"`
}

// Link copies a metric of an earlier stage into a parameter. The stage must
// give the parameter a nominal value, which the link replaces.
type Link struct {
	Param  string `json:"param"`
	Stage  string `json:"stage,omitempty"` // FirstStage when empty
	Metric string `json:"metric"`
}

var stageID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidateStages checks a chain that follows the study's own run.
func ValidateStages(stages []Stage) error {
	if len(stages) > MaxStages {
		return fmt.Errorf("then: at most %d stages", MaxStages)
	}
	seen := map[string]bool{FirstStage: true}
	for i, st := range stages {
		where := fmt.Sprintf("then[%d]", i)
		if !stageID.MatchString(st.ID) {
			return fmt.Errorf("%s: a stage needs an id of lower-case letters, digits and hyphens", where)
		}
		if seen[st.ID] {
			return fmt.Errorf("%s: the id %q is taken (the study's own run is %q)", where, st.ID, FirstStage)
		}
		o, ok := op.Get(st.Operation)
		if !ok {
			return fmt.Errorf("%s: unknown operation %q", st.ID, st.Operation)
		}
		spec := o.Spec()
		if _, err := spec.Params.ResolveObject(st.Params); err != nil {
			return fmt.Errorf("%s: %w", st.ID, err)
		}
		for _, l := range st.From {
			from := l.Stage
			if from == "" {
				from = FirstStage
			}
			if !seen[from] {
				return fmt.Errorf("%s: %q is not an earlier stage", st.ID, from)
			}
			if l.Metric == "" || l.Param == "" || strings.Contains(l.Param, "..") {
				return fmt.Errorf("%s: a link needs a param and a metric", st.ID)
			}
			if _, err := Lookup(st.Params, l.Param); err != nil {
				return fmt.Errorf("%s: give %s a nominal value that the link can replace: %w", st.ID, l.Param, err)
			}
		}
		for _, c := range st.Checks {
			if err := c.Validate(); err != nil {
				return fmt.Errorf("%s: %w", st.ID, err)
			}
		}
		seen[st.ID] = true
	}
	return nil
}

func (s *Study) validateStages() error {
	if len(s.Then) == 0 {
		return nil
	}
	if s.Sweep != nil || s.Optimize != nil {
		return errors.New("a study with stages cannot sweep or optimize")
	}
	return ValidateStages(s.Then)
}

// Lookup returns the value at a parameter path, in the syntax of Set.
func Lookup(params map[string]any, p string) (any, error) {
	var cur any = params
	for _, s := range strings.Split(p, ".") {
		m := segRe.FindStringSubmatch(s)
		if m == nil {
			return nil, fmt.Errorf("bad parameter path %q", p)
		}
		segs := []string{m[1]}
		if m[2] != "" {
			segs = append(segs, m[2])
		}
		for _, seg := range segs {
			switch node := cur.(type) {
			case map[string]any:
				v, ok := node[seg]
				if !ok {
					return nil, fmt.Errorf("there is no %q", p)
				}
				cur = v
			case []any:
				found := false
				for i, item := range node {
					m, _ := item.(map[string]any)
					if m != nil && (m["ref"] == seg || m["name"] == seg || m["id"] == seg) || fmt.Sprint(i) == seg {
						cur, found = item, true
						break
					}
				}
				if !found {
					return nil, fmt.Errorf("there is no %q", p)
				}
			default:
				return nil, fmt.Errorf("there is no %q", p)
			}
		}
	}
	return cur, nil
}
