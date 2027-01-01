package electronics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

// checkKiCad accepts version 8 and newer: rule checks on the command line
// arrived there (https://www.kicad.org/blog/2024/02/Version-8.0.0-Released/).
func checkKiCad(t *tools.Tool) error {
	major, _, _ := strings.Cut(t.Version, ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return fmt.Errorf("%s did not report a version", t.Path)
	}
	if n < 8 {
		return fmt.Errorf("found KiCad %s, but rule checks need version 8 or newer", t.Version)
	}
	return nil
}

// The report layout follows KiCad's own source, pcbnew and eeschema's
// rc_json_schema.h (https://docs.kicad.org/doxygen/rc__json__schema_8h_source.html).
type kicadReport struct {
	Schema      string           `json:"$schema"`
	Source      string           `json:"source"`
	Version     string           `json:"kicad_version"`
	Units       string           `json:"coordinate_units"`
	Violations  []kicadViolation `json:"violations"`
	Unconnected []kicadViolation `json:"unconnected_items"`
	Parity      []kicadViolation `json:"schematic_parity"`
	Sheets      []struct {
		Path       string           `json:"path"`
		Violations []kicadViolation `json:"violations"`
	} `json:"sheets"`
	Ignored []struct {
		Key         string `json:"key"`
		Description string `json:"description"`
	} `json:"ignored_checks"`
}

type kicadViolation struct {
	Type        string `json:"type"`
	Description string `json:"description"`
	Severity    string `json:"severity"`
	Excluded    bool   `json:"excluded"`
	Items       []struct {
		Description string `json:"description"`
		Pos         *struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		} `json:"pos"`
	} `json:"items"`
}

// readReport turns a JSON report into metrics, a table and diagnostics.
func readReport(data []byte, kind, file string) (*op.Result, error) {
	var rep kicadReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("the KiCad report is not readable: %w", err)
	}
	if want := "/" + kind + ".v1.json"; !strings.HasSuffix(rep.Schema, want) {
		return nil, fmt.Errorf("unknown KiCad report format %q", clip(rep.Schema, 100))
	}
	r := &op.Result{}
	count := map[string]int{}
	rows := [][]any{}
	unit := rep.Units
	if unit == "" {
		unit = "mm"
	}
	add := func(group string, list []kicadViolation) int {
		n := 0
		for _, v := range list {
			if v.Excluded || v.Severity == "exclusion" {
				count["excluded"]++
				continue
			}
			n++
			count[v.Severity]++
			where, x, y := []string{}, any(nil), any(nil)
			for i, it := range v.Items {
				if i < 4 {
					where = append(where, clip(it.Description, 120))
				}
				if i == 0 && it.Pos != nil {
					x, y = it.Pos.X, it.Pos.Y
				}
			}
			rows = append(rows, []any{clip(v.Severity, 20), clip(group, 80), clip(v.Type, 60), clip(v.Description, 200), strings.Join(where, "; "), x, y})
			if len(r.Diagnostics) < 200 {
				sev := "warning"
				if v.Severity == "error" {
					sev = "error"
				}
				msg := v.Description
				if len(where) > 0 {
					msg += ": " + strings.Join(where, "; ")
				}
				r.Diagnostics = append(r.Diagnostics, op.Diagnostic{Severity: sev, Message: clip(msg, 500), File: file})
			}
		}
		return n
	}
	if kind == "drc" {
		r.Set("violations", op.M(float64(add("Design rules", rep.Violations)), "", "Design rule violations"))
		r.Set("unconnected", op.M(float64(add("Unconnected", rep.Unconnected)), "", "Missing connections"))
		r.Set("parity_issues", op.M(float64(add("Schematic parity", rep.Parity)), "", "Differences from the schematic"))
	} else {
		n := 0
		for _, s := range rep.Sheets {
			n += add("Sheet "+s.Path, s.Violations)
		}
		r.Set("violations", op.M(float64(n), "", "Electrical rule violations"))
	}
	r.Set("errors", op.M(float64(count["error"]), "", "Findings of severity error"))
	r.Set("warnings", op.M(float64(count["warning"]), "", "Findings of severity warning"))
	r.Set("excluded", op.M(float64(count["excluded"]), "", "Findings the designer has excluded"))
	r.Add(op.TableView("Findings", []op.Column{{Name: "Severity"}, {Name: "Group"}, {Name: "Rule"}, {Name: "Finding"}, {Name: "Where"}, {Name: "x", Unit: unit}, {Name: "y", Unit: unit}}, capRows(r, "findings", rows)))
	if len(rep.Ignored) > 0 {
		list := [][]any{}
		for _, i := range rep.Ignored {
			list = append(list, []any{clip(i.Key, 60), clip(i.Description, 200)})
		}
		r.Add(op.TableView("Checks the project ignores", []op.Column{{Name: "Rule"}, {Name: "Description"}}, capRows(r, "ignored checks", list)))
	}
	return r, nil
}

