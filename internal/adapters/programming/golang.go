package programming

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	dir := schema.R("dir", dirParam("Module folder", "Folder with go.mod."))
	pkg := schema.F("packages", schema.Str("Packages").With("./...").Doc("Go package pattern, relative to the module."))
	tags := schema.F("tags", schema.Str("Build tags").Doc("Comma-separated.").Adv())
	cgo := schema.F("cgo", schema.Bool("Use cgo").With(false).Doc("Needs a C compiler.").Adv())
	op.Register(op.Func{S: op.Spec{ID: "go.build", Domain: domain, Title: "Build Go programs", Risk: op.Code, Needs: []string{"go"},
		Summary: "Compiles a Go module with -trimpath. The programs, their sizes and hashes are the result; compile errors point at the source.",
		Params: schema.Obj(dir, pkg,
			schema.F("goos", schema.Str("Target system").Doc("For example linux, windows; empty means this one.").Adv()),
			schema.F("goarch", schema.Str("Target processor").Doc("For example amd64, arm64; empty means this one.").Adv()), tags, cgo),
		Metrics: buildMetrics, Assumptions: []string{noNetwork}},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			defer cleanup(env)
			j, err := newJob(env)
			if err != nil {
				return nil, err
			}
			exit, err := goBuild(ctx, env, j)
			if err != nil {
				return nil, err
			}
			return buildResult(env, j, exit)
		}})
	op.Register(op.Func{S: op.Spec{ID: "go.test", Domain: domain, Title: "Test Go packages", Risk: op.Code, Needs: []string{"go"},
		Summary: "Runs go vet's checks and the tests of a Go module, with statement coverage.",
		Params:  schema.Obj(dir, pkg, schema.F("run", schema.Str("Only tests matching").Doc("Regular expression, as go test -run.")), tags, cgo),
		Metrics: append([]op.MetricDoc{{Name: "coverage", Unit: "%", Description: "Statements covered, the mean over packages with tests"}}, testMetrics...), Assumptions: []string{noNetwork}},
		F: goTest})
}

func goEnv(env *op.Env, j *job) (vars, readOnly []string) {
	vars = j.env(env, "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off", "GOCACHE="+filepath.Join(env.Work, j.cache, "go"))
	if env.Bool("cgo") {
		vars = append(vars, "CGO_ENABLED=1")
	} else {
		vars = append(vars, "CGO_ENABLED=0")
	}
	if m := tools.GoModCache(); m != "" {
		vars = append(vars, "GOMODCACHE="+m)
		readOnly = append(readOnly, m)
	}
	return vars, readOnly
}

func goArgs(env *op.Env, j *job, verb string, more ...string) []string {
	args := append([]string{verb, "-C", j.src, "-trimpath"}, more...)
	if t := env.Str("tags"); t != "" {
		args = append(args, "-tags="+t)
	}
	pkg := env.Str("packages")
	if pkg == "" {
		pkg = "./..."
	}
	if strings.HasPrefix(pkg, "-") {
		pkg = "./" + pkg // a pattern, never a flag
	}
	return append(args, pkg)
}

func goBuild(ctx context.Context, env *op.Env, j *job) (*op.ExitError, error) {
	t, err := env.Tool("go")
	if err != nil {
		return nil, err
	}
	vars, ro := goEnv(env, j)
	if v := env.Str("goos"); v != "" {
		vars = append(vars, "GOOS="+v)
	}
	if v := env.Str("goarch"); v != "" {
		vars = append(vars, "GOARCH="+v)
	}
	noMain := false
	scan := goScanner(env, j.src, &j.diag)
	build := func(more ...string) (*op.ExitError, error) {
		return run(ctx, env, t, sandbox.Cmd{Args: goArgs(env, j, "build", append(more, "-buildvcs=false")...), Env: vars, ReadOnly: ro}, func(l string) {
			noMain = noMain || strings.Contains(l, "no main packages to build")
			scan(l)
		})
	}
	exit, err := build("-o", filepath.Join(env.Work, filepath.FromSlash(j.out))+"/")
	if exit != nil && noMain { // a library: compiling is the whole job
		env.Logf("there is no main package here, so nothing is installed; checking that it compiles")
		return build()
	}
	return exit, err
}

type goEvent struct {
	Action     string
	Package    string
	ImportPath string
	Test       string
	Elapsed    float64
	Output     string
}

var (
	goWhere    = regexp.MustCompile(`^\s+(\S+\.go):(\d+): (.*)$`)
	goCoverage = regexp.MustCompile(`^coverage: ([\d.]+)% of statements`)
)

