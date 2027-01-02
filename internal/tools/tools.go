// Package tools finds the external programs Crimson drives, reports their
// versions and says how to install the ones that are missing. Nothing here is
// downloaded or installed automatically.
package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/packs"
)

// Def describes a tool Crimson can use.
type Def struct {
	ID          string
	Name        string
	Binaries    []string // tried in order on PATH and in module folders
	Env         string   // environment variable that names the executable
	VersionArgs []string // default --version
	VersionRe   string   // first submatch is the version
	Glob        []string // extra executable paths, globbed (for installs outside PATH)
	License     string
	Homepage    string
	Install     map[string]string // "apt", "pacman", "other" instructions
	Domain      string
	Core        bool // needed for a default workflow
	// Setup adjusts environment and read-only paths once found.
	Setup func(*Tool)
	// Check, if set, must succeed for the tool to count as usable.
	Check func(*Tool) error
}

// Tool is a found executable.
type Tool struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Path     string            `json:"path"`
	Version  string            `json:"version,omitempty"`
	Env      []string          `json:"-"`
	ReadOnly []string          `json:"-"`
	Extra    map[string]string `json:"-"`
}

// Status is what doctor and the capability list show.
type Status struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Domain   string            `json:"domain,omitempty"`
	Found    bool              `json:"found"`
	Path     string            `json:"path,omitempty"`
	Version  string            `json:"version,omitempty"`
	Problem  string            `json:"problem,omitempty"`
	Pack     string            `json:"pack,omitempty"` // the solver pack that has it
	Install  map[string]string `json:"install,omitempty"`
	License  string            `json:"license,omitempty"`
	Homepage string            `json:"homepage,omitempty"`
}

// MissingError says a tool is unavailable and how to get it.
type MissingError struct {
	ID     string
	Name   string
	Reason string
	Hint   string
}

func (e *MissingError) Error() string {
	msg := e.Name + " is not available"
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	if e.Hint != "" {
		msg += ". " + e.Hint
	}
	return msg
}

// Registry finds tools and caches what it found.
type Registry struct {
	ModuleDirs []string
	// Packs are Crimson's own solver packs; they come before the programs of
	// this computer. May be nil.
	Packs  *packs.Store
	mu     sync.Mutex
	cache  map[string]cached
	python map[string]cached
}

type cached struct {
	tool *Tool
	err  error
	at   time.Time
}

// neutral is where probes run. Crimson is often started inside a project, and
// tools read start files, modules and toolchain settings from the folder they
// start in.
const neutral = "/"

const ttl = 5 * time.Minute

var (
	defsMu sync.RWMutex
	defs   = map[string]Def{}
)

// Define registers a tool. Adapter packages call it from init.
func Define(d Def) {
	defsMu.Lock()
	defer defsMu.Unlock()
	defs[d.ID] = d
}

// Definition returns a registered tool definition.
func Definition(id string) (Def, bool) {
	defsMu.RLock()
	defer defsMu.RUnlock()
	d, ok := defs[id]
	return d, ok
}

// IDs lists registered tools sorted.
func IDs() []string {
	defsMu.RLock()
	defer defsMu.RUnlock()
	out := make([]string, 0, len(defs))
	for id := range defs {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// NewRegistry searches PATH and the module folders: $CRIMSON_MODULES, the
// user's data folder and /opt/crimson-modules. A module folder holds one
// sub-folder per optional install, each with a bin directory.
func NewRegistry() *Registry {
	var dirs []string
	if v := os.Getenv("CRIMSON_MODULES"); v != "" {
		dirs = append(dirs, filepath.SplitList(v)...)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "crimson", "modules"))
	}
	dirs = append(dirs, "/opt/crimson-modules")
	return &Registry{ModuleDirs: dirs, Packs: packs.Open(), cache: map[string]cached{}, python: map[string]cached{}}
}

// Reset forgets cached lookups, after the user installs something.
func (r *Registry) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cache, r.python = map[string]cached{}, map[string]cached{}
}

// Find returns the tool or a *MissingError.
func (r *Registry) Find(id string) (*Tool, error) {
	r.mu.Lock()
	if c, ok := r.cache[id]; ok && time.Since(c.at) < ttl {
		r.mu.Unlock()
		return clone(c.tool), c.err
	}
	r.mu.Unlock()
	d, ok := Definition(id)
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", id)
	}
	t, err := r.find(d)
	r.mu.Lock()
	r.cache[id] = cached{tool: t, err: err, at: time.Now()}
	r.mu.Unlock()
	return clone(t), err
}

func clone(t *Tool) *Tool {
	if t == nil {
		return nil
	}
	c := *t
	c.Env = slices.Clone(t.Env)
	c.ReadOnly = slices.Clone(t.ReadOnly)
	return &c
}

// configured reads an executable named by an environment variable. A bare name
// is looked up on PATH, never in the folder Crimson was started in.
func configured(v string) string {
	if !strings.ContainsRune(v, filepath.Separator) {
		if p, err := exec.LookPath(v); err == nil {
			return p
		}
		return filepath.Join(neutral, v)
	}
	return v
}

