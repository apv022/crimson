package programming

import (
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
)

// Test outcomes.
const (
	pass = "pass"
	fail = "fail"
	skip = "skip"
)

// testCase is one test of any framework.
type testCase struct {
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	Seconds float64 `json:"seconds"`
	Message string  `json:"message"`
	File    string  `json:"file"`
	Line    int     `json:"line"`
}

var testMetrics = []op.MetricDoc{
	{Name: "tests", Description: "Tests found"},
	{Name: "tests_passed", Description: "Tests that passed"},
	{Name: "tests_failed", Description: "Tests that failed"},
	{Name: "tests_skipped", Description: "Tests that were skipped"},
	{Name: "test_time", Unit: "s", Description: "Time spent in tests"},
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") + "…"
	}
	return s
}

// testResult summarizes a test run. A run with a failing test is a failed
// run, with all its details.
func testResult(cases []testCase, diag []op.Diagnostic) (*op.Result, error) {
	r := &op.Result{Diagnostics: diag, Assumptions: []string{noNetwork}}
	n := map[string]int{}
	seconds := 0.0
	rows := [][]any{}
	var failed []string
	for _, c := range cases {
		n[c.Status]++
		seconds += c.Seconds
		if len(rows) < 2000 {
			rows = append(rows, []any{c.Name, c.Status, c.Seconds, clip(c.Message, 300)})
		}
		if c.Status == fail {
			failed = append(failed, c.Name)
			r.Diagnostics = append(r.Diagnostics, op.Diagnostic{Severity: "error", Message: c.Name + ": " + clip(c.Message, 1000), File: c.File, Line: c.Line})
		}
	}
	r.Diagnostics = limitDiags(r.Diagnostics)
	r.Set("tests", op.M(float64(len(cases)), "", "Tests found"))
	r.Set("tests_passed", op.M(float64(n[pass]), "", "Tests that passed"))
	r.Set("tests_failed", op.M(float64(n[fail]), "", "Tests that failed"))
	r.Set("tests_skipped", op.M(float64(n[skip]), "", "Tests that were skipped"))
	r.Set("test_time", op.M(seconds, "s", "Time spent in tests"))
	if len(rows) > 0 {
		r.Add(op.TableView("Tests", []op.Column{{Name: "Test"}, {Name: "Result"}, {Name: "Time", Unit: "s"}, {Name: "Message"}}, rows))
	}
	if len(cases) == 0 {
		return r, errors.New("no tests were found")
	}
	if len(failed) > 0 {
		names := strings.Join(failed[:min(len(failed), 5)], ", ")
		if len(failed) > 5 {
			names += ", …"
		}
		return r, fmt.Errorf("%d of %d tests failed: %s", len(failed), len(cases), names)
	}
	return r, nil
}

type junitCase struct {
	Name    string      `xml:"name,attr"`
	Class   string      `xml:"classname,attr"`
	Time    string      `xml:"time,attr"`
	File    string      `xml:"file,attr"`
	Line    string      `xml:"line,attr"`
	Status  string      `xml:"status,attr"`
	Failure []junitText `xml:"failure"`
	Error   []junitText `xml:"error"`
	Skipped []junitText `xml:"skipped"`
	Output  string      `xml:"system-out"`
}

type junitText struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

type junitSuite struct {
	Suites []junitSuite `xml:"testsuite"`
	Cases  []junitCase  `xml:"testcase"`
}

var (
	pyWhere = regexp.MustCompile(`(?m)^(\S[^:\n]*\.py):(\d+): `)
	pyError = regexp.MustCompile(`(?m)^E   (\S.*)$`)
)

// junit reads the report that pytest and CTest write.
func junit(env *op.Env, rel, base string) ([]testCase, error) {
	b, err := env.Read(rel, 64<<20)
	if err != nil {
		return nil, err
	}
	var doc junitSuite
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("the test report is not readable: %w", err)
	}
	var out []testCase
	var walk func(s junitSuite)
	walk = func(s junitSuite) {
		for _, c := range s.Cases {
			t := testCase{Name: c.Name, Status: pass}
			if c.Class != "" && c.Class != c.Name {
				t.Name = c.Class + "." + c.Name
			}
			t.Seconds, _ = strconv.ParseFloat(c.Time, 64)
			if c.File != "" {
				t.File = locate(env, base, c.File)
				t.Line = atoi(c.Line) + 1 // pytest counts from zero
			}
			for _, f := range append(c.Failure, c.Error...) {
				t.Status, t.Message = fail, f.Message
				if m := pyWhere.FindAllStringSubmatch(f.Text, -1); m != nil {
					last := m[len(m)-1]
					t.File, t.Line = locate(env, base, last[1]), atoi(last[2])
				}
				if t.Message == "collection failure" {
					if m := pyError.FindAllStringSubmatch(f.Text, -1); m != nil {
						t.Message = "could not be loaded: " + m[len(m)-1][1]
					}
				}
				if t.Message == "" || t.Message == "Failed" { // CTest puts the reason in the output
					t.Message = strings.TrimSpace(t.Message + " " + clip(c.Output, 1000))
				}
			}
			if len(c.Skipped) > 0 || c.Status == "notrun" || c.Status == "disabled" {
				if t.Status == pass {
					t.Status = skip
				}
				if len(c.Skipped) > 0 {
					t.Message = c.Skipped[0].Message
				}
			}
			out = append(out, t)
		}
		for _, x := range s.Suites {
			walk(x)
		}
	}
	walk(doc)
	return out, nil
}