func goTest(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer cleanup(env)
	j, err := newJob(env)
	if err != nil {
		return nil, err
	}
	t, err := env.Tool("go")
	if err != nil {
		return nil, err
	}
	vars, ro := goEnv(env, j)
	args := []string{"-json", "-cover", "-count=1"}
	if r := env.Str("run"); r != "" {
		args = append(args, "-run="+r)
	}
	// The events go to the parser; the log gets the text inside them.
	log := env.Log
	env.Log = nil
	defer func() { env.Log = log }()
	c := &goCollector{env: env, base: j.src, output: map[string][]string{}, build: goScanner(env, j.src, &j.diag)}
	exit, err := run(ctx, env, t, sandbox.Cmd{Args: goArgs(env, j, "test", args...), Env: vars, ReadOnly: ro}, func(l string) {
		text := c.line(l)
		if log != nil && text != "" {
			_, _ = log.Write([]byte(text))
		}
	})
	env.Log = log
	if err != nil {
		return nil, err
	}
	if exit != nil && len(j.diag) > 0 {
		return buildResult(env, j, exit)
	}
	if exit != nil && len(c.cases) == 0 {
		exit.Tail = clip(c.other.String(), 2000)
		return nil, exit
	}
	r, terr := testResult(c.cases, nil)
	if n := len(c.coverage); n > 0 {
		sum := 0.0
		for _, v := range c.coverage {
			sum += v
		}
		r.Set("coverage", op.M(sum/float64(n), "%", "Statements covered, the mean over packages with tests"))
	}
	if terr == nil && exit != nil { // a test crashed the process, say
		exit.Tail = clip(c.other.String(), 2000)
		return r, exit
	}
	return r, terr
}

type goCollector struct {
	env      *op.Env
	base     string
	output   map[string][]string
	cases    []testCase
	coverage []float64
	other    strings.Builder
	build    func(string)
}

// line takes one line of go test -json and returns the text to log.
func (c *goCollector) line(l string) string {
	var e goEvent
	if !strings.HasPrefix(l, "{") || json.Unmarshal([]byte(l), &e) != nil {
		c.build(l)
		c.other.WriteString(l + "\n")
		return l + "\n"
	}
	id := e.Package + "\x00" + e.Test
	switch e.Action {
	case "build-output":
		c.build(strings.TrimSuffix(e.Output, "\n"))
		c.other.WriteString(e.Output)
	case "output":
		if m := goCoverage.FindStringSubmatch(e.Output); m != nil && e.Test == "" {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				c.coverage = append(c.coverage, v)
			}
		}
		if e.Test == "" {
			c.other.WriteString(e.Output)
		} else if len(c.output[id]) < 200 {
			c.output[id] = append(c.output[id], e.Output)
		}
	case pass, fail, skip:
		if e.Test == "" {
			break
		}
		t := testCase{Name: e.Package + "." + e.Test, Status: e.Action, Seconds: e.Elapsed}
		var msg []string
		for _, o := range c.output[id] {
			if m := goWhere.FindStringSubmatch(strings.TrimSuffix(o, "\n")); m != nil {
				if t.Line == 0 {
					t.File, t.Line = c.find(e.Package, m[1]), atoi(m[2])
				}
				msg = append(msg, m[3])
			} else if s := strings.TrimSpace(o); !strings.HasPrefix(s, "=== ") && !strings.HasPrefix(s, "--- ") && s != "" {
				msg = append(msg, s)
			}
		}
		if t.Status != pass {
			t.Message = strings.Join(msg, "\n")
		}
		// A parent fails because of its subtests; report those instead.
		if t.Status == fail && len(msg) == 0 && c.failedBelow(t.Name) {
			t.Message = "a subtest failed"
		}
		delete(c.output, id)
		c.cases = append(c.cases, t)
	}
	return e.Output
}

func (c *goCollector) failedBelow(name string) bool {
	for _, x := range c.cases {
		if x.Status == fail && strings.HasPrefix(x.Name, name+"/") {
			return true
		}
	}
	return false
}

// find guesses the file from the package path, since go test prints only the
// base name.
func (c *goCollector) find(pkg, file string) string {
	parts := strings.Split(pkg, "/")
	for i := 0; i <= len(parts); i++ {
		rel := strings.Join(append(append([]string{c.base}, parts[i:]...), file), "/")
		if _, err := c.env.Read(rel, 0); err == nil {
			return rel
		}
	}
	return file
}
