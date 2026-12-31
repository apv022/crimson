package programming

import (
	"context"
	"encoding/json"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

var moduleName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

func init() {
	dir := schema.R("dir", dirParam("Package folder", "Folder with Cargo.toml."))
	release := schema.F("release", schema.Bool("Optimized").With(true))
	features := schema.F("features", schema.Str("Features").Doc("Comma-separated.").Adv())
	op.Register(op.Func{S: op.Spec{ID: "cargo.build", Domain: domain, Title: "Build a Rust package", Risk: op.Code, Needs: []string{"cargo", "rustc", "gcc"},
		Summary: "Compiles a Cargo package offline. Its build scripts and macros run.",
		Params:  schema.Obj(dir, release, features), Metrics: buildMetrics, Assumptions: []string{noNetwork}},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			defer cleanup(env)
			j, err := newJob(env)
			if err != nil {
				return nil, err
			}
			exit, err := cargoBuild(ctx, env, j)
			if err != nil {
				return nil, err
			}
			return buildResult(env, j, exit)
		}})
	op.Register(op.Func{S: op.Spec{ID: "cargo.test", Domain: domain, Title: "Test a Rust package", Risk: op.Code, Needs: []string{"cargo", "rustc", "gcc"},
		Summary: "Runs the unit, integration and documentation tests of a Cargo package offline.",
		Params: schema.Obj(dir, schema.F("release", schema.Bool("Optimized").With(false)), features,
			schema.F("select", schema.Str("Only tests matching").Doc("Part of a test's name."))),
		Metrics: testMetrics, Assumptions: []string{noNetwork}},
		F: cargoTest})
}

func cargoCmd(env *op.Env, j *job, verb string, more ...string) (*tools.Tool, sandbox.Cmd, error) {
	t, err := env.Tool("cargo")
	if err != nil {
		return nil, sandbox.Cmd{}, err
	}
	rustc, err := env.Tool("rustc")
	if err != nil {
		return nil, sandbox.Cmd{}, err
	}
	if _, err := env.Tool("gcc"); err != nil { // the linker
		return nil, sandbox.Cmd{}, err
	}
	abs := func(p string) string { return filepath.Join(env.Work, filepath.FromSlash(p)) }
	args := append([]string{verb, "--offline", "--message-format=json", "--manifest-path", path.Join(j.src, "Cargo.toml"), "--target-dir", path.Join(j.cache, "cargo")}, more...)
	if env.Bool("release") {
		args = append(args, "--release")
	}
	if f := env.Str("features"); f != "" {
		args = append(args, "--features="+f)
	}
	return t, sandbox.Cmd{Args: args, ReadOnly: []string{rustc.Path}, PathDirs: []string{filepath.Dir(rustc.Path)},
		Env: j.env(env, "RUSTC="+rustc.Path, "CARGO_HOME="+abs(path.Join(j.cache, "cargo-home")), "CARGO_TERM_COLOR=never", "CARGO_INCREMENTAL=0",
			// Paths of this run must not end up in the program.
			"RUSTFLAGS=--remap-path-prefix="+abs(j.src)+"=. --remap-path-prefix="+abs(j.cache)+"=build")}, nil
}

type cargoMessage struct {
	Reason     string
	Executable string
	Filenames  []string
	Target     struct{ Kind []string }
	Message    struct {
		Level    string
		Message  string
		Rendered string
		Spans    []struct {
			File    string `json:"file_name"`
			Line    int    `json:"line_start"`
			Column  int    `json:"column_start"`
			Primary bool   `json:"is_primary"`
		}
	}
}

// cargoScanner sorts Cargo's JSON messages from other output. It returns the
// text to log.
func cargoScanner(env *op.Env, j *job, artifact func(cargoMessage), other func(string)) func(string) string {
	return func(l string) string {
		var m cargoMessage
		if !strings.HasPrefix(l, "{") || json.Unmarshal([]byte(l), &m) != nil || m.Reason == "" {
			if other != nil {
				other(l)
			}
			if msg, ok := strings.CutPrefix(l, "error: "); ok && !strings.HasPrefix(msg, "could not compile") && !strings.HasPrefix(msg, "test failed") && !strings.HasSuffix(msg, "target failed:") {
				j.diag = append(j.diag, op.Diagnostic{Severity: "error", Message: msg})
			}
			return l + "\n"
		}
		switch m.Reason {
		case "compiler-artifact":
			if artifact != nil {
				artifact(m)
			}
		case "compiler-message":
			sev := m.Message.Level
			if strings.HasPrefix(sev, "error") {
				sev = "error"
			}
			if sev != "error" && sev != "warning" || len(m.Message.Spans) == 0 && sev == "warning" {
				return m.Message.Rendered // "3 warnings emitted" and the like
			}
			d := op.Diagnostic{Severity: sev, Message: m.Message.Message}
			for _, s := range m.Message.Spans {
				if s.Primary {
					d.File, d.Line, d.Column = locate(env, j.src, s.File), s.Line, s.Column
					break
				}
			}
			if d.File != "" || !strings.HasPrefix(d.Message, "aborting due to") {
				j.diag = append(j.diag, d)
			}
			return m.Message.Rendered
		}
		return ""
	}
}

