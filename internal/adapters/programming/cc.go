package programming

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	op.Register(op.Func{S: op.Spec{ID: "cc.build", Domain: domain, Title: "Build a C or C++ program", Risk: op.Code, Needs: []string{"gcc"},
		Summary: "Compiles the C and C++ files of a folder with GCC into one program, and can run it. Lines the program prints as \"@@metric name value unit\" become metrics.",
		Params: schema.Obj(
			schema.R("dir", dirParam("Source folder", "Its .c, .cc, .cpp and .cxx files are compiled together.")),
			schema.F("sources", strs("Only these files", "Relative to the folder; empty means every source file directly in it.")),
			schema.F("name", schema.Str("Program name").With("program")),
			schema.F("standard", schema.Str("Language standard").Doc("For example c17 or c++20; applied to the files of that language.")),
			schema.F("optimize", schema.Pick("Optimization", "O2", "O0", "O1", "O3", "Os", "Og")),
			schema.F("warnings", schema.Bool("All warnings").With(true).Doc("-Wall -Wextra")),
			schema.F("sanitize", schema.Bool("Check memory and undefined behaviour").With(false).Doc("Address and undefined-behaviour sanitizers; slower.")),
			schema.F("defines", strs("Definitions", "NAME or NAME=value.").Adv()),
			schema.F("libraries", strs("Libraries", "Names for -l; the maths library is always linked.").Adv()),
			schema.F("run", schema.Bool("Run it").With(false)),
			schema.F("args", strs("Arguments", "Given to the program when it runs.").Adv())),
		Metrics: append([]op.MetricDoc{{Name: "exit_code", Description: "Exit code of the program, when it was run"}}, buildMetrics...)},
		F: ccOp})
	op.Register(op.Func{S: op.Spec{ID: "make.build", Domain: domain, Title: "Run Make", Risk: op.Code, Needs: []string{"make"},
		Summary: "Runs a target of a Makefile (use the project's test target to run its tests).",
		Params: schema.Obj(schema.R("dir", dirParam("Folder", "Folder with the Makefile.")),
			schema.F("target", schema.Str("Target").Doc("Empty means the default target.")),
			schema.F("variables", strs("Variables", "NAME=value, given on the command line.").Adv())),
		Metrics: buildMetrics, Assumptions: []string{noNetwork}},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			defer cleanup(env)
			j, err := newJob(env)
			if err != nil {
				return nil, err
			}
			exit, err := makeBuild(ctx, env, j)
			if err != nil {
				return nil, err
			}
			return buildResult(env, j, exit)
		}})
	op.Register(op.Func{S: op.Spec{ID: "cmake.build", Domain: domain, Title: "Build with CMake", Risk: op.Code, Needs: []string{"cmake", "make"},
		Summary: "Configures and builds a CMake project in a separate folder, and can run its tests with CTest.",
		Params: schema.Obj(schema.R("dir", dirParam("Folder", "Folder with CMakeLists.txt.")),
			schema.F("build_type", schema.Pick("Build type", "Release", "Debug", "RelWithDebInfo", "MinSizeRel")),
			schema.F("target", schema.Str("Target").Doc("Empty means everything.")),
			schema.F("options", strs("Options", "NAME=value, as cmake -D.").Adv()),
			schema.F("test", schema.Bool("Run the tests").With(false))),
		Metrics: append(append([]op.MetricDoc{}, buildMetrics...), testMetrics...), Assumptions: []string{noNetwork}},
		F: cmakeOp})
}

var (
	cExt   = []string{".c"}
	cxxExt = []string{".cc", ".cpp", ".cxx", ".C"}
)

func ccSources(env *op.Env, j *job) ([]string, error) {
	names := list(env, "sources")
	if len(names) == 0 {
		entries, err := os.ReadDir(filepath.Join(env.Work, filepath.FromSlash(j.src)))
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if x := path.Ext(e.Name()); e.Type().IsRegular() && (slices.Contains(cExt, x) || slices.Contains(cxxExt, x)) {
				names = append(names, e.Name())
			}
		}
	}
	for i, n := range names {
		c, err := safepath.Clean(n)
		if err != nil {
			return nil, err
		}
		if x := path.Ext(c); !slices.Contains(cExt, x) && !slices.Contains(cxxExt, x) {
			return nil, fmt.Errorf("%s is not a C or C++ source file", c)
		}
		names[i] = c
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("there are no C or C++ files in %s", j.src)
	}
	return names, nil
}