func (r *Registry) candidates(d Def) []string {
	var out []string
	if d.Env != "" {
		if v := os.Getenv(d.Env); v != "" {
			return []string{configured(v)}
		}
	}
	for _, b := range d.Binaries {
		if p, err := exec.LookPath(b); err == nil {
			out = append(out, p)
		}
	}
	for _, m := range r.ModuleDirs {
		for _, b := range d.Binaries {
			matches, _ := filepath.Glob(filepath.Join(m, "*", "bin", b))
			slices.Sort(matches)
			out = append(out, matches...)
		}
	}
	for _, g := range d.Glob {
		if rest, ok := strings.CutPrefix(g, "~/"); ok {
			if home, err := os.UserHomeDir(); err == nil {
				g = filepath.Join(home, rest)
			}
		}
		matches, _ := filepath.Glob(g)
		// Newest version first when folders are versioned.
		slices.Sort(matches)
		slices.Reverse(matches)
		out = append(out, matches...)
	}
	return slices.Compact(out)
}

func (r *Registry) find(d Def) (*Tool, error) {
	missing := func(reason string) error {
		return &MissingError{ID: d.ID, Name: d.Name, Reason: reason, Hint: r.packHint(d.ID) + hint(d)}
	}
	if d.Env == "" || os.Getenv(d.Env) == "" {
		if t := r.packed(d); t != nil {
			return t, nil
		}
	}
	var lastProblem string
	for _, path := range r.candidates(d) {
		abs, err := filepath.Abs(path)
		if err != nil {
			continue
		}
		st, err := os.Stat(abs)
		if err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			lastProblem = path + " is not an executable file"
			continue
		}
		t := &Tool{ID: d.ID, Name: d.Name, Path: abs, Extra: map[string]string{}}
		if d.Setup != nil {
			d.Setup(t)
		}
		t.Version = version(d, t)
		if d.Check != nil {
			if err := d.Check(t); err != nil {
				lastProblem = err.Error()
				continue
			}
		}
		return t, nil
	}
	return nil, missing(lastProblem)
}

// packed finds the tool in the solver packs. Its version is known from the
// pack, and the pack was tried when it was installed, so nothing runs here.
func (r *Registry) packed(d Def) *Tool {
	path, version, env, ok := r.Packs.Tool(d.ID)
	if !ok {
		return nil
	}
	t := &Tool{ID: d.ID, Name: d.Name, Path: path, Version: version, Extra: map[string]string{"pack": "true"}}
	if d.Setup != nil {
		d.Setup(t)
	}
	t.Env = append(t.Env, env...)
	return t
}

// packHint names the pack that has a missing tool.
func (r *Registry) packHint(id string) string {
	k, ok := r.Packs.Providing(id)
	if !ok {
		return ""
	}
	return fmt.Sprintf("It is in Crimson's %s pack: install it under Tools, with the pack_install action or with crimson setup. Otherwise: ", k.Name)
}