func runKiCad(ctx context.Context, env *op.Env, kind, file string, args ...string) (*op.Result, error) {
	t, err := env.Tool("kicad-cli")
	if err != nil {
		return nil, err
	}
	const out = "crimson-report.json"
	full := append(args, "--format", "json", "--severity-all", "--exit-code-violations", "-o", out, "./"+file)
	env.Logf("kicad-cli %s", strings.Join(full, " "))
	_, err = env.Exec(ctx, t, sandbox.Cmd{Args: full})
	// 5 means that the check ran and found something; any other code failed.
	var x *op.ExitError
	if errors.As(err, &x) && x.Result.ExitCode == 5 && !x.Result.TimedOut {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	data, err := env.Read(out, 64<<20)
	if err != nil {
		return nil, fmt.Errorf("kicad-cli wrote no report: %w", err)
	}
	return readReport(data, kind, file)
}

// kicadFiles are the files a check may need next to the one it reads.
var kicadFiles = []string{".kicad_pro", ".kicad_dru", ".kicad_sch", ".kicad_pcb", ".kicad_prl", ".kicad_wks", ".kicad_sym", ".kicad_mod", "fp-lib-table", "sym-lib-table"}

var kicadLimits = []string{
	"Only as good as the rules in the project: give the .kicad_pro file (and .kicad_dru) or KiCad uses its defaults.",
	"The adapter was written from KiCad's documentation and source; see docs/domains/electronics.md for what has been run.",
}

var opDRC = op.Func{S: op.Spec{
	ID: "kicad.drc", Domain: domain, Title: "Design rule check", Needs: []string{"kicad-cli"},
	Summary: "Runs KiCad's design rule check on a board and lists the findings.",
	Params: schema.Obj(
		schema.R("board", schema.FilePath("Board", ".kicad_pcb")),
		schema.F("files", schema.ArrayOf("Project files", schema.FilePath("File", kicadFiles...)).Doc("The .kicad_pro next to the board, custom rules (.kicad_dru), and for the parity check every .kicad_sch.")),
		schema.F("parity", schema.Bool("Compare with the schematic")),
	),
	Metrics: []op.MetricDoc{
		{Name: "violations", Description: "Design rule violations."}, {Name: "unconnected", Description: "Missing connections."}, {Name: "parity_issues", Description: "Differences from the schematic."},
		{Name: "errors", Description: "All findings of severity error."}, {Name: "warnings", Description: "All findings of severity warning."}, {Name: "excluded", Description: "Findings the designer has excluded; not counted above."},
	},
	Assumptions: kicadLimits,
}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
	args := []string{"pcb", "drc"}
	if env.Bool("parity") {
		args = append(args, "--schematic-parity")
	}
	return runKiCad(ctx, env, "drc", filepath.ToSlash(env.Str("board")), args...)
}}

var opERC = op.Func{S: op.Spec{
	ID: "kicad.erc", Domain: domain, Title: "Electrical rule check", Needs: []string{"kicad-cli"},
	Summary: "Runs KiCad's electrical rule check on a schematic and lists the findings.",
	Params: schema.Obj(
		schema.R("schematic", schema.FilePath("Schematic", ".kicad_sch")),
		schema.F("files", schema.ArrayOf("Project files", schema.FilePath("File", kicadFiles...)).Doc("The .kicad_pro next to the schematic and every sub-sheet.")),
	),
	Metrics: []op.MetricDoc{
		{Name: "violations", Description: "Electrical rule violations."}, {Name: "errors", Description: "Findings of severity error."}, {Name: "warnings", Description: "Findings of severity warning."}, {Name: "excluded", Description: "Findings the designer has excluded; not counted above."},
	},
	Assumptions: kicadLimits,
}, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
	return runKiCad(ctx, env, "erc", filepath.ToSlash(env.Str("schematic")), "sch", "erc")
}}