// runCargo runs Cargo with its JSON turned into readable log lines.
func runCargo(ctx context.Context, env *op.Env, t *tools.Tool, c sandbox.Cmd, scan func(string) string) (*op.ExitError, error) {
	log := env.Log
	env.Log = nil
	defer func() { env.Log = log }()
	return run(ctx, env, t, c, func(l string) {
		if text := scan(l); text != "" && log != nil {
			_, _ = log.Write([]byte(text))
		}
	})
}

func cargoBuild(ctx context.Context, env *op.Env, j *job) (*op.ExitError, error) {
	t, c, err := cargoCmd(env, j, "build")
	if err != nil {
		return nil, err
	}
	var files []string
	exit, err := runCargo(ctx, env, t, c, cargoScanner(env, j, func(m cargoMessage) {
		if m.Executable != "" {
			files = append(files, m.Executable)
			return
		}
		for _, k := range m.Target.Kind {
			if k == "cdylib" || k == "staticlib" {
				for _, f := range m.Filenames {
					if !strings.HasSuffix(f, ".rlib") {
						files = append(files, f)
					}
				}
				return
			}
		}
	}, nil))
	if err != nil || exit != nil {
		return exit, err
	}
	target := filepath.Join(env.Work, filepath.FromSlash(j.cache))
	for _, f := range files {
		// The path is Cargo's word; take only files of this build.
		if rel, err := filepath.Rel(target, f); err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		if err := copyFile(f, filepath.Join(env.Work, filepath.FromSlash(j.out), filepath.Base(f))); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

var (
	rustTest  = regexp.MustCompile(`^test (.+) \.\.\. (ok|FAILED|ignored)(?:, (.*))?$`)
	rustPanic = regexp.MustCompile(`^thread '([^']+)'.* panicked at ([^:]+):(\d+):(\d+):$`)
	rustTime  = regexp.MustCompile(`^test result: .* finished in ([\d.]+)s$`)
)

func cargoTest(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer cleanup(env)
	j, err := newJob(env)
	if err != nil {
		return nil, err
	}
	more := []string{"--no-fail-fast"}
	t, c, err := cargoCmd(env, j, "test", more...)
	if err != nil {
		return nil, err
	}
	if s := env.Str("select"); s != "" {
		c.Args = append(c.Args, "--", s)
	}
	var cases []testCase
	where := map[string]testCase{}
	panicked, seconds := "", 0.0
	exit, err := runCargo(ctx, env, t, c, cargoScanner(env, j, nil, func(l string) {
		if panicked != "" {
			w := where[panicked]
			w.Message = l
			where[panicked], panicked = w, ""
			return
		}
		if m := rustPanic.FindStringSubmatch(l); m != nil {
			panicked = m[1]
			where[m[1]] = testCase{File: locate(env, j.src, m[2]), Line: atoi(m[3])}
			return
		}
		if m := rustTime.FindStringSubmatch(l); m != nil {
			s, _ := strconv.ParseFloat(m[1], 64)
			seconds += s
			return
		}
		if m := rustTest.FindStringSubmatch(l); m != nil {
			status := map[string]string{"ok": pass, "FAILED": fail, "ignored": skip}[m[2]]
			cases = append(cases, testCase{Name: m[1], Status: status, Message: m[3]})
		}
	}))
	if err != nil {
		return nil, err
	}
	if n, _ := count(j.diag); exit != nil && n > 0 && len(cases) == 0 {
		return buildResult(env, j, exit)
	}
	for i, x := range cases {
		if w, ok := where[x.Name]; ok && x.Status == fail {
			cases[i].File, cases[i].Line, cases[i].Message = w.File, w.Line, w.Message
		}
	}
	warnings := slices.DeleteFunc(j.diag, func(d op.Diagnostic) bool { return d.Severity == "error" })
	r, terr := testResult(cases, warnings)
	r.Set("test_time", op.M(seconds, "s", "Time spent in tests")) // Cargo gives no time per test
	if terr == nil && exit != nil {
		return r, exit
	}
	return r, terr
}