func version(d Def, t *Tool) string {
	if d.VersionRe == "" && d.VersionArgs == nil {
		return ""
	}
	args := d.VersionArgs
	if args == nil {
		args = []string{"--version"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.Path, args...)
	cmd.Dir = neutral
	cmd.Env = append(os.Environ(), t.Env...)
	out, _ := cmd.CombinedOutput()
	if d.VersionRe != "" {
		if m := regexp.MustCompile(d.VersionRe).FindSubmatch(out); m != nil {
			return strings.TrimSpace(string(m[len(m)-1]))
		}
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}

var packageList = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]*( [a-z0-9][a-z0-9+._-]*)*$`)

// commands turns the package names of each manager into the command that
// installs them. Anything else is advice and stays as written.
func commands(install map[string]string) map[string]string {
	if install == nil {
		return nil
	}
	out := map[string]string{}
	for manager, v := range install {
		if prefix := map[string]string{"apt": "sudo apt install", "pacman": "sudo pacman -S"}[manager]; prefix != "" && packageList.MatchString(v) {
			v = prefix + " " + v
		}
		out[manager] = v
	}
	return out
}

func hint(d Def) string {
	d.Install = commands(d.Install)
	var parts []string
	if v := d.Install["apt"]; v != "" {
		parts = append(parts, "Ubuntu/Debian: "+v)
	}
	if v := d.Install["pacman"]; v != "" {
		parts = append(parts, "Arch: "+v)
	}
	if v := d.Install["other"]; v != "" {
		parts = append(parts, v)
	}
	s := strings.Join(parts, "; ")
	if d.Env != "" {
		if s != "" {
			s += "; "
		}
		s += "or set " + d.Env
	}
	return s
}

// Python finds an interpreter that can import every module. Project and
// configured interpreters are preferred over the system ones.
func (r *Registry) Python(modules ...string) (*Tool, error) {
	mods := slices.Clone(modules)
	slices.Sort(mods)
	key := strings.Join(mods, ",")
	r.mu.Lock()
	if c, ok := r.python[key]; ok && time.Since(c.at) < ttl {
		r.mu.Unlock()
		return clone(c.tool), c.err
	}
	r.mu.Unlock()

	var cands []string
	if v := os.Getenv("CRIMSON_PYTHON"); v != "" {
		cands = []string{configured(v)}
	} else {
		if p, v, ok := r.Packs.Python(mods); ok {
			t := &Tool{ID: "python", Name: "Python", Path: p, Version: v, Extra: map[string]string{"pack": "true"}}
			r.mu.Lock()
			r.python[key] = cached{tool: t, at: time.Now()}
			r.mu.Unlock()
			return clone(t), nil
		}
		for _, m := range r.ModuleDirs {
			matches, _ := filepath.Glob(filepath.Join(m, "*", "bin", "python3"))
			slices.Sort(matches)
			// A plain "python" module wins over interpreters bundled with other tools.
			slices.SortStableFunc(matches, func(a, b string) int {
				return strings.Compare(rank(a), rank(b))
			})
			cands = append(cands, matches...)
		}
		for _, n := range []string{"python3", "python3.13", "python3.12", "python3.11", "python3.14", "python3.10", "python"} {
			if p, err := exec.LookPath(n); err == nil {
				cands = append(cands, p)
			}
		}
		cands = append(cands, "/usr/bin/python3", "/usr/bin/python3.12")
	}
	var found *Tool
	var problem string
	seen := map[string]bool{}
	check := "import sys"
	for _, m := range mods {
		check += ", " + m
	}
	check += "; print('%d.%d.%d' % sys.version_info[:3])"
	for _, c := range cands {
		if abs, err := filepath.Abs(c); err == nil {
			c = abs
		}
		if seen[c] {
			continue
		}
		seen[c] = true
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		// With -c Python imports from the working folder first. -s leaves out
		// the user's site-packages, which a sandboxed run cannot see either.
		cmd := exec.CommandContext(ctx, c, "-E", "-s", "-c", check)
		cmd.Dir = neutral
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			if problem == "" && len(lines) > 0 {
				problem = c + ": " + lines[len(lines)-1]
			}
			continue
		}
		abs := c
		v := strings.TrimSpace(string(out))
		found = &Tool{ID: "python", Name: "Python", Path: abs, Version: v, Extra: map[string]string{}}
		break
	}
	var err error
	if found == nil {
		need := "Python 3"
		if len(mods) > 0 {
			need += " with " + strings.Join(mods, ", ")
		}
		err = &MissingError{ID: "python", Name: need, Reason: problem, Hint: r.packHint("python") + "Ubuntu/Debian: sudo apt install python3 " + aptModules(mods) + "; Arch: sudo pacman -S python " + pacmanModules(mods) + "; or set CRIMSON_PYTHON"}
	}
	r.mu.Lock()
	r.python[key] = cached{tool: found, err: err, at: time.Now()}
	r.mu.Unlock()
	return clone(found), err
}

func rank(path string) string {
	if strings.Contains(path, "/python/bin/") {
		return "0"
	}
	return "1"
}

var aptNames = map[string]string{"numpy": "python3-numpy", "scipy": "python3-scipy", "sympy": "python3-sympy", "uncertainties": "python3-uncertainties", "matplotlib": "python3-matplotlib"}
var pacmanNames = map[string]string{"numpy": "python-numpy", "scipy": "python-scipy", "sympy": "python-sympy", "matplotlib": "python-matplotlib"}

func aptModules(m []string) string    { return pkgs(m, aptNames) }
func pacmanModules(m []string) string { return pkgs(m, pacmanNames) }

func pkgs(mods []string, names map[string]string) string {
	var out []string
	for _, m := range mods {
		root, _, _ := strings.Cut(m, ".")
		if n, ok := names[root]; ok && !slices.Contains(out, n) {
			out = append(out, n)
		} else if !ok {
			out = append(out, "(pip install "+root+")")
		}
	}
	return strings.Join(out, " ")
}

// Statuses reports every registered tool, probing them concurrently.
func (r *Registry) Statuses() []Status {
	ids := IDs()
	out := make([]Status, len(ids))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			d, _ := Definition(id)
			st := Status{ID: id, Name: d.Name, Domain: d.Domain, License: d.License, Homepage: d.Homepage}
			if k, ok := r.Packs.Providing(id); ok {
				st.Pack = k.Name
			}
			t, err := r.Find(id)
			if err != nil {
				var m *MissingError
				if errors.As(err, &m) {
					st.Problem = m.Reason
				} else {
					st.Problem = err.Error()
				}
				st.Install = commands(d.Install)
			} else {
				st.Found, st.Path, st.Version = true, t.Path, t.Version
			}
			out[i] = st
		}(i, id)
	}
	wg.Wait()
	return out
}
