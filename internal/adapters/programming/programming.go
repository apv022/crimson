// Package programming builds and tests source code with the user's own
// compilers: Go, C and C++ (GCC, Make, CMake), Python and Rust. Every
// operation runs code from the project, so every one is op.Code.
package programming

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

const domain = "programming"

// sourceDate is the fixed SOURCE_DATE_EPOCH of builds (2000-01-01), so that
// __DATE__ and archive times do not depend on when a build ran.
const sourceDate = "946684800"

const noNetwork = "Builds have no network: dependencies must be vendored in the project or already on this machine."

func dirParam(title, doc string) *schema.Schema {
	return &schema.Schema{Type: schema.String, Title: title, Description: doc, Format: schema.Dir}
}

func strs(title, doc string) *schema.Schema {
	return schema.ArrayOf(title, schema.Str("")).Doc(doc)
}

func list(env *op.Env, name string) []string {
	var out []string
	_ = env.Decode(name, &out)
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

var buildMetrics = []op.MetricDoc{
	{Name: "outputs", Description: "Programs and libraries built"},
	{Name: "output_bytes", Unit: "B", Description: "Their total size"},
	{Name: "errors", Description: "Compiler errors"},
	{Name: "warnings", Description: "Compiler warnings"},
}

// job is one build: the source folder and where outputs and caches go, all
// relative to the run's working folder.
type job struct {
	src, out, cache string
	// date is SOURCE_DATE_EPOCH, or "" to leave real dates in.
	date string
	diag []op.Diagnostic
}

func newJob(env *op.Env) (*job, error) {
	src, err := safepath.Clean(env.Str("dir"))
	if err != nil {
		return nil, err
	}
	return &job{src: src, out: "out", cache: ".tmp/cache", date: sourceDate}, nil
}

func (j *job) env(env *op.Env, more ...string) []string {
	if j.date != "" {
		more = append(more, "SOURCE_DATE_EPOCH="+j.date)
	}
	return append(more, "CCACHE_DISABLE=1")
}

// cleanup drops compiler caches, which are large and rebuilt every time.
func cleanup(env *op.Env) {
	_ = filepath.WalkDir(filepath.Join(env.Work, ".tmp"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700) // some tools leave read-only folders
		}
		return nil
	})
	for _, d := range []string{".tmp", ".home"} {
		_ = os.RemoveAll(filepath.Join(env.Work, d))
	}
}

// run executes a compiler, passing each line of output to scan and to the
// log. It reports the exit error separately from a failure to run at all.
func run(ctx context.Context, env *op.Env, t *tools.Tool, c sandbox.Cmd, scan func(line string)) (exit *op.ExitError, err error) {
	w := lines(scan)
	c.Stdout, c.Stderr = w, w
	_, err = env.Exec(ctx, t, c)
	if errors.As(err, &exit) && !exit.Result.TimedOut && ctx.Err() == nil {
		return exit, nil
	}
	return nil, err
}

type lines func(string)

// Write is called by the sandbox with whole lines.
func (f lines) Write(p []byte) (int, error) {
	if f != nil {
		f(strings.TrimSuffix(string(p), "\n"))
	}
	return len(p), nil
}

// output is one built file.
type output struct {
	path  string // relative to the output folder
	bytes int64
	sum   string
}

// built recognises programs, shared libraries, archives and firmware.
func built(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".hex", ".elf", ".wasm", ".jar":
		return true
	case ".o", ".obj", ".lo", ".rlib", ".rmeta":
		return false
	}
	f, _, err := safepath.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 8)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	return bytes.HasPrefix(head, []byte("\x7fELF")) || bytes.HasPrefix(head, []byte("!<arch>\n")) || bytes.HasPrefix(head, []byte("MZ"))
}

// gather copies what a build left in from into the output folder.
func gather(env *op.Env, from, out string) error {
	root, err := safepath.Resolve(env.Work, from, false)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == "CMakeFiles" || n == ".git" || n == ".home" || n == ".tmp" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !built(p) {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		return copyFile(env, p, path.Join(out, filepath.ToSlash(rel)))
	})
}

