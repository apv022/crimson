// Package cfd runs OpenFOAM: a lid-driven cavity compared with published
// benchmark data, plane channel flow compared with its exact solution, and
// cases supplied by the user.
//
// The first two write every dictionary themselves from numbers, so no text
// from a parameter or a project file reaches OpenFOAM. A user's case can
// contain #codeStream, coded function objects and system calls, so running
// one is op.Code.
package cfd

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

const toolID = "openfoam"

// versionRe reads the "Using:" line that every OpenFOAM program prints for
// -help: "OpenFOAM- (1912)", "OpenFOAM-v2412 (2412)" or "OpenFOAM-14 (see ...)".
const versionRe = `Using:\s+OpenFOAM-(?:v?\d* \()?(\d+(?:\.\d+)*|dev)`

func init() {
	tools.Define(tools.Def{
		ID: toolID, Name: "OpenFOAM", Domain: domain,
		Binaries: []string{"blockMesh"}, Env: "CRIMSON_OPENFOAM",
		Glob: []string{
			"/usr/lib/openfoam/openfoam*/platforms/*/bin/blockMesh", // openfoam.com packages
			"/opt/openfoam*/platforms/*/bin/blockMesh",              // openfoam.org packages
			"~/OpenFOAM/OpenFOAM-*/platforms/*/bin/blockMesh",       // built from source
		},
		VersionArgs: []string{"-help"}, VersionRe: versionRe,
		License: "GPL-3.0-or-later", Homepage: "https://www.openfoam.com/",
		Install: map[string]string{
			"apt":    "sudo apt install openfoam",
			"pacman": "openfoam-com or openfoam-org from the AUR",
			"other":  "any system: conda-forge package openfoam; CRIMSON_OPENFOAM is the path of its blockMesh program",
		},
		Setup: setup, Check: usable,
	})
	op.Register(op.Func{S: cavitySpec, F: plainPath(runCavity)})
	op.Register(op.Func{S: channelSpec, F: plainPath(runChannel)})
	op.Register(op.Func{S: caseSpec, F: plainPath(runCase)})
}

const domain = "cfd"

// setup finds the installation around a blockMesh program and the environment
// it needs. Three layouts exist: a platforms/ tree with etc/bashrc (upstream
// packages and source builds), a plain prefix with bin/ and etc/ (conda), and
// Ubuntu's split of /usr/bin and /usr/share/openfoam.
func setup(t *tools.Tool) {
	real, err := filepath.EvalSymlinks(t.Path)
	if err != nil {
		real = t.Path
	}
	if root, _, ok := strings.Cut(real, "/platforms/"); ok {
		t.Path = real // siblings (solvers) live next to the real file
		t.Env = bashrcEnv(filepath.Join(root, "etc", "bashrc"))
		t.ReadOnly = append(t.ReadOnly, root)
		t.Extra["root"] = root
		return
	}
	prefix := filepath.Dir(filepath.Dir(t.Path))
	for _, root := range []string{filepath.Join(prefix, "share", "openfoam"), prefix, os.Getenv("WM_PROJECT_DIR")} {
		if root == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, "etc", "controlDict")); err == nil {
			t.Env = []string{"WM_PROJECT_DIR=" + root}
			t.ReadOnly = append(t.ReadOnly, root)
			t.Extra["root"] = root
			return
		}
	}
}

// bashrcEnv sources an installation's own etc/bashrc in a clean shell and
// keeps the variables OpenFOAM and its MPI need.
func bashrcEnv(rc string) []string {
	if _, err := os.Stat(rc); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-c", `source "$1" >/dev/null 2>&1; env -0`, "bash", rc)
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=" + os.TempDir(), "PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	out, _ := cmd.Output()
	var env []string
	for _, kv := range strings.Split(string(out), "\x00") {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(name, "WM_"), strings.HasPrefix(name, "FOAM_"), strings.HasPrefix(name, "MPI_"),
			name == "LD_LIBRARY_PATH", name == "OPAL_PREFIX":
			env = append(env, kv)
		}
	}
	return env
}

func usable(t *tools.Tool) error {
	if t.Extra["root"] == "" {
		return fmt.Errorf("found %s but not its etc/controlDict; set WM_PROJECT_DIR to the installation folder", t.Path)
	}
	if t.Version == "" {
		return fmt.Errorf("%s does not run", t.Path)
	}
	if program(t, "simpleFoam") == "" && program(t, "foamRun") == "" {
		return fmt.Errorf("no simpleFoam or foamRun next to %s", t.Path)
	}
	return nil
}

var programRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,80}$`)

// program returns the path of an installed OpenFOAM program, or "". Ubuntu
// puts OpenFOAM in /usr/bin among everything else, so the file has to be an
// executable linked with OpenFOAM's own library.
func program(t *tools.Tool, name string) string {
	if !programRe.MatchString(name) {
		return ""
	}
	p := filepath.Join(filepath.Dir(t.Path), name)
	if st, err := os.Stat(p); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		return ""
	}
	f, err := elf.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	libs, err := f.ImportedLibraries()
	if err != nil || !slices.ContainsFunc(libs, func(l string) bool { return strings.HasPrefix(l, "libOpenFOAM.so") }) {
		return ""
	}
	return p
}

// foundation reports whether this is the openfoam.org line, whose versions
// are small numbers (13, 14); openfoam.com uses year and month (2412).
func foundation(t *tools.Tool) bool {
	n, err := strconv.ParseFloat(t.Version, 64)
	return err != nil && t.Version == "dev" || err == nil && n < 1000
}

// Versions this adapter has been run with. Others get a warning.
var tested = map[string]bool{"1912": true, "2412": true}

func versionWarning(t *tools.Tool) []string {
	if tested[t.Version] {
		return nil
	}
	return []string{"Crimson has been tested with OpenFOAM 1912 and 2412, not with " + t.Version + "; check the results with care"}
}

// steadyArgs picks the steady incompressible solver.
func steadyArgs(t *tools.Tool) (string, []string, error) {
	if foundation(t) {
		if p := program(t, "foamRun"); p != "" {
			return p, []string{"-solver", "incompressibleFluid"}, nil
		}
	}
	if p := program(t, "simpleFoam"); p != "" {
		return p, nil, nil
	}
	return "", nil, errors.New("this OpenFOAM has no simpleFoam program")
}

// step runs one OpenFOAM program on a case and watches its output.
func step(ctx context.Context, env *op.Env, t *tools.Tool, dir, path string, log *solverLog, args ...string) error {
	return stepTo(ctx, env, t, dir, path, log, log, args...)
}

// stepTo is step with a separate reader for the output; it must feed log.
func stepTo(ctx context.Context, env *op.Env, t *tools.Tool, dir, path string, log *solverLog, out io.Writer, args ...string) error {
	name := filepath.Base(path)
	log.fatal, log.dir = nil, dir
	env.Logf("%s %s", name, strings.Join(args, " "))
	_, err := env.Exec(ctx, t, sandbox.Cmd{Path: path, Args: args, Stdout: out, Stderr: out})
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if f := log.fatal; f != nil {
		if f.File = realFile(env, f.File); f.File == "" {
			f.Line = 0
		}
		if strings.Contains(f.Message, `IOstream "sha1"`) {
			f.Message += ". This is a fault of Ubuntu's OpenFOAM 1912 build, which stops in function objects and some solvers; a newer release, such as the conda-forge package openfoam, does not have it"
		}
		if strings.Contains(f.Message, "allowSystemOperations") {
			f.Message = "the case asks to run code or system commands, which is switched off; set allow_dynamic_code to true if you trust it"
		}
		where := ""
		if f.File != "" {
			where = " (" + f.File
			if f.Line > 0 {
				where += ", line " + strconv.Itoa(f.Line)
			}
			where += ")"
		}
		return fmt.Errorf("%s stopped: %s%s", name, f.Message, where)
	}
	if err != nil {
		var x *op.ExitError
		if errors.As(err, &x) && !x.Result.TimedOut && (x.Result.Signal == "floating point exception" || x.Result.ExitCode == 136 || log.sigfpe) {
			return fmt.Errorf("%s: the solution diverged (floating point exception) at time %g; use a finer mesh, a lower Reynolds number, a smaller step or a more dissipative scheme", name, log.time)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// realFile strips the entry that OpenFOAM appends to a file name, as in
// "system/fvSolution.solvers.p" or "system/fvSolution/solvers/p". It returns
// "" when the name is no file of the run.
func realFile(env *op.Env, name string) string {
	for f := name; ; {
		if p, err := safepath.Resolve(env.Work, f, false); err == nil {
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
				return f
			}
		}
		i := strings.LastIndexAny(f, "./")
		if i <= 0 {
			return "" // an internal stream, not a file of the case
		}
		f = f[:i]
	}
}

// caseArgs names the case for every program.
func caseArgs(dir string, extra ...string) []string {
	return append([]string{"-case", dir}, extra...)
}

// denySystemCalls sets the user-level switch that turns off dynamic code and
// system calls. The generated cases contain none; this is a second lock.
func denySystemCalls(env *op.Env) error {
	const text = "FoamFile\n{\n    version 2.0;\n    format ascii;\n    class dictionary;\n    object controlDict;\n}\nInfoSwitches\n{\n    allowSystemOperations 0;\n}\n"
	dir := filepath.Join(env.Work, ".home", ".OpenFOAM")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, f := range []string{"controlDict", "configDict"} { // configDict: openfoam.org 14
		if err := os.WriteFile(filepath.Join(dir, f), []byte(text), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// exportVTK writes legacy VTK files of the newest time under <case>/VTK.
func exportVTK(ctx context.Context, env *op.Env, t *tools.Tool, dir string) error {
	p := program(t, "foamToVTK")
	if p == "" {
		return errors.New("this OpenFOAM has no foamToVTK program")
	}
	args := caseArgs(dir, "-latestTime")
	if !foundation(t) {
		args = append(args, "-legacy")
	}
	return step(ctx, env, t, dir, p, &solverLog{}, args...)
}
