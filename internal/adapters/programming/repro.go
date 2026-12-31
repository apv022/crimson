package programming

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

func init() {
	op.Register(op.Func{S: op.Spec{ID: "code.reproducible", Domain: domain, Title: "Check that a build is reproducible", Risk: op.Code,
		Summary: "Builds the same source twice from scratch, in two folders with separate caches, and compares the outputs byte by byte. The compiler versions are part of the run's record.",
		Params: schema.Obj(schema.R("dir", dirParam("Source folder", "")),
			schema.F("system", schema.Pick("Build system", "auto", "go", "c", "make", "cmake", "cargo").Doc("auto goes by go.mod, Cargo.toml, CMakeLists.txt, a Makefile, then C files.")),
			schema.F("fixed_date", schema.Bool("Fix the date").With(true).Doc("Sets SOURCE_DATE_EPOCH, which compilers use for __DATE__ and archive times.")),
			schema.F("different_folder", schema.Bool("Build in different folders").With(true).Doc("Finds outputs that contain the build path.")),
			schema.F("target", schema.Str("Target").Doc("For make and cmake.").Adv())),
		Metrics: []op.MetricDoc{{Name: "reproducible", Description: "1 when every output is identical"}, {Name: "outputs", Description: "Files compared"},
			{Name: "outputs_different", Description: "Files that differ or exist in one build only"}},
		Assumptions: []string{noNetwork, "Both builds run on this machine with the same compilers, so this does not show that another machine gets the same bytes."}},
		F: reproducible})
}

var systems = map[string]func(context.Context, *op.Env, *job) (*op.ExitError, error){
	"go": goBuild, "c": ccBuild, "make": makeBuild, "cargo": cargoBuild,
	"cmake": func(ctx context.Context, env *op.Env, j *job) (*op.ExitError, error) {
		_, exit, err := cmakeBuild(ctx, env, j)
		return exit, err
	},
}

func detect(dir string) (string, error) {
	for _, c := range []struct{ file, system string }{{"go.mod", "go"}, {"Cargo.toml", "cargo"}, {"CMakeLists.txt", "cmake"}, {"GNUmakefile", "make"}, {"makefile", "make"}, {"Makefile", "make"}, {"*.c", "c"}, {"*.cpp", "c"}, {"*.cc", "c"}, {"*.cxx", "c"}} {
		if m, _ := filepath.Glob(filepath.Join(globEscape(dir), c.file)); len(m) > 0 {
			return c.system, nil
		}
	}
	return "", errors.New("this folder has no go.mod, Cargo.toml, CMakeLists.txt, Makefile or C files")
}

func globEscape(s string) string {
	out := ""
	for _, r := range s {
		if r == '*' || r == '?' || r == '[' || r == '\\' {
			out += "\\"
		}
		out += string(r)
	}
	return out
}

func reproducible(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer cleanup(env)
	j, err := newJob(env)
	if err != nil {
		return nil, err
	}
	src := filepath.Join(env.Work, filepath.FromSlash(j.src))
	system := env.Str("system")
	if system == "auto" {
		if system, err = detect(src); err != nil {
			return nil, err
		}
	}
	env.Logf("building %s twice with %s", j.src, system)
	folders := []string{".tmp/build", ".tmp/build"}
	if env.Bool("different_folder") {
		folders[1] = ".tmp/second/another-folder"
	}
	var builds [2][]output
	began := time.Now()
	for i, f := range folders {
		dir := filepath.Join(env.Work, filepath.FromSlash(f))
		if err := os.RemoveAll(dir); err != nil {
			return nil, err
		}
		if err := copyTree(src, filepath.Join(dir, "src")); err != nil {
			return nil, err
		}
		if i == 1 && time.Since(began) < 1100*time.Millisecond {
			// Cross a second, so that embedded times show.
			select {
			case <-time.After(1100*time.Millisecond - time.Since(began)):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		env.Report(float64(i)/2, fmt.Sprintf("build %d of 2", i+1))
		env.Logf("build %d of 2 in %s", i+1, f)
		b := &job{src: f + "/src", out: fmt.Sprintf("out/build-%d", i+1), cache: f + "/cache"}
		if env.Bool("fixed_date") {
			b.date = sourceDate
		}
		exit, err := systems[system](ctx, env, b)
		if err != nil {
			return nil, err
		}
		if exit != nil {
			// Point at the project's file, not at the copy.
			for k, d := range b.diag {
				if rel, err := filepath.Rel(filepath.FromSlash(b.src), filepath.FromSlash(d.File)); d.File != "" && err == nil && filepath.IsLocal(rel) {
					b.diag[k].File = filepath.ToSlash(filepath.Join(j.src, rel))
				}
			}
			return buildResult(env, b, exit)
		}
		if builds[i], err = outputs(env, b.out); err != nil {
			return nil, err
		}
	}
	return compare(env, builds)
}

func compare(env *op.Env, builds [2][]output) (*op.Result, error) {
	if len(builds[0])+len(builds[1]) == 0 {
		return nil, errors.New("the build made no programs or libraries to compare")
	}
	second := map[string]output{}
	for _, o := range builds[1] {
		second[o.path] = o
	}
	r := &op.Result{}
	rows := [][]any{}
	different := 0
	add := func(name, a, b, verdict string) {
		if verdict != "identical" {
			different++
			r.Warnings = append(r.Warnings, name+": "+verdict)
		}
		rows = append(rows, []any{name, verdict, a, b})
	}
	for _, a := range builds[0] {
		b, ok := second[a.path]
		delete(second, a.path)
		switch {
		case !ok:
			add(a.path, a.sum, "", "only in the first build")
		case a.sum == b.sum:
			add(a.path, a.sum, b.sum, "identical")
		default:
			at, n := firstDifference(env, a.path)
			add(a.path, a.sum, b.sum, fmt.Sprintf("%d bytes differ, the first at offset %d", n, at))
		}
	}
	for _, b := range builds[1] {
		if _, left := second[b.path]; left {
			add(b.path, "", b.sum, "only in the second build")
		}
	}
	same := 0.0
	if different == 0 {
		same = 1
	}
	r.Set("reproducible", op.M(same, "", "1 when every output is identical"))
	r.Set("outputs", op.M(float64(len(rows)), "", "Files compared"))
	r.Set("outputs_different", op.M(float64(different), "", "Files that differ or exist in one build only"))
	r.Add(op.TableView("Outputs of both builds", []op.Column{{Name: "File"}, {Name: "Comparison"}, {Name: "SHA-256, first"}, {Name: "SHA-256, second"}}, rows))
	record := map[string]any{"reproducible": different == 0, "tools": env.ToolsUsed(), "outputs": rows}
	return r, jsonx.WriteFile(filepath.Join(env.Work, "reproducible.json"), record, 0o644)
}

func firstDifference(env *op.Env, rel string) (at, n int) {
	a, err1 := env.Read("out/build-1/"+rel, 0)
	b, err2 := env.Read("out/build-2/"+rel, 0)
	if err1 != nil || err2 != nil {
		return 0, 0
	}
	at = -1
	for i := range max(len(a), len(b)) {
		if i >= len(a) || i >= len(b) || a[i] != b[i] {
			if at < 0 {
				at = i
			}
			n++
		}
	}
	return at, n
}