// copyFile copies the file from, given by its full path in the run, to a name
// relative to the working folder.
func copyFile(env *op.Env, from, to string) error {
	rel, err := filepath.Rel(env.Work, from)
	if err != nil {
		return err
	}
	in, st, err := safepath.OpenIn(env.Work, filepath.ToSlash(rel))
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = env.Create(to, in, st.Mode().Perm()|0o600)
	return err
}

// copyTree copies the regular files of a source folder. Both names are
// relative to the working folder.
func copyTree(env *op.Env, from, to string) error {
	root, err := safepath.Resolve(env.Work, from, false)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = path.Join(to, filepath.ToSlash(rel))
		if d.IsDir() {
			if n := d.Name(); n == ".home" || n == ".tmp" || n == ".crimson" {
				return fs.SkipDir
			}
			_, err := env.Mkdir(rel)
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(env, p, rel)
	})
}

func outputs(env *op.Env, out string) ([]output, error) {
	root := filepath.Join(env.Work, filepath.FromSlash(out))
	var list []output
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, st, err := safepath.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		list = append(list, output{path: filepath.ToSlash(rel), bytes: st.Size(), sum: hex.EncodeToString(h.Sum(nil))})
		return nil
	})
	return list, err
}

// buildResult describes a finished build. failed is why it did not succeed.
func buildResult(env *op.Env, j *job, exit *op.ExitError) (*op.Result, error) {
	r := &op.Result{Diagnostics: limitDiags(j.diag), Assumptions: []string{noNetwork}}
	errs, warns := count(j.diag)
	r.Set("errors", op.M(float64(errs), "", "Compiler errors"))
	r.Set("warnings", op.M(float64(warns), "", "Compiler warnings"))
	if exit != nil {
		return r, buildError(j.diag, exit)
	}
	outs, err := outputs(env, j.out)
	if err != nil {
		return r, err
	}
	var total int64
	rows := [][]any{}
	for _, o := range outs {
		total += o.bytes
		rows = append(rows, []any{o.path, float64(o.bytes), o.sum})
	}
	r.Set("outputs", op.M(float64(len(outs)), "", "Programs and libraries built"))
	r.Set("output_bytes", op.M(float64(total), "B", "Their total size"))
	if len(rows) > 0 {
		r.Add(op.TableView("Build outputs", []op.Column{{Name: "File"}, {Name: "Size", Unit: "B"}, {Name: "SHA-256"}}, rows))
	}
	return r, nil
}

func buildError(diag []op.Diagnostic, exit *op.ExitError) error {
	for _, d := range diag {
		if d.Severity != "error" {
			continue
		}
		where := d.File
		if d.Line > 0 {
			where = fmt.Sprintf("%s:%d", d.File, d.Line)
		}
		if where != "" {
			where += ": "
		}
		n, _ := count(diag)
		if n > 1 {
			return fmt.Errorf("the build failed with %d errors; the first is %s%s", n, where, d.Message)
		}
		return fmt.Errorf("the build failed: %s%s", where, d.Message)
	}
	return exit
}

// locate turns a file name printed by a tool that ran in base into a
// project-relative path. Files outside the run keep their name.
func locate(env *op.Env, base, file string) string {
	file = filepath.ToSlash(file)
	work := filepath.ToSlash(env.Work)
	if rel, ok := strings.CutPrefix(file, work+"/"); ok {
		return path.Clean(rel)
	}
	if path.IsAbs(file) {
		return file
	}
	for _, c := range []string{path.Join(base, file), path.Clean(file)} {
		if !strings.HasPrefix(c, "../") {
			if _, err := os.Lstat(filepath.Join(env.Work, filepath.FromSlash(c))); err == nil {
				return c
			}
		}
	}
	return path.Clean(file)
}
