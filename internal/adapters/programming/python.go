package programming

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

//go:embed unittest_runner.py
var unittestRunner []byte

func init() {
	op.Register(op.Func{S: op.Spec{ID: "python.test", Domain: domain, Title: "Test Python code", Risk: op.Code, Needs: []string{"python"},
		Summary: "Runs a folder's tests with pytest or the standard library's unittest. The folder is on the import path.",
		Params: schema.Obj(schema.R("dir", dirParam("Folder", "Folder with the code and its test_*.py files.")),
			schema.F("runner", schema.Pick("Runner", "auto", "unittest", "pytest").Doc("auto uses pytest when it is installed.")),
			schema.F("select", schema.Str("Only tests matching").Doc("A name or part of one (as -k in both runners).")),
			schema.F("modules", strs("Needs modules", "Modules the tests import, such as numpy, to pick an interpreter that has them."))),
		Metrics: testMetrics, Assumptions: []string{noNetwork}},
		F: pythonTest})
}

func pythonTest(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer cleanup(env)
	j, err := newJob(env)
	if err != nil {
		return nil, err
	}
	modules := list(env, "modules")
	for _, m := range modules {
		if !moduleName.MatchString(m) {
			return nil, fmt.Errorf("modules: %q is not a module name", m)
		}
	}
	runner := env.Str("runner")
	var py *tools.Tool
	if runner != "unittest" {
		// Looked up first without recording it, since auto may not use it.
		if _, err = env.Tools.Python(append([]string{"pytest"}, modules...)...); err == nil {
			runner = "pytest"
			py, err = env.Python(append([]string{"pytest"}, modules...)...)
		} else if runner == "auto" {
			runner = "unittest"
		}
	}
	if runner == "unittest" {
		py, err = env.Python(modules...)
	}
	if err != nil {
		return nil, err
	}
	abs := filepath.Join(env.Work, filepath.FromSlash(j.src))
	vars := []string{"PYTHONPATH=" + abs, "PYTHONHASHSEED=0", "PYTEST_DISABLE_PLUGIN_AUTOLOAD=1"}
	env.Logf("testing with %s", runner)
	if runner == "pytest" {
		if _, err := env.Write(".crimson/.keep", nil); err != nil {
			return nil, err
		}
		args := []string{"-m", "pytest", "-p", "no:cacheprovider", "-o", "junit_family=xunit1", "--junitxml=" + filepath.Join(env.Work, ".crimson", "pytest.xml"), "--rootdir=" + abs, "--color=no"}
		if k := env.Str("select"); k != "" {
			args = append(args, "-k", k)
		}
		exit, err := run(ctx, env, py, sandbox.Cmd{Args: append(args, "--", j.src), Env: vars}, nil)
		if err != nil {
			return nil, err
		}
		cases, err := junit(env, ".crimson/pytest.xml", j.src)
		if err != nil {
			if exit != nil {
				return nil, exit
			}
			return nil, err
		}
		r, terr := testResult(cases, nil)
		if terr == nil && exit != nil {
			return r, exit
		}
		return r, terr
	}
	script, err := env.Write(".crimson/unittest_runner.py", unittestRunner)
	if err != nil {
		return nil, err
	}
	exit, err := run(ctx, env, py, sandbox.Cmd{Args: []string{script, abs, filepath.Join(env.Work, ".crimson", "unittest.jsonl"), env.Str("select")}, Env: vars}, nil)
	if err != nil {
		return nil, err
	}
	b, rerr := env.Read(".crimson/unittest.jsonl", 64<<20)
	if rerr != nil {
		if exit != nil {
			return nil, exit
		}
		return nil, rerr
	}
	var cases []testCase
	finished := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var c testCase
		if json.Unmarshal(sc.Bytes(), &c) != nil {
			continue
		}
		if c.Status == "done" {
			finished = true
			continue
		}
		if c.File != "" {
			c.File = locate(env, j.src, c.File)
		}
		cases = append(cases, c)
	}
	r, terr := testResult(cases, nil)
	if terr == nil && !finished {
		if exit != nil {
			return r, exit
		}
		return r, errors.New("the tests ended the interpreter before all of them ran")
	}
	return r, terr
}