func programName(env *op.Env) (string, error) {
	name := env.Str("name")
	if name == "" {
		name = "program"
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`).MatchString(name) {
		return "", errors.New("name: use letters, digits, _ . + and -")
	}
	return name, nil
}

func ccBuild(ctx context.Context, env *op.Env, j *job) (*op.ExitError, error) {
	names, err := ccSources(env, j)
	if err != nil {
		return nil, err
	}
	name, err := programName(env)
	if err != nil {
		return nil, err
	}
	common := []string{"-fdiagnostics-color=never", "-ffile-prefix-map=" + filepath.Join(env.Work, filepath.FromSlash(j.src)) + "=.", "-ffile-prefix-map=./" + j.src + "=."}
	if o := env.Str("optimize"); o != "" {
		common = append(common, "-"+o)
	} else {
		common = append(common, "-O2")
	}
	if w, set := env.Params["warnings"].(bool); w || !set {
		common = append(common, "-Wall", "-Wextra")
	}
	if env.Bool("sanitize") {
		common = append(common, "-g", "-fsanitize=address,undefined", "-fno-sanitize-recover=all")
	}
	for _, d := range list(env, "defines") {
		common = append(common, "-D"+d)
	}
	std := env.Str("standard")
	vars := j.env(env)
	scan := ccScanner(env, j.src, &j.diag)
	objDir := path.Join(j.cache, "obj")
	if _, err := safepath.Resolve(env.Work, objDir+"/x", true); err != nil {
		return nil, err
	}
	if _, err := safepath.Resolve(env.Work, j.out+"/x", true); err != nil {
		return nil, err
	}
	linker := "gcc"
	var objs []string
	var failed *op.ExitError
	for i, n := range names {
		id, lang := "gcc", "c"
		if slices.Contains(cxxExt, path.Ext(n)) {
			id, lang, linker = "g++", "c++", "g++"
		}
		t, err := env.Tool(id)
		if err != nil {
			return nil, err
		}
		args := slices.Clone(common)
		if std != "" && strings.Contains(std, "++") == (lang == "c++") {
			args = append(args, "-std="+std)
		}
		// Numbered, because two folders may hold files of the same name.
		obj := path.Join(objDir, strconv.Itoa(i)+".o")
		args = append(args, "-c", "-o", obj, "./"+path.Join(j.src, n))
		objs = append(objs, obj)
		env.Report(float64(i)/float64(len(names)+1), "compiling "+n)
		exit, err := run(ctx, env, t, sandbox.Cmd{Args: args, Env: vars}, scan)
		if err != nil {
			return nil, err
		}
		if exit != nil { // go on, to report every file's errors
			failed = exit
		}
	}
	if failed != nil {
		return failed, nil
	}
	t, err := env.Tool(linker)
	if err != nil {
		return nil, err
	}
	args := []string{"-o", path.Join(j.out, name)}
	if env.Bool("sanitize") {
		args = append(args, "-fsanitize=address,undefined")
	}
	args = append(args, objs...)
	for _, l := range list(env, "libraries") {
		args = append(args, "-l"+l)
	}
	return run(ctx, env, t, sandbox.Cmd{Args: append(args, "-lm"), Env: vars}, scan)
}

func ccOp(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer cleanup(env)
	j, err := newJob(env)
	if err != nil {
		return nil, err
	}
	exit, err := ccBuild(ctx, env, j)
	if err != nil {
		return nil, err
	}
	r, err := buildResult(env, j, exit)
	if err != nil || !env.Bool("run") {
		return r, err
	}
	name, _ := programName(env)
	return r, runProgram(ctx, env, r, filepath.Join(env.Work, "out", name), list(env, "args"))
}

var metricName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// runProgram runs what was built and keeps its output and metrics.
func runProgram(ctx context.Context, env *op.Env, r *op.Result, bin string, args []string) error {
	env.Report(0.9, "running")
	var text strings.Builder
	exit, err := run(ctx, env, &tools.Tool{Name: filepath.Base(bin), Path: bin}, sandbox.Cmd{Args: args, Trace: env.Bool("sanitize")}, func(l string) {
		if rest, ok := strings.CutPrefix(l, "@@metric "); ok {
			if f := strings.Fields(rest); len(f) >= 2 && metricName.MatchString(f[0]) && len(r.Metrics) < 100 {
				if v, err := strconv.ParseFloat(f[1], 64); err == nil {
					if _, taken := r.Metrics[f[0]]; !taken {
						r.Set(f[0], op.M(v, strings.Join(f[2:], " "), "Reported by the program"))
						return
					}
				}
			}
		}
		if text.Len() < 256<<10 {
			text.WriteString(l + "\n")
		}
	})
	if err != nil {
		return err
	}
	if text.Len() > 0 {
		r.Add(op.View{Type: op.ViewText, Title: "Program output", Text: text.String()})
	}
	code := 0
	if exit != nil {
		code = exit.Result.ExitCode
	}
	r.Set("exit_code", op.M(float64(code), "", "Exit code of the program"))
	if exit != nil {
		return exit
	}
	return nil
}

func makeBuild(ctx context.Context, env *op.Env, j *job) (*op.ExitError, error) {
	t, err := env.Tool("make")
	if err != nil {
		return nil, err
	}
	for _, id := range []string{"gcc", "g++"} { // recorded when present; a Makefile may use others
		_, _ = env.Tool(id)
	}
	args := []string{"-C", j.src, "--no-print-directory", "-j" + strconv.Itoa(jobsFor())}
	for _, v := range list(env, "variables") {
		if !strings.Contains(v, "=") || strings.HasPrefix(v, "-") {
			return nil, fmt.Errorf("variables: %q is not NAME=value", v)
		}
		args = append(args, v)
	}
	if target := env.Str("target"); target != "" {
		if strings.HasPrefix(target, "-") {
			return nil, errors.New("target: a target cannot start with a dash")
		}
		args = append(args, target)
	}
	exit, err := run(ctx, env, t, sandbox.Cmd{Args: args, Env: j.env(env)}, ccScanner(env, j.src, &j.diag))
	if err != nil || exit != nil {
		return exit, err
	}
	return nil, gather(env, j.src, j.out)
}

func jobsFor() int { return max(1, runtime.NumCPU()-1) }

func cmakeBuild(ctx context.Context, env *op.Env, j *job) (tree string, exit *op.ExitError, err error) {
	t, err := env.Tool("cmake")
	if err != nil {
		return "", nil, err
	}
	for _, id := range []string{"make", "gcc", "g++"} {
		_, _ = env.Tool(id)
	}
	tree = path.Join(j.cache, "cmake")
	kind := env.Str("build_type")
	if kind == "" {
		kind = "Release"
	}
	args := []string{"-S", j.src, "-B", tree, "-G", "Unix Makefiles", "-DCMAKE_BUILD_TYPE=" + kind, "-DCMAKE_COLOR_DIAGNOSTICS=OFF", "-DFETCHCONTENT_FULLY_DISCONNECTED=ON", "-Wno-dev"}
	if j.date != "" {
		// CMake compiles by absolute path, which __FILE__ and debug data keep.
		args = append(args, "-DCMAKE_C_FLAGS_INIT="+prefixMap(env, j, tree), "-DCMAKE_CXX_FLAGS_INIT="+prefixMap(env, j, tree))
	}
	for _, o := range list(env, "options") {
		if !strings.Contains(o, "=") || strings.HasPrefix(o, "-") {
			return "", nil, fmt.Errorf("options: %q is not NAME=value", o)
		}
		args = append(args, "-D"+o)
	}
	scan := ccScanner(env, j.src, &j.diag)
	vars := j.env(env)
	env.Report(0.1, "configuring")
	if exit, err = run(ctx, env, t, sandbox.Cmd{Args: args, Env: vars}, scan); err != nil || exit != nil {
		return tree, exit, err
	}
	env.Report(0.4, "building")
	args = []string{"--build", tree, "--parallel", strconv.Itoa(jobsFor())}
	if target := env.Str("target"); target != "" {
		args = append(args, "--target", target)
	}
	if exit, err = run(ctx, env, t, sandbox.Cmd{Args: args, Env: vars}, scan); err != nil || exit != nil {
		return tree, exit, err
	}
	return tree, nil, gather(env, tree, j.out)
}

func prefixMap(env *op.Env, j *job, tree string) string {
	abs := func(p string) string { return filepath.Join(env.Work, filepath.FromSlash(p)) }
	return "-ffile-prefix-map=" + abs(j.src) + "=. -ffile-prefix-map=" + abs(tree) + "=build"
}

func cmakeOp(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer cleanup(env)
	j, err := newJob(env)
	if err != nil {
		return nil, err
	}
	tree, exit, err := cmakeBuild(ctx, env, j)
	if err != nil {
		return nil, err
	}
	r, err := buildResult(env, j, exit)
	if err != nil || !env.Bool("test") {
		return r, err
	}
	cm, err := env.Tool("cmake")
	if err != nil {
		return r, err
	}
	ctest := filepath.Join(filepath.Dir(cm.Path), "ctest")
	if _, err := os.Stat(ctest); err != nil {
		return r, errors.New("ctest is missing next to cmake")
	}
	report := filepath.Join(env.Work, ".crimson", "ctest.xml")
	if _, err := env.Mkdir(".crimson"); err != nil {
		return r, err
	}
	env.Report(0.8, "testing")
	exit, err = run(ctx, env, &tools.Tool{Name: "CTest", Path: ctest}, sandbox.Cmd{Args: []string{"--test-dir", tree, "--output-on-failure", "--no-tests=error", "--output-junit", report}}, nil)
	if err != nil {
		return r, err
	}
	cases, jerr := junit(env, ".crimson/ctest.xml", j.src)
	if jerr != nil || len(cases) == 0 {
		if exit != nil {
			return r, exit
		}
		return r, errors.New("no tests were found")
	}
	tr, terr := testResult(cases, nil)
	for k, m := range tr.Metrics {
		r.Set(k, m)
	}
	r.Add(tr.Views...)
	r.Diagnostics = append(r.Diagnostics, tr.Diagnostics...)
	if terr == nil && exit != nil {
		return r, exit
	}
	return r, terr
}
