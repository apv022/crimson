package actions

// Finding the right operation and the shape of what it takes, in small answers.

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/apv022/crimson/internal/model"
	"github.com/apv022/crimson/internal/op"
)

// words splits text into lower-case words, without the endings of plurals and
// verbs, so that "motors" finds "motor" and "bending" finds "bend".
func words(s string) []string {
	out := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i, w := range out {
		for _, end := range []string{"ing", "es", "ed", "s"} {
			if r, ok := strings.CutSuffix(w, end); ok && len(r) >= 3 {
				out[i] = r
				break
			}
		}
	}
	return out
}

var small = map[string]bool{"a": true, "an": true, "the": true, "of": true, "in": true, "on": true, "to": true, "for": true, "and": true, "with": true, "is": true, "what": true, "how": true}

// Words that people use for what the operations call otherwise.
var alias = map[string]string{"drone": "rotor", "quadcopter": "rotor", "multirotor": "rotor", "bode": "frequency", "pcb": "board"}

const maxMatches = 12

// fit says how well a word matches a text: 2 for the word, 1 for its start.
func fit(w string, text []string) int {
	best := 0
	for _, x := range text {
		switch {
		case x == w:
			return 2
		case len(w) >= 4 && strings.HasPrefix(x, w) || len(x) >= 4 && strings.HasPrefix(w, x):
			best = 1
		}
	}
	return best
}

// search lists the operations of a domain that fit the query, best first; all
// of the domain, by id, without a query.
func search(query, domain string) []op.Operation {
	var all []op.Operation
	for _, o := range op.All() {
		if domain == "" || strings.EqualFold(o.Spec().Domain, domain) {
			all = append(all, o)
		}
	}
	want := slices.DeleteFunc(words(query), func(w string) bool { return small[w] })
	if len(want) == 0 {
		return all
	}
	scores := make([]float64, len(all))
	for _, w := range want {
		if x := alias[w]; x != "" {
			w = x
		}
		found := 0
		points := make([]float64, len(all))
		for i, o := range all {
			s := o.Spec()
			rest := strings.Join(s.Params.Names(), " ")
			for _, m := range s.Metrics {
				rest += " " + m.Name + " " + m.Description
			}
			if p := max(6*fit(w, words(s.ID+" "+s.Title+" "+s.Domain)), 3*fit(w, words(s.Summary)), fit(w, words(rest))); p > 0 {
				points[i] = float64(p)
				found++
			}
		}
		// A word that few operations know says more than one that many do.
		for i, p := range points {
			if p > 0 {
				scores[i] += (4 + p) * math.Log(1+float64(len(all))/float64(found))
			}
		}
	}
	order := make([]int, 0, len(all))
	for i, s := range scores {
		if s > 0 {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(scores[b], scores[a]) })
	var out []op.Operation
	for _, i := range order {
		if len(out) < maxMatches && 2*scores[i] >= scores[order[0]] {
			out = append(out, all[i])
		}
	}
	return out
}

// briefCapabilities is the index for an agent: titles by domain, or, once the
// call narrows it, the matches with what they do.
func briefCapabilities(c *Call, found []op.Operation) map[string]any {
	domains := map[string][]string{}
	for _, o := range op.All() {
		s := o.Spec()
		domains[s.Domain] = append(domains[s.Domain], s.ID+": "+s.Title)
	}
	if str(c.Args, "query") == "" && str(c.Args, "domain") == "" {
		kernels := []string{}
		for _, k := range c.Core.kernels() {
			if k.Missing == "" {
				kernels = append(kernels, k.ID)
			}
		}
		return map[string]any{"domains": domains, "kernels": kernels, "next": "query or domain for summaries; capability with an operation for its input schema and metrics"}
	}
	list := []map[string]any{}
	for _, o := range found {
		s := o.Spec()
		m := map[string]any{"id": s.ID, "title": s.Title, "summary": s.Summary}
		if s.Risk != op.Safe {
			m["risk"] = s.Risk
		}
		if x := c.Core.toolNeeds(s); len(x) > 0 {
			m["missing"] = strings.Join(x, "; ")
		}
		list = append(list, m)
	}
	out := map[string]any{"operations": list, "next": "capability with an operation for its input schema and metrics"}
	if len(list) == 0 {
		var names []string
		for d := range domains {
			names = append(names, d)
		}
		slices.Sort(names)
		out["next"] = "nothing fits; use other words, or one of these domains: " + strings.Join(names, ", ")
	}
	return out
}

var fileFormats = []string{"experiment", "study", "requirements"}

// fileFormat describes a file that an agent writes itself.
func fileFormat(format, part string) (any, error) {
	if part != "" && format != "experiment" {
		return nil, Errorf("bad_request", "part is only for the format experiment")
	}
	switch format {
	case "study":
		return map[string]any{"format": "crimson-study/1", "folder": "studies/NAME.json, written with save_study", "schema": studySchema().JSONSchema()}, nil
	case "requirements":
		return map[string]any{"format": requirementsFormat, "folder": RequirementsFile + ", written with save_requirements", "schema": requirementsSchema().JSONSchema()}, nil
	}
	s, err := model.ExperimentSchema(part)
	if err != nil {
		return nil, Errorf("not_found", "%v", err)
	}
	return map[string]any{"format": model.Format, "folder": "experiments/NAME.json, written with write_file and checked with the operation experiment.check", "schema": s}, nil
}
