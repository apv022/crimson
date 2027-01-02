package actions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/report"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
)

// RequirementsFile holds the project's requirements.
const (
	RequirementsFile   = "requirements.json"
	requirementsFormat = "crimson-requirements/1"
)

type requirementsDoc struct {
	Format       string         `json:"format"`
	Requirements []checks.Check `json:"requirements"`
}

// readRequirements returns the requirements, or none when there is no file.
func readRequirements(p *project.Project) ([]checks.Check, error) {
	b, err := p.ReadBytes(RequirementsFile, 1<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return []checks.Check{}, nil
	}
	if err != nil {
		return nil, err
	}
	var doc requirementsDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", RequirementsFile, err)
	}
	if doc.Format != requirementsFormat {
		return nil, fmt.Errorf("%s: unknown format %q", RequirementsFile, doc.Format)
	}
	for _, r := range doc.Requirements {
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", RequirementsFile, err)
		}
	}
	return doc.Requirements, nil
}

// Requirements is readRequirements with problems ignored; the requirements
// action reports them.
func Requirements(p *project.Project) []checks.Check {
	r, _ := readRequirements(p)
	return r
}

// RequirementStatus is a requirement with its latest evidence.
type RequirementStatus struct {
	checks.Check
	Status string          `json:"status"` // pass, fail, unknown
	Actual string          `json:"actual,omitempty"`
	Run    string          `json:"run,omitempty"`
	Detail *checks.Outcome `json:"outcome,omitempty"`
}

// withStages returns a run's metrics, and for a chain also name as the study's
// own run or else its first other stage reported it.
func withStages(r *jobs.Record, name string) map[string]op.Metric {
	if _, ok := r.Metrics[name]; ok || r.Kind != "pipeline" {
		return r.Metrics
	}
	var at []string
	for n := range r.Metrics {
		if strings.HasSuffix(n, "."+name) {
			at = append(at, n)
		}
	}
	slices.Sort(at)
	if slices.Contains(at, study.FirstStage+"."+name) {
		at = []string{study.FirstStage + "." + name}
	}
	if len(at) == 0 {
		return r.Metrics
	}
	return map[string]op.Metric{name: r.Metrics[at[0]]}
}

// requirementStatus evaluates each requirement against the newest successful
// single run of its study.
func requirementStatus(p *project.Project, runs []jobs.Summary) ([]RequirementStatus, error) {
	reqs, err := readRequirements(p)
	out := []RequirementStatus{}
	latest := map[string]*jobs.Record{}
	for _, r := range reqs {
		s := RequirementStatus{Check: r, Status: checks.Unknown}
		rec, seen := latest[r.Study]
		if !seen {
			for _, x := range runs { // newest first
				// A chain reports the metrics of its stages as "sim.name". Its
				// stages are runs of the same study, and none has them all.
				stage := x.Point != nil && x.Point.Param == "stage"
				if x.Study == r.Study && x.Status == jobs.Succeeded && !stage && (x.Kind == "" || x.Kind == "pipeline") {
					rec, _ = jobs.ReadRecord(p, x.ID)
					break
				}
			}
			latest[r.Study] = rec
		}
		if rec != nil {
			o := checks.Evaluate(r, withStages(rec, r.Metric))
			s.Status, s.Actual, s.Run, s.Detail = o.Status, o.Actual, rec.ID, &o
		}
		out = append(out, s)
	}
	return out, err
}

type overview struct {
	projectInfo
	Description  string              `json:"description,omitempty"`
	Studies      []study.Summary     `json:"studies"`
	Runs         []jobs.Summary      `json:"runs"`
	Requirements []RequirementStatus `json:"requirements"`
	Problems     []string            `json:"problems,omitempty"`
	Kernels      []string            `json:"kernels,omitempty"`
}

func (c *Core) overview(p *project.Project) (any, error) {
	o := overview{projectInfo: projectInfo{ID: p.ID, Name: p.Name, Path: p.Root, Legacy: p.Legacy}, Description: p.Manifest.Description}
	if _, e, err := c.Workspace.Project(p.ID); err == nil {
		o.AgentCode = e.AgentCode
	}
	var err error
	if o.Studies, err = study.List(p); err != nil {
		return nil, err
	}
	runs, err := jobs.List(p, 0)
	if err != nil {
		return nil, err
	}
	if o.Requirements, err = requirementStatus(p, runs); err != nil {
		o.Problems = append(o.Problems, err.Error())
	}
	if len(runs) > 30 {
		runs = runs[:30]
	}
	o.Runs = runs
	o.Kernels = c.Kernels.Running(p)
	return o, nil
}

func init() {
	register(&Action{Name: "requirements", Summary: "The project's requirements and whether the latest runs meet them.",
		Returns: "each requirement with status (pass, fail, unknown), actual value and run", Params: schema.Obj(projectParam), Quiet: true,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			runs, err := jobs.List(p, 0)
			if err != nil {
				return nil, err
			}
			st, err := requirementStatus(p, runs)
			if err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			return st, nil
		}})

	register(&Action{Name: "save_requirements", Effect: Write, Summary: "Replace the project's requirements (pass/fail rules on study metrics).",
		Returns: "{path, count}",
		Params:  schema.Obj(projectParam, schema.R("requirements", schema.ArrayOf("", requirementSchema()).Doc("The complete new list"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			var list []checks.Check
			if err := into(c.Args["requirements"], &list); err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			for i, r := range list {
				if err := r.Validate(); err != nil {
					return nil, Errorf("bad_request", "%v", err)
				}
				if strings.TrimSpace(r.Study) == "" {
					return nil, Errorf("bad_request", "requirement %d needs a study", i+1)
				}
				if r.ID == "" {
					list[i].ID = fmt.Sprintf("R%d", i+1)
				}
			}
			b, err := json.MarshalIndent(requirementsDoc{Format: requirementsFormat, Requirements: list}, "", "  ")
			if err != nil {
				return nil, err
			}
			writing.Lock()
			defer writing.Unlock()
			if err := c.keep(p, RequirementsFile); err != nil {
				return nil, err
			}
			if err := p.WriteBytes(RequirementsFile, append(b, '\n')); err != nil {
				return nil, err
			}
			c.wrote(p, RequirementsFile)
			return map[string]any{"path": RequirementsFile, "count": len(list)}, nil
		}})
}

// into decodes a generic JSON value strictly into v.
func into(from, v any) error {
	b, err := json.Marshal(from)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func init() {
	register(&Action{Name: "report", Effect: Write, Summary: "Write a report (Markdown and HTML with plots) of runs and requirements into reports/.",
		Returns: "{markdown, html}, the paths of the files",
		Params: schema.Obj(projectParam, schema.F("title", schema.Str("Title")), schema.F("notes", schema.Str("Your own summary, shown first")),
			schema.F("runs", schema.ArrayOf("Run ids", schema.Str("Run")))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			o := report.Options{Title: str(c.Args, "title"), Notes: str(c.Args, "notes")}
			if list, ok := c.Args["runs"].([]any); ok {
				for _, v := range list {
					o.Runs = append(o.Runs, v.(string))
				}
			}
			runs, err := jobs.List(p, 0)
			if err != nil {
				return nil, err
			}
			st, _ := requirementStatus(p, runs)
			for _, r := range st {
				o.Requirements = append(o.Requirements, report.Requirement{ID: r.ID, Text: r.Text, Metric: r.Metric, Status: strings.ToUpper(r.Status), Actual: r.Actual, Run: r.Run})
			}
			// A report of the same title is replaced.
			files := []string{"reports/" + report.Slug(o.Title) + ".md", "reports/" + report.Slug(o.Title) + ".html"}
			if err := c.keep(p, files...); err != nil {
				return nil, err
			}
			md, page, err := report.Write(p, o)
			c.wrote(p, files...)
			if err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			return map[string]any{"markdown": md, "html": page}, nil
		}})
}
